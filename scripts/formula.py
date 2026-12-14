"""Generate a local Homebrew formula using the exact release archive digests."""
import hashlib
import sys

from pathlib import Path

tag = sys.argv[1]

print(f"""class Gchat < Formula
  desc "Google Chat CLI and MCP server"
  homepage "https://github.com/deadpool-cant-die/gchat"
  version "{tag[1:]}"
  license "MIT"
""")
for system, os in (("macos", "darwin"), ("linux", "linux")):
    print(f"  on_{system} do")
    for cpu, arch in (("intel", "amd64"), ("arm", "arm64")):
        name = f"gchat_{tag}_{os}_{arch}.tar.gz"
        digest = hashlib.sha256((Path("dist") / name).read_bytes()).hexdigest()
        print(f'''    on_{cpu} do
      url "https://github.com/deadpool-cant-die/gchat/releases/download/{tag}/{name}"
      sha256 "{digest}"
    end''')
    print("  end\n")
print("""  def install
    bin.install "gchat", "gchat-mcp"
    prefix.install "licenses"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/gchat version")
  end
end""")
