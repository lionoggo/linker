# Helper compatibility and tailnet address diagnosis

Date: 2026-12-17. Candidate: `v0.3.16-local.20261217.9`.

## Fix

Helper readiness now checks the privileged RPC generation and the core
engine/version, independently of the desktop application release number.
The Helper advertises a protocol generation in its existing info response.
Legacy Helpers that predate this field remain compatible when they advertise
the established named-DNS and embedded-tailnet contract and run the matching
core. Unknown generations, unknown legacy capability sets and mismatching
cores still require an update. The compatibility probe is one bounded read.

The dual core forwards this check using its local engine metadata. Direct
in-process test adapters retain their engine compatibility check. The daemon
distinguishes an unreachable Helper from an incompatible one. CLI
`linker helper status` adds `compatible` and, on probe failure,
`compatibility_error`. Upgrade wording describes core/protocol requirements.

No privileged Helper, production profile or running service was changed.
The candidate CLI was used only to query the currently installed Helper.
It reported installed=true, answering=true, core_running=true and
compatible=true for the existing `.20261217.7` Helper and its v1.14.6 core.
The production Helper process and its start time remained unchanged.

## Connection diagnosis

The embedded and standalone Tailscale clients are separate node identities
with separate addresses, even on the same computer. The standalone client's
backend was Stopped; the embedded node was Running. The person confirmed
that their iPhone's screen-sharing connection failed using the standalone
node's old address and succeeded using the embedded node's current address.
This failure was therefore caused by selecting the inactive node's address.

Read-only service probes found SSH and VNC listening and obtained SSH and
RFB protocol banners through loopback and the embedded node's address.
Actual Helper connection metadata showed the iPhone reaching TCP 5900 via
the local DIRECT rule, with approximately 18 MB and subsequent multi-MB
transfers. No authentication or desktop payload was read. System firewall
was disabled. These observations corroborate the person's successful test.

Keep the embedded mode and update the remote client's saved destination to
the embedded node's address. Ordinary access requires no additional inbound
or outbound setup. Enabling the standalone client merely to restore its old
address is not needed for this solution. Detailed device addresses are kept
in a private local diagnostic record outside the repository.

A local ping-to-self probe did not respond, while TCP services did. This is
a separate ICMP-path observation and is not the cause of the reported VNC
failure. No ICMP, VPN, routing, DNS or upstream-module change was made.

## Verification and delivery

- `make web`: PASS, including TypeScript and embedded UI assets.
- `make vet` and full tagged `make test`: PASS with race detection.
- Compatibility tests: matching legacy Helper with a different application
  release, explicit protocol, unknown protocol, missing legacy capabilities,
  different engine/core, request deadline and no lifecycle changes.
- Focused Chromium/WebKit interface suite: 48 PASS, 0 FAIL.
- `make preview-app`: PASS in an isolated directory; signature verified.
- Candidate application and bundled CLI: arm64, strict signature PASS.
- DMG checksum, read-only mount and both executable comparisons: PASS.
- Actual installed Helper queried with the candidate: compatible=true.
- `git diff --check` and shared phone strings: PASS.

DMG: `/Users/lionoggo/Downloads/Linker_0.3.16-local.20261217.9_macos_arm64.dmg`.
Size: 49,134,443 bytes.
SHA256: `b85127d6029a4b990f93b2d954d1a8a43d04eee51e97a9c0fa560dba462fee16`.

The package is locally signed and not Apple-notarized. The installed
application remains for manual replacement. Updating to this application
does not require upgrading the existing compatible Helper or logging into
Tailscale again. This work did not replace or restart the production app.
