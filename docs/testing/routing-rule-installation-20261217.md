# Routing management: installation preparation

Date: 2026-12-17.

Historical installation record for local.1. The user subsequently chose manual DMG installation; the steps below do not authorize another automatic replacement. Later review corrections and current verification are recorded in [rule-management-review-20261217.md](rule-management-review-20261217.md). Earlier installation state and hashes are evidence from that delivery, not a fresh reading of the installed application.

## Current gate

Installation has been authorized after validation. The code checks and all 148 Chromium UI smoke checks passed in the previous validation run. Native Preview interaction validation remains incomplete: current cua-driver reads report `screen_locked`, even though the driver has Accessibility and Screen Recording permission. A request to wake and unlock the Mac is pending. No production installation was replaced.

## Candidate and protected state

- Installed version: `v0.3.15-12-ga56e8f8`, embedded sing-box `v1.14.6`.
- Current production state: running in Rule mode, enhanced mode on, system proxy on, profile revision `7a46f45bb804`.
- Candidate: `v0.3.16-local.20261217.1`, built from the reviewed local working tree with no commit, tag or push. Bundle ID `dev.linker.app`, app version `0.3.16`, no test LSEnvironment. Both executables and the bundle passed strict signature checks.
- Candidate bundle: `/tmp/linker-routing-release-20261217/Linker.app`.
- Private rollback directory: `/tmp/linker-routing-release-20261217/rollback`, containing the old application, the data directory, and the existing helper binary and launchd plist. Data files are protected with mode 0600 and private directories with mode 0700.
- Private receipt: `/tmp/linker-routing-release-20261217/installation-receipt.json`.

A copied configuration was checked through the isolated Preview API with `profile check`. It passed without applying or saving. The isolated check reports three known warnings: fallback groups use a compatible mode until the preview helper is upgraded, Tailscale bypass/coexistence, and ASN data unavailable in the isolated home. These do not establish production data availability; installed helper and rule-set state must be checked during installation. No configuration content or credentials were printed. The production profile hash was unchanged after preparation. The existing personal override remains present.

## Remaining steps

1. Wake/unlock the Mac and finish native Preview navigation, rule editing, shadow preview, apply and undo checks in its isolated fixture.
2. Confirm the candidate and rollback copies once more. Keep the current rule order and personal overrides unchanged.
3. Quit and replace only the official Linker app, preserving the existing runtime settings and profile. The former supervisor/installer deployment remains retired.
4. Upgrade the Linker Helper through the product's supported administrator flow if required. The helper version must match the application; its upgrade restarts the service. The system password prompt belongs to the user, and no password is requested or handled by the agent.
5. Launch the candidate and verify bundle hashes, reported version, API readiness, Rule mode, enhanced mode, system proxy, helper version, unchanged profile revision and current compiled rule order. Do not launch Claude or trigger Google authentication.
6. If validation fails, restore the protected installation and helper as needed, recover the original runtime state, and record the rollback outcome.

Installation is pending the native validation gate, not a further permission to install.


## Manual DMG delivery

The user switched to a Finder installation after the running application quit interrupted the agent connection. Read-only verification confirmed the production application remains `v0.3.15-12-ga56e8f8` and is running with enhanced mode, the existing helper and profile revision `7a46f45bb804`. No automatic replacement is performed in this delivery step.

A local Apple Silicon disk image was created at `/Users/lionoggo/Downloads/Linker_0.3.16-local.20261217.1_macos_arm64.dmg` (48,500,742 bytes). SHA256: `7f2331fb6ea1df66222f69fe91e770f4b95e7d35b267e4a1412e74bf48edc04f`.

The image contains Linker.app and an Applications shortcut for Finder drag-and-drop installation. It passed hdiutil verification, read-only mounting, strict application-signature verification, bundle identity/version checks, and byte-for-byte comparisons of both executables with the validated candidate. It contains no personal profile or test LSEnvironment. The app is locally signed; this package is not Apple-notarized.

The user should quit Linker, open the DMG, drag the app into Applications and choose Replace, then launch Linker from Applications. Updating the app does not replace the user's separate configuration directory. If enhanced mode reports an older helper, enabling it invokes the supported administrator upgrade flow.
