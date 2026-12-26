# dmgbuild settings for Linker's DMG (scripts/mac-package.sh): the app on
# the left, Applications on the right, nothing else shown. Coordinates are
# icon centres in points from the window's top left.
import os.path

app = defines["app"]  # noqa: F821 (given by dmgbuild)
appname = os.path.basename(app)

# LZMA needs macOS 10.15+; Linker itself requires macOS 12+.
format = "ULMO"
filesystem = "HFS+"
files = [app]
symlinks = {"Applications": "/Applications"}

window_rect = ((240, 160), (560, 340))
default_view = "icon-view"
show_status_bar = False
show_tab_view = False
show_toolbar = False
show_pathbar = False
show_sidebar = False
show_icon_preview = False

arrange_by = None
icon_size = 112
text_size = 13
label_pos = "bottom"
icon_locations = {
    appname: (140, 150),
    "Applications": (420, 150),
}
