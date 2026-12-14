"""Package only regular files with portable metadata and stable timestamps."""
import gzip
from pathlib import Path
import sys
import tarfile

root = Path(sys.argv[1])
with open(sys.argv[2], "wb") as raw, gzip.GzipFile(filename="", fileobj=raw, mode="wb", mtime=0) as stream:
    with tarfile.open(fileobj=stream, mode="w", format=tarfile.USTAR_FORMAT) as archive:
        for path in sorted(root.rglob("*")):
            if path.is_dir():
                continue
            assert path.is_file() and not path.is_symlink()
            info = tarfile.TarInfo(path.relative_to(root).as_posix())
            info.size = path.stat().st_size
            info.mode = 0o755 if info.name in {"gchat", "gchat-mcp"} else 0o644
            with path.open("rb") as source:
                archive.addfile(info, source)
