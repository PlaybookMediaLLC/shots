class Sfh < Formula
  desc "Shots Founder Hub CLI and MCP server for local meeting notes and transcripts"
  homepage "https://shots.playbookmedia.io/founder-hub"
  version "1.8.0"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v#{version}/sfh-macos-aarch64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
    on_intel do
      url "https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v#{version}/sfh-macos-x86_64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v#{version}/sfh-linux-aarch64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
    on_intel do
      url "https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v#{version}/sfh-linux-x86_64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
  end

  def install
    bin.install "sfh"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/sfh --version")
  end
end
