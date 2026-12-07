"""Archive private Git objects and pre-migration files for memory restore."""

import os
from pathlib import Path
import re
import stat
import sys
import tarfile


ROOT = Path("/memory-storage")
NAME = re.compile(r"[0-9a-f]{64}\.md\Z")
GIT_FILE = re.compile(
    r"space-[0-9a-f]{64}/\.git/(?:HEAD|config|refs/heads/[a-z]+|"
    r"objects/(?:[0-9a-f]{2}/[0-9a-f]{38}|pack/pack-[0-9a-f]{40}\.(?:idx|pack)))\Z"
)
MAX_RECORD = 16 * 1024 * 1024


def capture():
    with tarfile.open(fileobj=sys.stdout.buffer, mode="w|gz") as archive:
        for line in sys.stdin:
            name = line.strip() + ".md"
            if not NAME.fullmatch(name):
                raise ValueError("invalid published memory revision name")
            add_record(archive, name)
        for repository in sorted(ROOT.glob("space-*/.git")):
            for parent, dirs, files in os.walk(repository, followlinks=False):
                dirs.sort()
                for file in sorted(files):
                    name = (Path(parent) / file).relative_to(ROOT).as_posix()
                    if GIT_FILE.fullmatch(name):
                        add_record(archive, name)


def add_record(archive, name):
    fd = os.open(ROOT / name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as record:
        info = os.fstat(record.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_size > MAX_RECORD:
            raise ValueError("invalid published memory record")
        member = tarfile.TarInfo(name)
        member.size = info.st_size
        member.mode = 0o600
        archive.addfile(member, record)


def restore():
    with tarfile.open(fileobj=sys.stdin.buffer, mode="r|gz") as archive:
        for member in archive:
            if not (NAME.fullmatch(member.name) or GIT_FILE.fullmatch(member.name)) or not member.isfile() or not 0 <= member.size <= MAX_RECORD:
                raise ValueError("invalid memory archive record")
            path = ROOT / member.name
            for parent in reversed(path.relative_to(ROOT).parents):
                target = ROOT / parent
                target.mkdir(mode=0o700, exist_ok=True)
                if not stat.S_ISDIR(target.lstat().st_mode):
                    raise ValueError("invalid memory archive directory")
            with archive.extractfile(member) as record:
                fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
                with os.fdopen(fd, "wb") as target:
                    target.write(record.read())
                    target.flush()
                    os.fsync(target.fileno())


if sys.argv[1:] == ["capture"]:
    capture()
elif sys.argv[1:] == ["restore"]:
    restore()
else:
    raise SystemExit("expected capture or restore")
