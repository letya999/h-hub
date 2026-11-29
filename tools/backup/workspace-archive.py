"""Copy workspace data without following links or publishing a partial restore."""

import fcntl
import gzip
import hashlib
import json
import os
import re
import shutil
import stat
import sys
import tarfile
import tempfile
from decimal import Decimal
from pathlib import Path


SUBTREE = "workspaces"
PROJECTION_MARKER = ".hhub-skill-projections-migrated"
REVISION_DIRECTORY = ".hhub-revisions"
RESERVED_PROJECTIONS = {"skills", ".hhub-skill-workers", REVISION_DIRECTORY}
DIRECTORY_FLAGS = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
KINDS = {
    tarfile.DIRTYPE: "directory",
    tarfile.REGTYPE: "file",
    tarfile.SYMTYPE: "symlink",
    tarfile.LNKTYPE: "hardlink",
}


def header(name, info, kind):
    entry = tarfile.TarInfo(name)
    entry.type = kind
    entry.uid, entry.gid = info.st_uid, info.st_gid
    entry.mode = stat.S_IMODE(info.st_mode)
    entry.pax_headers["mtime"] = str(Decimal(info.st_mtime_ns).scaleb(-9))
    return entry


def require_same_inode(expected, opened):
    if not os.path.samestat(expected, opened) or expected.st_mode != opened.st_mode:
        raise ValueError("workspace entry changed during capture")


def directory_entries(directory, name, hardlinks, user_only=False, revisions=False):
    yield header(name, os.fstat(directory), tarfile.DIRTYPE), None
    for child in sorted(os.listdir(directory)):
        if revisions and not re.fullmatch("[a-f0-9]{64}", child):
            continue
        if user_only and name.count("/") == 1 and child in RESERVED_PROJECTIONS:
            continue
        info = os.stat(child, dir_fd=directory, follow_symlinks=False)
        rel = name + "/" + child
        if stat.S_ISDIR(info.st_mode):
            fd = os.open(child, DIRECTORY_FLAGS, dir_fd=directory)
            try:
                require_same_inode(info, os.fstat(fd))
                yield from directory_entries(fd, rel, hardlinks, user_only)
            finally:
                os.close(fd)
        elif stat.S_ISLNK(info.st_mode):
            entry = header(rel, info, tarfile.SYMTYPE)
            entry.linkname = os.readlink(child, dir_fd=directory)
            require_same_inode(info, os.stat(child, dir_fd=directory, follow_symlinks=False))
            yield entry, None
        elif stat.S_ISREG(info.st_mode):
            yield from file_entry(directory, child, rel, info, hardlinks)
        else:
            raise ValueError(f"unsupported workspace entry: {rel!r}")


def file_entry(directory, name, relative, info, hardlinks):
    key = (info.st_dev, info.st_ino)
    if info.st_nlink > 1 and key in hardlinks:
        entry = header(relative, info, tarfile.LNKTYPE)
        entry.linkname = hardlinks[key]
        yield entry, None
        return
    fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory)
    with os.fdopen(fd, "rb") as source:
        opened = os.fstat(fd)
        require_same_inode(info, opened)
        entry = header(relative, opened, tarfile.REGTYPE)
        entry.size = opened.st_size
        yield entry, source
        current = os.fstat(fd)
        if (current.st_size, current.st_ctime_ns) != (opened.st_size, opened.st_ctime_ns):
            raise ValueError(f"workspace file changed during capture: {relative!r}")
    if info.st_nlink > 1:
        hardlinks[key] = relative


def projection_entries(directory, subtree):
    yield header(SUBTREE, os.fstat(directory), tarfile.DIRTYPE), None
    hardlinks = {}
    for space in sorted(os.listdir(directory)):
        info = os.stat(space, dir_fd=directory, follow_symlinks=False)
        if not stat.S_ISDIR(info.st_mode):
            continue
        parent = os.open(space, DIRECTORY_FLAGS, dir_fd=directory)
        try:
            require_same_inode(info, os.fstat(parent))
            try:
                skills = os.open(subtree, DIRECTORY_FLAGS, dir_fd=parent)
            except FileNotFoundError:
                continue
            try:
                name = SUBTREE + "/" + space
                yield header(name, info, tarfile.DIRTYPE), None
                yield from directory_entries(
                    skills, name + "/" + subtree, hardlinks, revisions=subtree == REVISION_DIRECTORY
                )
            finally:
                os.close(skills)
        finally:
            os.close(parent)


def workspace_entries(root, subset="all"):
    volume = os.open(root, DIRECTORY_FLAGS)
    try:
        try:
            directory = os.open(SUBTREE, DIRECTORY_FLAGS, dir_fd=volume)
        except FileNotFoundError:
            empty = tarfile.TarInfo(SUBTREE)
            empty.type, empty.mode = tarfile.DIRTYPE, 0o755
            yield empty, None
            return
        try:
            if subset in ("projections", "revisions"):
                subtree = "skills" if subset == "projections" else REVISION_DIRECTORY
                yield from projection_entries(directory, subtree)
            else:
                yield from directory_entries(directory, SUBTREE, {}, subset == "user")
        finally:
            os.close(directory)
    finally:
        os.close(volume)


def validate_entry(entry, seen, subset="all"):
    name = entry.name
    parts = name.split("/")
    if parts[0] != SUBTREE or any(part in ("", ".", "..") for part in parts) or "\x00" in name:
        raise ValueError(f"invalid workspace archive path: {name!r}")
    validate_subset(entry, parts, subset)
    if name in seen or entry.type not in KINDS or entry.sparse is not None:
        raise ValueError(f"duplicate or unsupported workspace archive member: {name!r}")
    if name == SUBTREE:
        if entry.type != tarfile.DIRTYPE:
            raise ValueError("workspace archive root must be a directory")
    elif name.rpartition("/")[0] not in seen or not seen[name.rpartition("/")[0]].isdir():
        raise ValueError(f"workspace archive parent is not a directory: {name!r}")
    if not (0 <= entry.uid < 0xFFFFFFFF and 0 <= entry.gid < 0xFFFFFFFF and 0 <= entry.mode <= 0o7777):
        raise ValueError(f"invalid workspace archive metadata: {name!r}")
    if entry.size < 0 or (entry.size != 0 and not entry.isfile()):
        raise ValueError(f"invalid workspace archive size: {name!r}")
    if entry.isfile() and entry.mode & 0o6000:
        raise ValueError(f"set-ID workspace file is not supported: {name!r}")
    if entry.issym() and (entry.mode != 0o777 or not entry.linkname or "\x00" in entry.linkname):
        raise ValueError(f"invalid workspace symlink metadata: {name!r}")
    if entry.islnk():
        original = seen.get(entry.linkname)
        if original is None or not original.isfile() or attributes(original) != attributes(entry):
            raise ValueError(f"invalid workspace hardlink: {name!r}")
    seen[name] = entry


def validate_subset(entry, parts, subset):
    if subset == "user" and len(parts) > 2 and parts[2] in RESERVED_PROJECTIONS:
        raise ValueError(f"reserved projection in user workspace archive: {entry.name!r}")
    if subset in ("projections", "revisions"):
        subtree = "skills" if subset == "projections" else REVISION_DIRECTORY
        if (len(parts) < 4 and not entry.isdir()) or (len(parts) > 2 and parts[2] != subtree):
            raise ValueError(f"entry is outside skill storage: {entry.name!r}")
        if subset == "revisions" and len(parts) > 3:
            if not re.fullmatch("[a-f0-9]{64}", parts[3]) or (len(parts) == 4 and not entry.isdir()):
                raise ValueError(f"invalid skill revision directory: {entry.name!r}")
            if entry.issym() or entry.islnk():
                raise ValueError(f"link inside immutable revision: {entry.name!r}")


def attributes(entry):
    stamp = entry.pax_headers.get("mtime", entry.mtime)
    return entry.uid, entry.gid, entry.mode, int(Decimal(str(stamp)).scaleb(9))


def capture(root, subset="all"):
    seen = {}
    with tarfile.open(fileobj=sys.stdout.buffer, mode="w|gz", format=tarfile.PAX_FORMAT) as archive:
        for entry, source in workspace_entries(root, subset):
            validate_entry(entry, seen, subset)
            archive.addfile(entry, source)


def manifest(root, subset="all"):
    seen = {}
    for entry, source in workspace_entries(root, subset):
        validate_entry(entry, seen, subset)
        row = [entry.name, KINDS[entry.type], entry.uid, entry.gid, entry.mode]
        if source is not None:
            row.append(hashlib.file_digest(source, "sha256").hexdigest())
        elif entry.issym() or entry.islnk():
            row.append(entry.linkname)
        print(json.dumps(row, ensure_ascii=True, separators=(",", ":")))


def apply_metadata(target, entry):
    uid, gid, mode, stamp = attributes(entry)
    os.chown(target, uid, gid, follow_symlinks=False)
    if not entry.issym():
        target.chmod(mode)
    os.utime(target, ns=(stamp, stamp), follow_symlinks=False)


def extract_entry(archive, entry, staging):
    target = staging / entry.name
    if entry.isdir():
        target.mkdir(mode=0o700)
    elif entry.issym():
        target.symlink_to(entry.linkname)
        apply_metadata(target, entry)
    elif entry.islnk():
        os.link(staging / entry.linkname, target, follow_symlinks=False)
    else:
        with archive.extractfile(entry) as source, target.open("xb") as output:
            shutil.copyfileobj(source, output)
            output.flush()
            apply_metadata(target, entry)
            os.fsync(output.fileno())


def unpack(staging, subset):
    seen = {}
    with gzip.GzipFile(fileobj=sys.stdin.buffer, mode="rb") as payload:
        with tarfile.open(fileobj=payload, mode="r|") as archive:
            for entry in archive:
                validate_entry(entry, seen, subset)
                extract_entry(archive, entry, staging)
        while payload.read(128 << 10):
            pass  # Verify the gzip trailer before publishing the subtree.
    if SUBTREE not in seen:
        raise ValueError("workspace archive has no root")
    for entry in reversed(seen.values()):
        if entry.isdir():
            target = staging / entry.name
            fd = os.open(target, DIRECTORY_FLAGS)
            try:
                apply_metadata(target, entry)
                os.fsync(fd)
            finally:
                os.close(fd)


def restore(root, subset="all"):
    volume = os.open(root, DIRECTORY_FLAGS)
    destination = root / SUBTREE
    try:
        fcntl.flock(volume, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if os.path.lexists(destination):
            raise FileExistsError("workspace restore target already exists")
        with tempfile.TemporaryDirectory(prefix=".workspace-restore-", dir=root) as tmp:
            staging = Path(tmp)
            unpack(staging, subset)
            if os.path.lexists(destination):
                raise FileExistsError("workspace restore target appeared during copy")
            (staging / SUBTREE).rename(destination)
            os.fsync(volume)
    finally:
        os.close(volume)


def projection_capture(root):
    capture(root, "projections")


def projection_manifest(root):
    manifest(root, "projections")


def projection_restore(root):
    restore(root, "projections")


def user_capture(root):
    capture(root, "user")


def user_restore(root):
    restore(root, "user")


def projection_target(root):
    entries = os.listdir(root)
    if not entries:
        print("empty")
    elif entries == [SUBTREE] and stat.S_ISDIR((root / SUBTREE).lstat().st_mode):
        print("present")
    else:
        raise ValueError("unexpected entries in projection target volume")


def projection_mark(root):
    volume = os.open(root, DIRECTORY_FLAGS)
    try:
        flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW
        try:
            marker = os.open(PROJECTION_MARKER, flags, 0o600, dir_fd=volume)
        except FileExistsError:
            info = os.stat(PROJECTION_MARKER, dir_fd=volume, follow_symlinks=False)
            if not stat.S_ISREG(info.st_mode):
                raise ValueError("projection migration marker must be a regular file")
        else:
            try:
                os.fsync(marker)
            finally:
                os.close(marker)
        os.fsync(volume)
    finally:
        os.close(volume)


if __name__ == "__main__":
    os.umask(0o077)
    operations = {
        "capture": capture,
        "restore": restore,
        "manifest": manifest,
        "projection-capture": projection_capture,
        "projection-manifest": projection_manifest,
        "projection-restore": projection_restore,
        "projection-target": projection_target,
        "projection-mark": projection_mark,
        "revision-capture": lambda root: capture(root, "revisions"),
        "revision-restore": lambda root: restore(root, "revisions"),
        "user-capture": user_capture,
        "user-restore": user_restore,
    }
    operations[sys.argv[1]](Path("/workspace-storage"))
