cask "shots-founder-hub" do
  arch arm: "aarch64", intel: "x86_64"

  version "1.9.0"
  sha256 arm:   "55752c37fb7eed93cec4de73163ccecc608c2df534369fbc43b922e29111cf38",
         intel: "e2c56d6c2733e7cae0c78c6eb5c1023ce816a09ecfa69fa146aa179dd46d4a32"

  url "https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v#{version}/shots-founder-hub-macos-#{arch}.dmg",
      verified: "github.com/PlaybookMediaLLC/shots/"
  name "Shots Founder Hub"
  desc "Local-first meeting notes, transcription, and launch capture for Shots"
  homepage "https://shots.playbookmedia.io/founder-hub"

  livecheck do
    url "https://shots.playbookmedia.io/founder-hub/updater/latest.json"
    strategy :json do |json|
      json["version"]
    end
  end

  depends_on macos: ">= :sequoia"

  app "Shots Founder Hub.app"
  binary "#{appdir}/Shots Founder Hub.app/Contents/MacOS/sfh"

  zap trash: [
    "~/Library/Application Support/com.playbookinteractivemediallc.app",
    "~/Library/Caches/com.playbookinteractivemediallc.app",
    "~/Library/Preferences/com.playbookinteractivemediallc.app.plist",
    "~/Library/Saved Application State/com.playbookinteractivemediallc.app.savedState",
  ]
end
