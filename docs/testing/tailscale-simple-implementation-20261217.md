# Simplified Tailscale desktop implementation

Date: 2026-12-17. Candidate: `v0.3.16-local.20261217.6`.

## Behaviour

The Settings card contains only mode, status and Open Tailscale. A single
right-side panel shows authentication links/QR codes before login, then
this device and peers grouped by account. Device details provide copyable
account/address values and local-only logout. Back returns to the list;
Close returns to Settings. Connection, outbound and inbound options are
behind Tailnet settings, with a reviewed save and preserved hidden fields.

Mode changes use the additive `preserve_external` request field to save the
built-in profile block and external preservation in one revision-checked
transaction. The status returns a profile revision even when unconfigured.
Invalid configuration, a stale revision or a connected external client in
enhanced mode cannot save one part of the switch. The CLI exposes the same
operation with `--preserve-external=true|false`. Existing requests without
the field retain their behaviour.

The local account is matched to the upstream user group by user ID;
unknown owners are not inferred from another device's account. Browser
login links accept HTTP/HTTPS only, and QR codes are generated locally.
Opening the panel is read-only. A stopped core starts only on an explicit
Start Linker and sign in action, without acquiring system-proxy ownership.

An existing Undo notification could intercept a dialog's apply button. The
modal layer now sits above notifications; the browser checks the apply
button's actual hit target. Authentication and Helper authorization errors
also appear inside the active dialog. Copied address rows display a check.

## Verification

- Final `make web`: TypeScript and production bundle PASS.
- Final `make vet` and `make test`: PASS with the desktop tags and package
  scope `./internal/... ./cmd/linker ./mobile/...`. One-command
  `GO111MODULE=on GOPROXY=off GOSUMDB=off`; no persistent environment edit.
- Final `make ui-smoke`: **159 PASS, 0 FAIL** in the full real-daemon suite
  (292.3 s), followed by **20 PASS, 0 FAIL** in the focused Chromium suite.
  Evidence: `/var/folders/h1/c_11jnyn5r399ltn5s9hxvhw0000gn/T/linker-ui-smoke-cPPclK/log.json`.
- Separate final focused Chromium/WebKit run: **40 PASS, 0 FAIL**. Covers
  card/panel scope, device copying and local-only logout, one dialog,
  settings tabs, hidden-field preservation, concurrent conflict, live exit
  choices, atomic modes, Helper cancellation, failed login, QR and status
  transitions, unavailable/legacy builds, real wheel input on 300 rules,
  three languages and both themes in a short window.
  Screenshots: `/tmp/linker-tailscale-simple-20261217.3tSRCS/focused-final/tailnet`.
- Go tests prove atomic dry-run/commit, no partial writes on validation,
  conflict or external-client refusal, legacy off behaviour, CLI integration
  and correct local-owner matching.
- iOS/Android shared-string checks and `git diff --check`: PASS.
- Isolated `make preview-app` and release `make app`: PASS. Both bundles
  and both executables pass strict signature checks and report the candidate
  version; their embedded JS/CSS matches the final frontend byte for byte.

## Native Preview

An actual Preview bundle was launched with a temporary LINKER_HOME and
independent loopback ports. State requested no core or proxy startup. Cua
Driver background actions opened Settings and Tailscale, entered Tailnet
settings, returned to the status panel, and closed it back to Settings;
each transition was observed in the accessibility tree and captured.

Native captures: `/tmp/linker-tailscale-simple-20261217.3tSRCS/native-tailnet-panel.png`,
`/tmp/linker-tailscale-simple-20261217.3tSRCS/native-return-panel.png`, and
`/tmp/linker-tailscale-simple-20261217.3tSRCS/native-settings-final.png`.

The native API reported the candidate version and a stopped core. Before
closing, it owned no core, system proxy or Helper. The Preview exited
cleanly and its previous CLI link was restored exactly. No real tailnet
login, external-client control, Helper installation or traffic acceptance
was performed. Browser authentication tests use only local fixtures.

## Manual delivery and protected state

DMG: `/Users/lionoggo/Downloads/Linker_0.3.16-local.20261217.6_macos_arm64.dmg`.
Size: 49,144,476 bytes.
SHA256: `02180c17932baf14c3436d11b0b14cc7553f8663473a683b8c6376e7009157c7`.

The DMG passes hdiutil verification and read-only mounting. Its application
passes strict signature checks, and both executables match the candidate
byte for byte. It includes only Linker.app and an Applications shortcut,
without personal profiles or test environment overrides. It is locally
signed and not Apple-notarized. Quit Linker, replace the app using the DMG,
and relaunch. Update the Helper through the supported confirmation flow if
it reports an older version. Mode switching and login remain explicit user
actions after installation.

Production was not replaced. Final read-only verification reports
`v0.3.16-local.20261217.5`, running in Rule/enhanced mode with the system proxy on,
revision `0e582aff25fc`, Helper `ready`, external preservation
`True`, and built-in configured
`False`. The independent backend still listens on
2336 and 19198 under PID 2750. No production profile, service or external
Tailscale client was changed or restarted.
