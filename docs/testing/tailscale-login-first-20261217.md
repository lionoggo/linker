# Tailscale login-first acceptance

Date: 2026-12-17. Candidate: `v0.3.16-local.20261217.8`.
Design: [approved interaction review](../design/tailscale-login-first/README.md).
Implementation: [scope and acceptance plan](tailscale-login-first-plan-20261217.md).

## Resulting behavior

- Settings has a compact connection card and one primary action. Login,
  connected devices, address details and QR occupy one sidebar.
- Authentication and device approval lead directly to devices. Ordinary
  use has no inbound/outbound tabs, local-port input or Save action.
- Device addresses have copy feedback. Only this device has More actions
  for optional network functions and confirmed logout. The list restores
  its scroll position after details.
- Network options provide one immediately applied exit selector, accepting
  shared subnet routes and a separate sharing form. Failed exit changes
  retain the previous selection. Sharing drafts preserve hidden fields,
  show the profile-reload impact and reject stale revisions.
- An empty local-port list now uses native local service access. Linker's
  own listeners are rejected first. Nonempty explicit restrictions remain
  in effect until a focused optional Apply clears them. Unauthorized subnet
  and internet forwarding remain blocked.
- Unchanged profile edits validate but do not save or restart. Explicit
  resource refreshes using the current profile still reload downloaded
  rule-set, subscription and location changes.

## Verification

- `make web`: PASS, including TypeScript checks and production assets.
- `make vet`: PASS, including tagged Go vet and phone/desktop platform checks.
- `make test PKGS='./internal/... ./cmd/linker ./mobile/...'`: PASS with race
  detection and the normal production feature tags.
- Additional `make test PKGS='./cmd/linker-app'`: PASS for the native browser
  dispatch contract. No real authentication URL was used.
- Focused Chromium and WebKit: **48 PASS, 0 FAIL**. Covers one-action native
  login dispatch, approval pending, browser failures, QR, copying, profile
  conflicts, exit rollback, external-mode transactions, explicit core start,
  long-list wheel input, scroll restoration and all languages/themes.
- Full real-daemon UI smoke: **159 PASS, 0 FAIL**, followed by **24 PASS,
  0 FAIL** in the focused Chromium suite. The English device-count plural
  regression was corrected before the final complete run.
- `make preview-app`: PASS in an isolated build directory. The Preview
  bundle's signature verifies; the official application was not launched,
  replaced or stopped by this work.
- Shared phone strings and `git diff --check`: PASS.
- UI images were visually inspected at 860x600, including Simplified Chinese
  device, compact Settings and dark optional-network views. They are local
  fixture renderings, not real account screenshots.

Focused evidence: `/tmp/linker-login-first-ui/tailnet`.
Full final smoke evidence:
`/var/folders/h1/c_11jnyn5r399ltn5s9hxvhw0000gn/T/linker-ui-smoke-or76su`.

## Candidate delivery

DMG: `/Users/lionoggo/Downloads/Linker_0.3.16-local.20261217.8_macos_arm64.dmg`.
Size: **49,308,133 bytes**.
SHA256: `fe0d226ae25f1fe7754367a411d4541e9300c3c29c6214a44e3ba29fa0ad3ce8`.

The application and bundled CLI contain the final HTML, JavaScript and CSS.
Both executables contain the candidate version. The arm64 application passes
strict signature verification. The DMG passes checksum verification and
read-only mounting; both mounted executables match the candidate byte for
byte. It contains the application and an Applications shortcut, without
user data. Signing is local; the package is not Apple-notarized.

## Runtime and acceptance limits

No production profile, proxy, TUN, DNS, account or Helper was operated.
The installed application remains for manual replacement. The protected
backends on ports 2336 and 19198 are listening at the final read-only check.

Applying the new backend access policy requires the updated application to
compile and load a new core configuration once. Routine viewing, copying
and polling do not reload the core. Actual profile network changes can
reload it and say so. The existing Helper check still requires a matching
application build version; an older Helper can request an explicit upgrade.

Real account login and service access between actual tailnet devices have
not been tested. Offline guards, compiler validation and local browser
fixtures verify the implementation boundaries but do not establish that
a particular remote service or tailnet access policy permits a connection.
