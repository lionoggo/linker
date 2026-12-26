# Windows enhanced mode: release gates

Status (2026-12-07): **paused**. The owner selected the "elevated app" variant
for Windows enhanced mode: one UAC prompt, Linker restarts elevated, and the
core creates the TUN interface in-process; there is no Linker Helper service.
See [enhanced mode](enhanced-mode.md#windows-the-app-runs-elevated) for the
model that ships. This file is kept as the paused SYSTEM-service design and
its release gates, not as the current implementation plan. The merged M1
transport/service foundation stays in the tree but the app does not use it on
Windows.

## Service-path state (paused)

| Area | Implemented | Still required before enabling |
|---|---|---|
| Service | LocalSystem, protected installation/data directories, owner metadata, SCM startup checkpoints, serialized install/rollback | Controlled install/upgrade/rollback/uninstall, interruption and slow-start acceptance on Windows |
| Transport | Local named pipe, installation-owner SID check, client validation of the SCM server process, bounded connections | Real ordinary-owner denial probes for token duplication and process memory access; impersonation/PID replacement attacks |
| Config | Shared filtering and Unix handle-to-private-copy inputs | Windows object-based path authorization and actual client-token AccessCheck; complete sing-box filesystem capability audit |
| TUN | sing-tun embeds architecture-specific Wintun and loads it from memory | Driver/signature/license verification, Windows routes/DNS/recovery and VPN coexistence acceptance |
| App | Ordinary unprivileged proxy core | Windows setup UI, safe handoff/fallback, recovery reporting; keep the activation gate closed meanwhile |

M2a audit work is checkpointed separately as `3aa07db` (WIP), not a completed
security boundary. It includes a pinned sing-box field/consumer inventory and
capability whitelist; the latest regressions and the full suite remain unrun.
No successful native service lifecycle or TUN acceptance is claimed.

## Identity and command boundary

“Current user” means the **user who installed this Helper**, recorded from the
authenticated installation token. Switching Windows users does not transfer
ownership. Changing ownership requires an explicit elevated reinstall after
stopping the old installation. Preview has separate service, pipe, files,
AppUserModelID and ports; neither flavor can control the other.

Change the pipe to `\\.\pipe\ProtectedPrefix\Administrators\LinkerHelper[.Preview]`
and refuse unsupported protected-namespace behavior, without a fallback to an
unprotected name. Keep local-only and first-instance protection. SYSTEM/admins
may create the server; the ordinary owner ACE permits only read/write **data**,
read attributes and synchronize, excluding FILE_CREATE_PIPE_INSTANCE, WRITE_DAC
and WRITE_OWNER. The client must request those exact rights rather than generic
write rights. Add a Medium mandatory label with no-write-up and verify the
effective DACL in native tests. Ordinary-user control of a SYSTEM core is a
deliberate attack-surface increase over an administrator-only VPN service.

Choose **SecurityIdentification**, replacing anonymous SQOS for the privileged
channel on both ends together. After reading the bounded initial message,
temporarily call ImpersonateNamedPipeClient on a locked OS thread, open its
identification token, verify owner TokenUser, integrity at least Medium, not
AppContainer and not restricted, then revert before dispatch. Retain only a
connection-bound identification token for AccessCheck, never an executable
impersonation/delegation token. Failure to obtain/validate/revert it closes the
connection. Kernel client PID plus a held process handle is an additional check,
not a substitute for the effective token. Test restricted/low-integrity,
AppContainer and thread-impersonating callers and pipe squatting while stopped.
Never authorize a SID/home supplied in JSON. Any temporary thread impersonation
must be reverted on every path and must never span HTTP handler execution or
privileged operations. Reconnect obtains a new token; do not reuse a cached SID.
The client in turn verifies the protected SCM configuration, expected image and
RUNNING process identity before sending configuration. A pipe name or PID alone
does not authenticate the server.

The protocol permits only versioned, typed operations: status/health, validated
Check/Start/Stop, group selection, bounded connection/statistics queries and
explicitly audited network inspection. Establish method, schema, payload size,
deadline, concurrency and generation limits before dispatch. Reject unknown
methods/fields, stale generations and unsupported configuration features.
In particular, replace deny-list sanitization with a **version-pinned config
allow-list**, covering every nested object/array and rejecting unknown fields
instead of deleting them. `tls.acme.data_directory`, Tailscale
`state_directory` and all unreviewed disk writers are forbidden even without a
`_path` suffix. Review the field and consumer inventory on every sing-box bump;
a successful core Check alone is not policy validation. Any retained `/test`
or `/download` facility accepts only bounded HTTP(S), validates redirects, and
uses a separate client with no ambient proxy, credentials, cookies or reuse of
authenticated core transports. Disable these routes until that contract passes.
Privileged RPC must not expose arbitrary downloads, file access, shell commands,
DLL paths, service accounts, install destinations or raw sing-box configuration
outside the reviewed compiler subset. Existing remote routes must be audited
against this list; sharing a transport does not authorize every route.
Install/update/uninstall remain a separate elevated lifecycle entry point.

Before **any SYSTEM filesystem I/O**, lexically reject UNC/network, `\\?\`,
`\\.\`, GLOBALROOT, device/reserved names, ADS and ambiguous Windows spellings.
In particular, do this before EvalSymlinks or other normalization that opens the
source; otherwise even a rejected UNC input could trigger machine-account NTLM.
The initial lexical guard accepts only non-root drive-absolute spellings with
backslashes and rejects ambiguous components, DOS device names (including
superscript COM/LPT variants) and ADS. Legal `$ % { } ~` filename characters
remain literal; the handle walk never expands them. It checks both source
and home before querying drive mappings or opening an object. The next layer
pins a local native hard-disk volume, opens one component at a time relative to
a held directory with `FILE_OPEN_REPARSE_POINT`/`OBJ_DONT_REPARSE` and no recall,
and rejects all reparse/placeholder/offline objects. Ancestors deny write/delete
sharing while held. Source ancestry requires the same native volume device plus 128-bit file identity,
including case/8.3 aliases, rather than a lowercased string prefix. Startup home
validation uses the same walk. Network/subst mappings and unsupported volumes
are rejected before object open. This inspects metadata only; it does not yet
provide client-token authorization. Production preparation rejects nonempty
file inputs until token AccessCheck and copying from the same held handle exist.
Windows core activation remains disabled.
For file inputs, use the caller's verified token for AccessCheck, then validate
the opened object's volume/file identity, owner and anchored home ancestry.
Walk and hold directory handles; reject reparse points (including ancestors),
network homes, cloud placeholders and unsupported device/alternate-stream names.
Handle case aliases and 8.3 names by object identity, not lowercased strings.
Copy bounded input from the **same authorized handle** into a private generation
directory, then pass only the copies to the core. Never reopen the user's path
as SYSTEM. All path expansion and hidden plugin/file consumers must be covered
by the capability policy. Check generations are deleted after use; a running
generation remains until its core exits.

## Installation, upgrade, uninstall and rollback

1. Preflight service identity, disk, ports, owner, payload architecture/hash and
   protocol compatibility without changing networking. Use one UAC prompt for
   the fixed lifecycle action, preserve the original requesting owner, and reject
   ownership mismatches. Never use a caller-chosen elevated destination.
   For same-user elevation, verify the linked unelevated token. For alternate
   administrator credentials, do **not** record that administrator as owner:
   the pre-UAC launcher maintains a live, random one-use rendezvous. The elevated
   installer verifies the kernel-reported pipe-server PID, holds the launcher
   process handle, verifies its signed image against the pinned release manifest,
   and derives SID/profile from its real non-elevated token. Bind nonce, target
   flavor, release digest and action to this channel; the launcher authenticates
   the elevated peer before handing over. A nonce, claimed PID, parent PID,
   environment variable or JSON SID alone is insufficient. Reject absent/dead,
   replaced or unverifiable launchers and unresolved profiles. This handshake
   and separate-admin UAC are native acceptance gates, not an implemented claim.
2. Stage immutable versioned payloads under a protected Program Files directory;
   keep private metadata and a durable transaction journal under ProgramData.
   Open the install source once without write/delete sharing, retain its handle
   and identity, copy from that handle, then hash and Authenticode-verify the
   protected destination against the pinned release manifest/trusted publisher
   before activation. Never reopen `os.Executable()` from a user-writable folder
   or trust an adjacent user-writable manifest. Fail closed on missing signatures
   for production; unsigned Preview acceptance needs a separately approved exact
   CI digest and must never weaken the production installer policy.
   **Release gate:** Windows signing is not implemented today. Do not enable or
   ship the production privileged-core feature until the certificate/trust policy,
   CI signing and destination verification are implemented and accepted. Resource
   metadata, a locally computed hash or HTTPS download alone cannot satisfy it.
   Check signatures/release provenance before activation. Version-resource or
   entry-point checks alone do not establish publisher trust. Pin and verify
   embedded Wintun DLLs and ship the applicable license notices: the upstream
   signed binary license differs from the source GPL license. Do not extract a
   DLL beside a user-writable app or load a user-provided DLL.
3. Hold an installation lock; persist old/new versions and transaction phase
   before mutating SCM configuration. Report START_PENDING/STOP_PENDING with
   bounded deadlines/checkpoints; accept cancellation during preparation. Verify
   protocol **and functional proxy health**, not just SCM RUNNING.
4. Commit only after health succeeds. On failure, restore the prior protected
   generation/configuration and verify health; keep a failed transaction and
   actionable error if rollback also fails. Reboot/interruption recovery must
   resume or roll back the recorded phase idempotently. Never discard the last
   known-good payload because cleanup failed.
5. Uninstall records any authorized ordinary-mode fallback intent, stops and
   waits for core/service exit, and restores only owned network changes. With
   the owner App connected, it can then start and verify the ordinary core.
   Delete the fixed service and protected payloads after recovery. If recovery
   fails, retain the recovery journal/tool and report incomplete uninstall. Do
   not remove the user's profile, foreign services or foreign driver packages.

Keep at least N-1 protocol compatibility **in both directions**, including App
downgrade; negotiate capabilities before mutation and reject incompatible peers
without stopping the active core. Test N/N-1 App/Helper combinations. Ship a
signed standalone elevated maintenance/uninstall entry point that works without
the App or owner login. If the owner account/home is deleted or inaccessible,
reject new config activation, recover only journal-owned networking and retain
admin status/uninstall access; never silently assign the service to another user.

### v1 upgrade contract

An **App-only update** must leave its compatible Helper/core running and let the
new App reconnect. Keeping both alive throughout replacement is a **hard release
requirement**, including the N-1 compatibility window above.
Helper/core replacement is a separate transaction; the App-only updater must
not silently replace or restart the Helper.

A **Helper or core update** uses **one UAC prompt and a bounded interruption**:

- Stage and verify the candidate and retain the last version/configuration that
  passed health checks before stopping the active core. Cancelling UAC leaves
  the running version untouched.
- Stop the old core, recover its owned network changes, replace the verified
  payload and automatically restore the authorized TUN configuration. Commit
  only after functional proxy, TUN and DNS health checks pass.
- If activation or health checks fail, automatically roll back to the last
  healthy version/configuration and verify recovery. Set explicit stop, start,
  health-check and rollback deadlines; acceptance must measure the interruption
  and prove its bound before the feature is enabled. No indefinite restart loop.
- Leave no orphaned Linker-owned routes, WFP filters or DNS changes from the
  stopped generation. Preserve foreign changes. A retained recovery journal or
  incomplete cleanup is a reported recovery failure, not a successful upgrade.

Existing TCP/UDP sessions may reconnect during this interruption. V1 has no
relay, prewarmed dual-core hand-off or continuous-new-request guarantee during
Helper/core replacement. A relay and the lossless-TUN prototype are later work;
neither is a prerequisite for this v1 contract. Windows core activation stays
disabled until the security, signing, recovery and upgrade acceptance gates pass.

## Failure recovery and DNS

On ordinary App quit/crash the healthy Helper core/TUN continues (macOS parity),
with a clear user-facing way to stop it; this is different from uninstall or an
explicit enhanced-mode stop. The service never starts a core at boot by itself:
recover stale owned state, then await an authenticated owner's activation.
Register SERVICE_CONTROL_SESSIONCHANGE. Owner logoff or another user's logged-on
interactive session stops enhanced capture and recovers owned state; fast user
switch does not authorize the new user. Resume requires the owner's new request.
Count disconnected/locked sessions too; checking only the active console is
insufficient. The first release supports one logged-on owner session, not
concurrent multiuser TUN. This matters because auto_route captures machine traffic, not just the
App's Windows session. Explain that scope before UAC consent. Restrict connection
details to verified owner processes; omit foreign/unknown process destinations
and redact aggregate data that would reveal other users' traffic.

Require a random controller secret on every generation, kept only in protected
state and authenticated owner IPC, never logs/URLs. Loopback is not a Windows
user boundary. The v1 mixed proxy may remain unauthenticated, as in ordinary
mode: other local processes can use its network egress. This is an explicitly
accepted local-use risk, not owner isolation; it does not grant configuration,
filesystem or service control. Bind only to loopback, keep the controller secret
mandatory, and never expose privileged RPC on either TCP listener. Owner-exclusive
proxy authentication is later work, not a claim made by the SID-checked pipe.

Use bounded SCM service recovery and an App health watchdog for core/service
failure or protocol hangs, sharing a serialized recovery state machine.
On failure: freeze new enhanced-mode activation, remove the failed worker's
owned TUN/routes/WFP rules, verify DNS reachability, then start and probe the
ordinary App core before activating system-proxy mode **only when previously
authorized**. This recovery is sequential, with no prewarmed dual-core hand-off.
Report the cause and resulting mode; use bounded restart/backoff rather than
an offline restart loop.
Persist recovery ownership so service restart/reboot can finish interrupted
cleanup even when the App is gone. If no healthy fallback or safe cleanup is
available, report degraded/recovery-required; never claim recovery succeeded.
If the worker fails while the App is absent, no authorized owner-side HKCU proxy
transition is available: the service recovers owned TUN state and **fails open
to direct**. It must not
change SYSTEM's HKCU or impersonate a user to edit their proxy settings. App-side
fallback is available only with a connected owner agent and stored authorization.
There is no kill switch in this design; say so in setup and recovery UI. Align
SCM restart limits with worker backoff, and keep service logs/crash reporting
redacted (no raw config, keys or node credentials; no unprotected WER dumps).

**Dead-proxy limit:** removing TUN does not repair HKCU when the absent owner's
system proxy still points at a dead Helper listener. Browsers may remain offline
even though direct traffic is restored. V1 documents this limit rather than
adding a service-side pass-through relay. On the next App start, before resuming
any core, compare HKCU with this installation's saved proxy ownership record;
restore the prior value only if it still matches Linker's dead endpoint, then
start/verify ordinary mode. Preserve external changes and report unresolved
recovery. Recovery UI must distinguish TUN/direct recovery from proxy recovery;
never say the whole machine is online after verifying only TUN removal. Test this
case explicitly with the App gone and with an intervening external proxy change.

Initially prefer DNS on the TUN interface plus core DNS hijacking. Validate
Windows resolver behavior with strict routing and WFP; do not assume a vanished
adapter removes every filter. Avoid changing physical-adapter DNS. If native
testing proves it necessary, separately review per-interface durable backup and
compare-and-restore before implementing it. Track adapters by GUID/LUID, not a
friendly name or reusable interface index. Restore only values/rules still
matching this installation's recorded changes; preserve external changes and
retain failed recovery records. Never globally reset networking, flush foreign
routes/WFP filters, or disable another proxy/VPN to recover Linker.

## Tailscale and other VPNs

Preflight current adapters, routes, DNS ownership and default-route conflicts.
Preserve tailnet/advertised subnet routes and split DNS, including IPv6. Derive
VPN endpoint exclusions from the active configuration and verified underlay
route; do not assume one fixed CGNAT range covers every VPN. Make Tailscale bypass
explicit, consistent with [network audit](network-audit.md). Exit-node/full-tunnel
and corporate kill-switch conflicts need separate acceptance; when safe ownership
or routing cannot be established, leave enhanced mode off with a specific reason.
Do not lower a foreign interface's metric, stop its service or remove its filters.
Detect another strict-route TUN/filter owner and refuse conflicting activation
with a specific reason rather than attempting to win a metric/filter race.
Revalidate after VPN reconnect, network changes, sleep/resume and worker upgrade.

## Implementation and acceptance sequence

### M2a wiring constraints (design only)

The native identity/transport boundaries below still need a coordinated change.
Request-context plumbing now exists: the remote handler uses optional
`CheckContext`/`StartContext` methods without changing `core.Core` or wire JSON;
Helper `ConnContext` binds a trusted accepted-connection carrier's state. Each
operation borrows a lease until policy, preparation and the core call return.
Pending, failed, closed, missing and canceled identities fail before preparation
when authentication is required. Unix keeps its existing kernel-UID boundary.

Windows production requires connection authentication but the current default
pipe does not produce this state. Its total `windowsConfigPolicy` gate remains
closed too. This scaffolding does not capture or verify a Windows token, change
the pipe namespace/SQOS, or authorize any file input. A trusted future transport
must authenticate before returning any bytes to HTTP; merely wrapping a
connection is not authentication.

The connection owns one resource reference. Each in-flight operation owns a
lease; closing/canceling a request or connection must not close a resource still
borrowed by preparation/core work. New leases are forbidden after connection
close. Success/failure publication is final, and rejected late resource delivery
is disposed. No resource is put in shared Helper options or serialized JSON.
Borrowed identity access is synchronous; retaining it beyond the operation is
unsupported. Context cancellation does not interrupt the ordinary Core's
non-contextual methods: the lease stays held until those calls return.

The remaining boundaries are:

| Location | Required design change |
|---|---|
| `internal/localpipe/pipe_windows.go`, `service_windows.go` | Accept only the fixed protected service names; use a client CreateFile path with explicit identification SQOS and reduced access rights. Keep SCM/server-process verification before sending private configuration. The current go-winio dial helper uses anonymous SQOS. |
| Windows accepted-connection wrapper and Helper HTTP setup | Read a bounded prefix under an authentication deadline, obtain/validate the effective identification token on a locked thread, revert, then expose the preserved bytes to the HTTP parser. The wrapper must authenticate before any request reaches dispatch. |
| `internal/core/remote` and Helper config preparation | Carry a connection-owned authentication state through `http.Server.ConnContext` and request context to helper-only Check/Start policy hooks. The staged `beforeConfig([]byte)` remains the total platform gate; the request-aware policy/preparation seam must consume the verified per-operation lease. Keep the ordinary Core interface independent of Windows tokens. |
| New `internal/helper/inputs_windows.go` | Perform lexical rejection, token AccessCheck and handle-based copying. Exclude Windows from the existing `inputs_other.go` fallback; do not reach its EvalSymlinks path while authorizing a privileged input. |

ConnContext is created before the first read, so it may initially reference a
pending authentication state. A handler must require that state's successful,
immutable result; no default owner or SYSTEM token is permitted. Do not put a
"current caller" token in shared Helper options or the filtered core: concurrent
connections could authorize one client's files with another client's token.
Connection cancellation/Close must not invalidate a token still used by an
in-flight bounded preparation. Define handle ownership and release on success,
rejection, cancellation and shutdown; a running core needs its private input
copies, not an indefinitely retained caller token. Installer/SYSTEM health access
must have an explicit read-only role, never owner config privileges by default.

At the HTTP boundary, reject unknown envelope fields, trailing JSON values and
oversized bodies as well as unknown nested config fields. Check and Start each
prepare their own authorized generation; a successful earlier Check is not a
capability to reopen the original path during Start. Tests must cover concurrent
callers, disconnect during copying, token cleanup and rejection before source I/O.

The existing M1 clients use flat pipe names and anonymous SQOS. Changing both is
a transport migration, even if the JSON schema stays identical. Demonstrate the
N-1 contract above before changing the default endpoint; document unsupported
capabilities explicitly. Do not satisfy compatibility by silently retrying an
unprotected pipe or anonymous privileged Check/Start. This migration check and
the request-context wiring are prerequisites to removing `windowsConfigPolicy`.

### Delivery gates

1. **M2a, gate closed:** complete capability audit and Windows handle/token input
   authorization (`inputs_windows.go` and focused tests; shared policy and remote
   dispatch whitelist). Verify ordinary-owner TOKEN_DUPLICATE and PROCESS_VM_READ
   denials against the real SYSTEM service, plus spoofed server/client tests.
2. **M2b, gate closed:** bounded service/core upgrade and rollback, Windows
   `dns_windows.go`/network ownership recovery, `core/dual` fallback and App setup
   flow. Verify the selected v1 upgrade contract above before enabling the feature.
3. **Preview acceptance:** approve a dedicated machine window and each required
   UAC action. Use only Linker Preview, a fresh LINKER_HOME, test API/proxy ports
   and its separate AppUserModelID. Snapshot/hash proxy/DNS/routes privately;
   never print credentials. No official Linker or port 10808 changes.

Acceptance covers fresh install, denied UAC, same-version reinstall, upgrade and
rollback failures, reboot between transaction phases, uninstall, slow preparation,
stop during start, token/ACL/path races, worker kill/hang and App-only update.
Include alternate-admin UAC, malicious source replacement, signature failure,
pipe squatting/rights, low-integrity/restricted/AppContainer clients, N-1 skew,
App quit/crash, owner logoff, fast user switch, deleted owner/home and standalone
uninstall without the App. Identity or recovery failure always keeps the gate off.
Measure new-request failures and existing TCP/UDP loss separately, including
fake-IP cache continuity. Test ordinary Tailscale, subnet routes, exit node and
a second VPN, with reconnect/sleep/reboot; verify only Preview-owned state changes
and recovery is repeatable. Run tagged `make vet`/`make test` on all platforms;
GUI/SCM/native-network results remain separate from CI unit results. Keep the
feature unavailable until security, recovery and selected upgrade gates pass.

## Reference contracts

- [Microsoft: named pipe access rights](https://learn.microsoft.com/en-us/windows/win32/ipc/named-pipe-security-and-access-rights)
  and [client impersonation](https://learn.microsoft.com/en-us/windows/win32/ipc/impersonating-a-named-pipe-client)
  explain why an explicit DACL and effective peer identity are separate concerns.
- [Wintun distribution](https://www.wintun.net/) distinguishes the signed DLL
  distribution and its binary license from the source license.
- [Tailscale VPN coexistence](https://tailscale.com/docs/reference/faq/other-vpns)
  describes routing/DNS conflicts and why coexistence must be tested per topology.


### Windows no-follow input walk

The metadata walk deliberately has no `EvalSymlinks`, `GetLongPathName`, path
expansion or full-path child opens. `QueryDosDevice` is used only to obtain the
current drive mapping; only an exact native `\Device\HarddiskVolumeN` root is
opened. Every later name is a single component relative to its held parent.
The native `FILE_OPEN_REPARSE_POINT` flag is the `NtCreateFile` equivalent of
Win32 `FILE_FLAG_OPEN_REPARSE_POINT`. There is no permissive fallback if native
no-follow flags, file identity or sharing constraints are unsupported. Input
files must exist and must not be hard-linked. Traversal is limited to 128
components per spelling, and all acquired handles close on every failure.

These are metadata pins, not a completed file-use authorization boundary. A
public validation result must never authorize reopening the source as SYSTEM;
production Windows preparation refuses file-bearing configs until the verified
client-token AccessCheck and private-generation copy use the same held object.
Holding a healthy file during future use requires a separate lifetime contract.
Generated private-copy names must not preserve core/environment expansion syntax;
accepting a literal source filename does not authorize handing its name to the core.

Tests model an untrusted UNC reparse target without opening a network path,
reject redirected drives before any object open, exercise home/source/leaf
reparse rejection and partial cleanup, and compare case/8.3 object identities.
Native Windows tests use only local temp files and local symbolic links, verify
ancestor rename denial, and reuse the startup home's junction rejection test.
The real service/TUN acceptance window remains separate and unperformed.

API contracts: [NtCreateFile](https://learn.microsoft.com/en-us/windows/win32/api/winternl/nf-winternl-ntcreatefile),
[QueryDosDevice](https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-querydosdevicew),
and [CreateFile sharing and reparse flags](https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-createfilew).
