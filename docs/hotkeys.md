# Global shortcuts

In the desktop app, open **Settings › Desktop › Global shortcuts**. All bindings start
empty. Type a combination and click **Apply** (or press Enter in the field).
**Clear** releases that action's shortcut. Escape restores the saved text.

The six actions are rule mode, global mode, direct mode, toggle system proxy,
toggle enhanced mode, and show/hide the main window. They work while Linker is
running, including when another application is in front or the window is hidden.
Quitting Linker releases its registrations.

Examples: `Cmd+Shift+L` on macOS, `Ctrl+Alt+L` on Windows or Linux. Use letters
A–Z, digits, F1–F20, Space, Enter, Tab, Escape, arrows, Overview, End, Page Up or
Page Down, together with Command/Windows, Control or Alt/Option. Shift may be
added. `CmdOrCtrl` means Command on macOS and Control elsewhere; `Super` means
Command on macOS and Windows/Super on the other desktops. The setting is text:
type the names rather than pressing the intended combination to record it.

The setting reports conflicts and registration failures beside the action.
Failed edits keep the previous binding. If a saved shortcut is unavailable at
startup, it remains saved but inactive with a reason; change it, clear it, or
click Apply to retry after releasing it in the other app. Some OS shortcuts
are reserved and may not be delivered even when the OS accepts registration.
Actions that fail (for example, enhanced mode without a working Helper) show
an action error dialog and retain a separate action-failure reason in Settings;
the binding remains active. Successful actions' warnings appear as notices in
Settings and never become error dialogs.

Mode and proxy actions use the same operations as the tray and settings UI.
They do not bypass validation, change a stopped core into a running core, or
skip enhanced mode's administrator prompt and recovery behavior. Enhanced mode
still requires the platform's supported Helper/core implementation.

Bindings are local preferences in `state.json`, never routing-profile fields.
Importing or restoring a routing configuration keeps them. There are no default
bindings to compete with other software. CLI/headless, LAN web UI and mobile
clients do not expose desktop registration controls.

## Platforms

- macOS: Wails' Carbon global hotkeys; no Accessibility permission is required
  for registering these shortcuts.
- Windows: Wails' RegisterHotKey backend, through the same interface.
- Linux X11: Wails' XGrabKey backend when an X display is available.
- Wayland and unsupported sessions: the settings section is hidden. Wails'
  portal backend can choose different keys and reports failures asynchronously;
  it cannot yet provide the synchronous registration result this UI requires.

## Development verification

Use `make preview-app` and an isolated `LINKER_HOME` and test listener ports.
Never replace or quit the official app for shortcut tests. Verify window and
mode bindings with another application in front, edit/clear them, restart the
Preview, and confirm that an occupied combination is rejected without losing
the old binding. Do not toggle the real machine's proxy or enhanced mode in an
automated shortcut test; the shared action methods are covered with test doubles.

Unit tests cover normalization, conflicts, failed preference writes, startup
failures/retry, stale callbacks and local persistence. UI smoke tests use an
explicit desktop-API fixture for editing/error states and screenshots; those
checks do not prove native OS registration or background delivery.
