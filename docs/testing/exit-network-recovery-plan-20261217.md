# Exit network recovery

Scope: keep sing-box DNS and the existing Helper architecture. Fix the
macOS platform takeover lifecycle without adding a normal-use setup step.

1. Reuse the DNS journal. When an owned restore target contains the Helper's
   own loopback resolver, preserve it only when another UDP DNS listener
   supplies that address. Remove a proven orphaned self-reference and restore
   automatic DNS if no other original servers remain. Unknown listener
   evidence is an error, never permission to overwrite another provider.
2. Restore DNS before stopping the Helper core. Failure keeps the current
   core serving traffic and leaves the recovery journal for retry. Report
   system-proxy restoration failures without stopping its provider.
3. Prepare normal quits through Wails ShouldQuit. Run cleanup off the UI
   thread, stop actual termination on failure and preserve next-launch intent.
   Let update/restart handoff continue through its existing separate path.
   Propagate shutdown errors and remove the app's premature eight-second wait.
   Serialize restart preparation/cancellation with normal quit, rejecting
   retries until late cancellation finishes. Keep the retained app open
   when preparation times out and report proxy recovery errors.
4. Keep core compatibility independent of app release numbers. Increment the
   Helper contract because the new Stop guarantee is a real behavior change.
5. Run unit/race/platform checks. Then ask a separate sub-agent to review the
   completed change. Resolve review findings before isolated Preview acceptance.
6. Keep production rollout separate from isolated acceptance. The upgraded
   Helper corrects a proven orphaned loopback baseline during owned recovery.
   Do not manually clear the DNS settings while the production core is serving
   traffic, or replace/quit the official app for acceptance.

Acceptance must cover normal Quit, Cmd+Q, retry after restoration failure,
window close preserving the core, existing update handoff, repeat cycles,
and preservation of independent DNS and externally changed settings.
Never run acceptance against the production profile or protected backends.

## Completed implementation and review

The recovery journal now records the actual restore target, including an
explicit empty list for automatic DNS. Partial recovery can retry without
mistaking its earlier writes for an external change. Listener checks are
bounded and preserve independent DNS providers; incomplete evidence fails
without changing the setting.

Proxy cleanup checks the installed endpoint per service and protocol. An
endpoint edit first clears the old ownership, and the new ownership must be
saved atomically before an OS write. All state saves use the existing atomic
writer so a later save cannot truncate the recovery record.

Normal quit waits for recovery before termination. DNS or proxy recovery
failure retains the provider and the app for retry. Restart preparation and
late cancellation are serialized; a timeout does not launch another app, and
the cancellation marker remains held until restoration finishes.

Two independent agents reviewed the completed DNS/proxy and native quit
changes. Findings were fixed and re-reviewed before acceptance. Both final
reviews reported no remaining blocking findings. This was source review,
not a production network acceptance run.

## Acceptance results, 2026-12-17

Candidate: `v0.3.16-local.20261217.10`, macOS arm64, embedded sing-box
`v1.14.6`, Helper protocol generation 2. The protocol change represents the
new restore-before-stop guarantee; app build numbers alone do not require a
Helper upgrade.

- `make vet`: passed.
- `make test PKGS='./internal/... ./cmd/linker ./mobile/...'`: passed with
  the repository's sing-box tags and race detection. Desktop tests were run
  separately with the required tags and race detection.
- Relevant Helper, DNS ownership, proxy ownership, daemon quit/restart and
  native quit-controller tests: passed. They cover recovery failures, retry,
  partial recovery, independent providers, external changes, atomic save
  failures, queued lifecycle operations and restart cancellation deadlines.
- `make ui-smoke`: passed, 159 general checks and 28 Tailscale checks,
  zero failures. The latter include actual wheel scrolling of long rule
  lists in both window sizes.
- Native Preview: three launch/quit cycles passed. Closing the window kept
  the process and local core running. Native application-menu Quit and Cmd+Q
  terminated the process and closed ports 9098 and 56128. Relaunch restored
  the saved running intent and resumed the local core.
- Preview used a build-bound temporary home, no TUN and no system-proxy
  ownership. Status reports the globally active production proxy; that
  observation does not grant the Preview ownership of it.
- Production DNS and proxy snapshots were byte-for-byte unchanged. The
  protected production daemon, app and Helper retained the same PIDs and
  start times. Preview processes exited, the previous `linker-preview`
  symlink was restored and the Cua session ended.
- The candidate DMG passed `hdiutil verify`. The app mounted from it passed
  strict/deep code-signature verification; both mounted executables matched
  the candidate byte-for-byte and the desktop executable was arm64.

Production TUN/DNS takeover was not stopped for acceptance. DNS/proxy
failure paths and update/restart handoff were verified with isolated tests;
the desktop-only app restart route is not exposed by the daemon API or the
single-instance IPC listener, so no native restart handoff was claimed.
The candidate is ad-hoc signed and has not been installed over the running
official app or notarized.

Artifacts are under `dist/exit-network-recovery-20261217/`: the arm64 DMG,
`SHA256SUMS`, and the machine-readable `acceptance.json`.
