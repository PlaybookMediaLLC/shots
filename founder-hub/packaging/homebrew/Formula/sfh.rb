class Sfh < Formula
  desc "Shots Founder Hub CLI and MCP server for local meeting notes and transcripts"
  homepage "https://shots.playbookmedia.io/founder-hub"
  version "1.9.0"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v#{version}/sfh-macos-aarch64.tar.gz"
      sha256 "ea9db6583f8d06bf7aaed94fd237a39718fbb16f2dcba2e83663f0e7b0a8506c"
    end
    on_intel do
      url "https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v#{version}/sfh-macos-x86_64.tar.gz"
      sha256 "5812547d8b9339a6ab89676ae5f8d3a180927da7486f1dfe8bd3df8d4f795510"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v#{version}/sfh-linux-aarch64.tar.gz"
      sha256 "022b0d5af8e44b2e5d161e300829ed5b9742e1672396484d955e629a3daec1e2"
    end
    on_intel do
      url "https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v#{version}/sfh-linux-x86_64.tar.gz"
      sha256 "e04948d95e2f77d58fbe1a02d20de7346d7f36bb0f16a842eb56b9a28a9b344b"
    end
  end

  def install
    bin.install "sfh"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/sfh --version")
  end
end
