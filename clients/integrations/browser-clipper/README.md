# Shots Browser Clipper

Lightweight, user-triggered Manifest V3 Chrome/Arc/Brave extension for clipping hooks, quotes, and product pages directly into Shots.

## Privacy & Safety Design

- **Zero background scripts or cookie scraping.** Uses `activeTab` only when you explicitly click the extension icon.
- **No automated posting or auto-replying.** Clips go directly into your Shots **Swipe File** (`POST /api/v1/swipe-items`) or open Shots Studio in a new tab.
- **Scoped API key.** Uses a workspace API key with `draft:write` stored locally in Chrome extension storage.

## Load Unpacked (Chrome / Arc / Brave)

1. Open `chrome://extensions` and enable **Developer mode**.
2. Click **Load unpacked** and select `clients/integrations/browser-clipper`.
3. Create an API key with `draft:write` in Shots under **Settings → Agents & API keys** and paste it into the popup once.
