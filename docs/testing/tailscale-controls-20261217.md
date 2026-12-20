# Unified Tailscale controls and Helper setup

Date: 2026-12-17. Candidate: `v0.3.16-local.20261217.5`.

## Behaviour

The preservation switch now sits inside the same Tailscale card as the
built-in tailnet controls. Its former General-settings row is hidden on
builds with built-in Tailscale; older builds retain that row. The switch
uses the existing settings-save path and cannot enable preservation while
the built-in tailnet is configured. No automatic mode switch is added.

The card exposes Install Helper or Upgrade Helper for desktop builds that
can install it. Clicking first opens a confirmation; confirmation calls
only `POST /v1/helper/install`, then the existing operating-system
administrator prompt. It does not call `/v1/tun`. The Helper ships in the
app, so it requires no separate download. Installation or upgrade can
interrupt active proxy and tailnet connections briefly. A cancellation
keeps the confirmation open and never retries automatically. CLI daemons
show the command from `helper_setup` instead of offering an installer.
Helper repair stays accessible when the tailnet itself reports an error.

## Verification

- `make web`: TypeScript and production bundle PASS.
- `make vet` and `make test`: PASS with desktop tags and package scope
  `./internal/... ./cmd/linker ./mobile/...`, using one-command
  `GO111MODULE=on GOPROXY=off GOSUMDB=off`.
- Final focused Chromium/WebKit suite: **54 PASS, 0 FAIL**. New checks
  cover the single preservation switch and settings save, confirmed Helper
  upgrade, cancelled authorization, missing Helper installation entry,
  manual commands, and repair while tailnet status is unavailable. Existing
  configuration, concurrency, login, exit-node and scrolling regressions
  remain included. Three languages and both themes fit the short window.
- Screenshots: `/tmp/linker-tailscale-controls-20261217.sHUfMt/focused-final/tailnet`.
- iOS/Android shared strings and `git diff --check`: PASS.
- Isolated `make preview-app` and release `make app`: PASS. Both bundles
  and both executables pass strict signature checks, report the candidate
  version and embed the final JS/CSS exactly.

All Helper-install requests in browser tests are local fixtures. No actual
Helper, external Tailscale client, production profile or system proxy was
changed. Native GUI interaction and real Helper installation were not
performed. Production is still local.4, running in Rule/enhanced mode;
its Helper remains outdated until the person authorizes an upgrade.

## Delivery

DMG: `/Users/lionoggo/Downloads/Linker_0.3.16-local.20261217.5_macos_arm64.dmg`.
Size: 49,154,789 bytes.
SHA256: `9112256fb54cb531c216a314f4ceb800705165bb2c46ab5dd362befd8f7ffa1f`.

The image passes `hdiutil verify` and read-only mounting. Its bundle passes
strict signature checks; both executables match the candidate byte for byte.
It contains Linker.app and an Applications shortcut, without personal data
or test environment overrides. It is locally signed, not Apple-notarized.
The existing application was not replaced: installation remains manual.
After updating, use Settings → Tailscale → Upgrade Helper and confirm the
system's administrator authorization when ready for a brief interruption.
