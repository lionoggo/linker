# Rule management capability restoration

Date: 2026-12-17. Candidate: `v0.3.16-local.20261217.2`.

The capability checks below describe the earlier candidate only. A later isolated review reproduced five correctness defects in conflict retry, SUBNET preview state, request references after selection, app-route no-op detection and category shadowing. This candidate is superseded by the fixes and verification recorded in [rule-management-review-20261217.md](rule-management-review-20261217.md); its earlier 152 passing UI checks do not establish those behaviors.

## Changes

The Rules page restores a compact table with a dedicated type column and inferred condition-role tags. The test bar remains above the scrolling list, with optional process and port inputs directly available. Profile rules removed by an override are shown struck through by default and retain edit, move and delete actions; effective-source rules remain read-only at their source. Device move boundaries are checked in the UI before making a draft.

The shared RuleForm restores direct Form/Text selection and one type/value/outbound flow. Text mode has no independent outbound selector: its rule text is authoritative. Form/Text conversion retains the parsed outbound. The editor uses the wider existing modal, and insertion choices use effective display numbers without changing their stable condition anchors. Inactive rows and previews distinguish configured positions from effective numbers.

Configuration and source changes clear old test results without deleting test inputs. Late explanations from an invalidated request are ignored, and highlighting also checks the rule text. Preview examples expand on demand and show changed matches first, retaining uncertainty indicators and always-visible certain shadowing. Move drafts list crossed profile conditions.

Manage rule sources provides direct tabs for rule lists, modules and temporary rules. Rule-list subscriptions can be removed with their own routing rules. Subscribing alone still adds no route. The backend rule/backup schemas and stable default insertion behavior are unchanged.

## Verification

`make vet`, complete tagged race tests, TypeScript checking and the production frontend build passed. iOS/Android shared-string generation and patch whitespace checks passed.

New browser coverage exercises direct process/IP/keyword/logical creation, raw-text outbound authority and Form/Text conversion, inactive-rule moves/deletes, insertion numbering with an override and hidden base row, a 300-row list with a visible test bar, stale-result invalidation, and subscription removal that preserves unrelated rules. Existing stable order, shadow resolution, undo, modules, temporary rules and three-language checks remain in the full suite.

The native Preview has a separate LINKER_HOME and OS home, a random API port, stopped core, no system proxy and no TUN. Native navigation, direct type selection, text-only outbound authority, save and recovery-point Undo passed through cua-driver; the fixture rules were independently checked against the original baseline after Undo. Direct source tabs and empty states were also checked. No official app or personal profile was operated during this repair.

The final full UI suite passed 152 checks with zero failures in 320.2 seconds. Evidence: `/var/folders/h1/c_11jnyn5r399ltn5s9hxvhw0000gn/T/linker-ui-smoke-kghvFy/log.json`. Review screenshots: `/tmp/linker-rule-fidelity-release-20261217/rules.png` and `rule-editor.png`. The manual-install DMG contains the official-flavor application and an Applications shortcut; it has no test environment and is checked by read-only mounting, strict signature verification and executable hash comparison. No commit, push or automatic installation is performed.


## Manual delivery

DMG: `/Users/lionoggo/Downloads/Linker_0.3.16-local.20261217.2_macos_arm64.dmg`. SHA256: `0fa81903a8de4c48745cded323f6d002b3aa5f19de352e4abf79571a032de4c8`. Candidate version: `v0.3.16-local.20261217.2`. The image contains the official-flavor app and an Applications shortcut, was mounted read-only, and passed strict signature and executable consistency checks. It contains no personal data or test LSEnvironment. The installed application was not replaced.
