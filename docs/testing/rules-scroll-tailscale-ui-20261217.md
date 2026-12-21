# Rules scrolling and Tailscale desktop controls

Date: 2026-12-17. Candidate: `v0.3.16-local.20261217.4`.

## Changes

The rule table card now keeps its content height inside the page scroller.
Its previous `flex-shrink: 1` combined with `overflow: hidden` clipped long
lists without giving the parent any overflow. The search row also keeps
its height. Real wheel input now reaches both ends of a 300-rule list;
the rule tester remains fixed.

Settings now exposes a Tailscale card on supported builds, with a reviewed
configuration editor, browser login, confirmed logout, current exit-node
selection, and online/offline peers. Outbound controls cover accepted
subnets, short MagicDNS names, default exit node and LAN access. Inbound
controls cover allowed local ports, advertised subnets and offering an exit
node. The entire original block is preserved, including fields outside the
form, and the profile revision protects against concurrent edits. Existing
API, CLI, profile schema and core behaviour are unchanged.

The editor explains external-client preservation and incompatible Helpers;
it never switches either automatically. Saving an enabled configuration is
blocked while preservation is on or enhanced mode lacks a compatible
Helper. Disabling an existing block remains available. Unreadable status
blocks actions. Login links accept HTTP/HTTPS only; no key is collected.

## Verification

- Final `make web`: TypeScript and production bundle PASS.
- Final `make vet` and `make test`: PASS with desktop build tags and
  `PKGS='./internal/... ./cmd/linker ./mobile/...'`. One-command
  `GO111MODULE=on GOPROXY=off GOSUMDB=off` avoids inherited module-off
  settings and ignored local probes. No persistent environment change.
- Full real-daemon Chromium smoke suite: **159 PASS, 0 FAIL**, 346.8 s.
  Evidence: `/var/folders/h1/c_11jnyn5r399ltn5s9hxvhw0000gn/T/linker-ui-smoke-TLfFxs/log.json`.
- Final focused Chromium/WebKit suite: **44 PASS, 0 FAIL** against the final
  embedded assets. It covers reviewed save, hidden-field preservation,
  concurrency, first-time setup, removal, live exit changes, login/logout,
  status errors, capability, preservation and Helper gates; wheel scrolling
  at 1100×800 and 860×600; three languages and both themes, with accessible
  inbound fields and fixed footer in the short window.
- Focused screenshots: `/tmp/linker-scroll-tailnet-20261217.dPriWs/focused-final/tailnet`.
- The full suite ran before the final core-status action guard and wording
  refinements; the focused suite verifies those final changes. An added
  core-status check caught the older bundle leaving actions enabled; the
  final rebuild passes that check.
- iOS/Android shared-string generation and `git diff --check`: PASS.
- `make preview-app` and `make app`: PASS in independent output folders.
  Both bundles and both executables pass strict signature verification.
  Their CLI reports the candidate version; the full final JS/CSS bytes are
  embedded in both desktop executables. Native GUI interaction and real
  tailnet login/traffic were not exercised in this delivery. Focused tests
  fulfill every request locally; full smoke uses an isolated daemon home.

## Manual installation

DMG: `/Users/lionoggo/Downloads/Linker_0.3.16-local.20261217.4_macos_arm64.dmg`.
Size: 49,152,643 bytes.
SHA256: `fbe4344082f01690dc75425c36e84e581ee87d4825f09506183e41a73851733f`.

The image passes `hdiutil verify` and read-only mounting. Its application
passes strict signature verification; both executable hashes match the
candidate. It contains only Linker.app and an Applications shortcut, with
no personal data or test environment overrides. It is locally signed and
not Apple-notarized. Quit Linker, open the DMG, drag Linker.app into
Applications, choose Replace, and launch it. The separate profile stays
in place. Use the product's supported Helper update flow when needed.

Production remains `v0.3.16-local.20261217.2`, running in Rule mode with
enhanced mode and system proxy on, revision `7a46f45bb804`. Its current
preservation mode stays on; the built-in tailnet stays unconfigured. App
PID 83919 and backend PID 2750 retain their original start times. No
production application, profile, Helper, service or external Tailscale
client was modified or restarted.
