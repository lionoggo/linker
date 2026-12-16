# Rule management review corrections

Date: 2026-12-17.

## Corrections

1. Apply conflicts close the editor or move/remove draft and refresh the list. The user selects the target again. Old indexes are never automatically previewed against a changed configuration, including after concurrent insertion or removal.
2. Preview baselines include the current network fingerprint, covering all inputs used by SUBNET. A network switch rejects the old preview before writing configuration or recovery history; a fresh preview shows the new routing result.
3. Request references and the Rules list use configured rule identity independently of live group selections. A separate `preview_base` binds personal selections, network choices and observations. The rule tester invalidates its result on that baseline without losing input; historical request references remain unchanged.
4. Existing application selectors compare their actual live member before reporting no change. A manual choice removes that group's network overlay, remains a fast selection without rule movement or reload, and dry-run preserves the live choice. Unavailable live state is not treated as proof of a no-op.
5. Category presets check every changed condition for certain shadowing, including later members of a multi-condition preset. A completely covered new member blocks the operation. Existing covered members retain in-place updates with explicit warning feedback.

The rule model and profile/backup schemas remain unchanged. Compatibility mutation endpoints still work. New `preview_base` is additive; older clients can keep using the configured revision for request navigation. The earlier local.2 installation image does not contain these corrections.

## Regression coverage

Daemon tests cover network changes in both directions, no writes or recovery points after a stale preview, configured request references before/after live selection, preserved historical references, module changes, real selector state versus saved state, app dry-run/no-op behavior, module/override category shadows, later category members and covered existing updates.

The browser suite covers all six combinations of update/remove/move and concurrent insert/remove. It checks that conflicts close the draft without another preview, preserve unrelated conditions and require a fresh target selection. A separate browser case checks that selection invalidates hypothetical test results while preserving configured revision and input. Existing Google/Claude, exact Chrome Helper, stable order, device/module/override, backup/restore and CLI/MCP tests remain included.

## Verification

Final `make vet` and complete tagged `make test` race checks passed using the formal package scope `./internal/... ./cmd/linker ./mobile/...` with one-command `GO111MODULE=on GOPROXY=off GOSUMDB=off`. This avoids the inherited module-off setting and ignored local probes in bin; no permanent environment setting or unrelated file was changed. The static checks also compile the iOS/Android service and inspect the Darwin/Windows app targets.

TypeScript checking, `make web`, iOS/Android shared-string generation and patch whitespace checks passed. The embedded frontend matches the fixed UI test copy byte for byte. Final `make ui-smoke` passed **159 checks with zero failures** in 348.3 seconds, including all six concurrent conflict cases and live-selection test invalidation. The first browser run completed the behavioral assertions but classified the six expected Chromium 409 resource messages as errors; the harness now accepts only the single independently verified apply conflict in each case and retains other failures. Final evidence: `/var/folders/h1/c_11jnyn5r399ltn5s9hxvhw0000gn/T/linker-rule-review-e_ftzkxk/ui-smoke-final/log.json`.

The final Preview and official-flavor app builds passed strict signature verification. Tests use temporary homes and independent loopback ports. No official application, personal profile, real Claude session or Google login was operated.

The native Preview was built with `make preview-app` and passed strict signature verification. Its independent API confirmed the expected candidate version, stopped core and isolated sample rules. cua-driver could discover its window but returned `screen_locked`, so native interaction acceptance is incomplete. The system proxy observed by status belongs to the host; Preview did not acquire proxy ownership or change it.

## Manual delivery

Candidate: `v0.3.16-local.20261217.3`. DMG: `/Users/lionoggo/Downloads/Linker_0.3.16-local.20261217.3_macos_arm64.dmg`. SHA256: `fa5094138220d408a027e6c86f55cd71b93fe837e75226c26e08e412471d193c`. Size: 49,185,227 bytes.

The image was verified and mounted read-only. Its application and both executables passed strict signature checks and byte-for-byte comparison with the final official-flavor build; the packaged CLI reported the expected candidate version. The bundle has no test LSEnvironment or personal data and includes an Applications shortcut. It is locally signed and is intended for manual installation; the official app was not replaced or quit. The isolated Preview process was stopped after confirming it had no core, helper or system-proxy ownership.
