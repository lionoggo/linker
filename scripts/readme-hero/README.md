# README hero

The pictures at the top of the READMEs (`docs/assets/linker-hero-en.webp`,
`linker-hero-zh.webp`): the desktop window with two iPhone screens beside
it. Fixture data only, the same on every device: six lines, Japan · Tokyo
(Tokyo 01, 46 ms) in use, 634 KB/s down; no real names, addresses or
subscriptions.

1. **Desktop window** (`desktop.cjs`): the built UI in Chromium at
   1198 x 858 (2x) against a real daemon with six fixture lines that reach
   nothing; traffic, latency, places, apps online, the network check and
   the subscription come from fixtures in the script. `window.py` draws the
   window (rounded corners, edge, shadow) on a 2560 x 1880 canvas.

   ```bash
   make build && make web
   node scripts/readme-hero/desktop.cjs --lang en --out docs/assets/linker-home-en.png
   node scripts/readme-hero/desktop.cjs --lang zh --out docs/assets/linker-home.png
   ```

2. **Phone screens**: `make ios-screenshots` on a Mac, or the CI
   `ios-screenshots` artifact (`01-home-connected`, `18-data-usage`, and
   `31-zh-home-connected`, `32-zh-data-usage` in Simplified Chinese); see
   docs/ios-design.md.

3. **Compose** (`compose.py`): the window and the two phones, side by side,
   in a drawn device frame; 2000 px wide WebP, about 100 KB.

   ```bash
   python3 scripts/readme-hero/compose.py --mac docs/assets/linker-home-en.png \
     --phones shots/01-home-connected-light.png shots/18-data-usage-light.png \
     --out docs/assets/linker-hero-en.webp
   python3 scripts/readme-hero/compose.py --mac docs/assets/linker-home.png \
     --phones shots/31-zh-home-connected-light.png shots/32-zh-data-usage-light.png \
     --out docs/assets/linker-hero-zh.webp
   ```

Needs Playwright's Chromium (`require('playwright')`) and Pillow. Check
the result on a white and a dark (#0d1117) background before committing.
