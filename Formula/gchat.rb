class Gchat < Formula
  desc "Google Chat CLI and MCP server"
  homepage "https://github.com/deadpool-cant-die/gchat"
  url "https://github.com/deadpool-cant-die/gchat.git", tag: "v0.1.0"
  version "0.1.0"
  license "MIT"

  depends_on "go" => :build

  def install
    ENV["CGO_ENABLED"] = "0"
    bin.mkpath
    system "go", "build", "-trimpath", "-buildvcs=false", "-o", bin, "./cmd/..."
    system "bash", "scripts/notices.sh", prefix/"licenses", bin/"gchat", bin/"gchat-mcp"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/gchat version")
  end
end
