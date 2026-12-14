"""Check release contents, architecture, checksums and portable file metadata."""
import hashlib
from pathlib import Path
import struct
import tarfile

dist = Path("dist")
checks = {}
for line in (dist / "checksums.txt").read_text().splitlines():
    digest, name = line.split()
    assert hashlib.sha256((dist / name).read_bytes()).hexdigest() == digest
    checks[name] = digest

formula = (dist / "gchat.rb").read_text()
assert len(checks) == 5 and "gchat.rb" in checks
for system in ("darwin", "linux"):
    for arch in ("amd64", "arm64"):
        name, = [n for n in checks if n.endswith(f"_{system}_{arch}.tar.gz")]
        assert name in formula and checks[name] in formula
        with tarfile.open(dist / name) as archive:
            assert any("modelcontextprotocol/go-sdk@" in n for n in archive.getnames())
            for f in archive:
                assert not (f.uid or f.gid or f.uname or f.gname or f.mtime or f.pax_headers)
                assert f.isfile() and ".." not in Path(f.name).parts
                if f.name in {"gchat", "gchat-mcp"}:
                    assert f.mode == 0o755
                    data = archive.extractfile(f).read()
                    if system == "linux":
                        assert data.startswith(b"\x7fELF")
                        assert struct.unpack_from("<H", data, 18)[0] == {"amd64": 62, "arm64": 183}[arch]
                    else:
                        assert data.startswith(bytes.fromhex("cffaedfe"))
                        assert struct.unpack_from("<I", data, 4)[0] == {"amd64": 0x1000007, "arm64": 0x100000c}[arch]
                else:
                    assert f.name.startswith("licenses/") or f.name in {"LICENSE", "README.md", "README.ko.md"}
            for item in ["gchat", "gchat-mcp", "LICENSE", "README.md", "README.ko.md", "licenses/Go-LICENSE"]:
                assert archive.getmember(item).size
        print(name, "verified")
