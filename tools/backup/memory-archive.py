"""Archive only immutable Markdown revisions referenced by the memory database."""

import os
from pathlib import Path
import re
import stat
import sys
import tarfile


ROOT = Path("/memory-storage")
NAME = re.compile(r"[0-9a-f]{64}\.md\Z")
MAX_RECORD = 65536


def capture():
    with tarfile.open(fileobj=sys.stdout.buffer, mode="w|gz") as archive:
        for line in sys.stdin:
            name = line.strip() + ".md"
            if not NAME.fullmatch(name):
                raise ValueError("invalid published memory revision name")
            fd = os.open(ROOT / name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
            with os.fdopen(fd, "rb") as record:
                info = os.fstat(record.fileno())
                if not stat.S_ISREG(info.st_mode) or info.st_size > MAX_RECORD:
                    raise ValueError("invalid published memory revision file")
                member = tarfile.TarInfo(name)
                member.size = info.st_size
                member.mode = 0o600
                archive.addfile(member, record)


def restore():
    with tarfile.open(fileobj=sys.stdin.buffer, mode="r|gz") as archive:
        for member in archive:
            if not NAME.fullmatch(member.name) or not member.isfile() or not 0 <= member.size <= MAX_RECORD:
                raise ValueError("invalid memory archive record")
            with archive.extractfile(member) as record:
                fd = os.open(ROOT / member.name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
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
