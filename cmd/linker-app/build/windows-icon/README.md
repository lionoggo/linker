Windows uses the existing browser-extension vector mark without the macOS
icon's outer transparent padding and baked shadow. The rounded tile reaches
all four canvas edges; the mark and brand colors match icon.svg.

Regenerate with `python3 -m pip install cairosvg` then
`python3 scripts/windows-icon.py`. Release builds use committed assets.
The ICO contains 16/20/24/32/40/48/64/256 px PNG frames, each rendered directly
from the vector. The GUI embeds it as resource #3, which Wails loads for the
window; the Windows-only application PNG fallback uses the same artwork.
macOS/Linux resources retain their existing artwork.
