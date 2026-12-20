# Tailscale login-first implementation

Approved design: [login-first review](../design/tailscale-login-first/README.md).
Implementation completed in the workspace; verification and candidate
delivery are recorded in [the acceptance report](tailscale-login-first-20261217.md).
Scope: repository changes and isolated verification. Do not replace the
installed application or operate its real profile or network services.

## Implementation

1. Compile the local endpoint route with Linker's reserved-port rejection
   first. An empty local-port list uses ordinary bidirectional endpoint
   behavior. A nonempty legacy list retains its explicit restriction.
   Keep advertised-subnet and exit-forwarding limits and tailnet automatic
   routing. Verify IPv4, IPv6, TCP/UDP, reserved ports, legacy restrictions
   and forwarding boundaries with offline route cases.
2. Short-circuit unchanged profile applications after validation, preserving
   the current overlay and revision without saving or reloading. Preserve
   explicit restore behavior. Verify file bytes, revision and core starts.
3. Replace the Settings mode selector with a compact state card and one
   primary action. Put disabling and external-client switching in More.
   Keep one revision-checked mode transaction, confirmation only for actual
   mode changes, explicit Helper actions and login continuation.
4. Replace the ordinary panel with login, connected state, this device and
   other devices. Keep details and QR in the same panel. Retain native
   browser opening, an active authentication URL, retry and copy alternatives,
   approval-pending feedback, accurate disconnected states and list scroll
   restoration. Only this device has network options and logout in More.
5. Replace Connection/Outbound/Inbound tabs with optional network actions:
   one immediately applied exit selector, accepting shared subnets and a
   separate sharing form. Preserve unexposed profile fields and revision
   guards. Do not submit unchanged drafts. Explain actual profile reloads;
   show administrator approval as a requirement, never as locally granted.
   Allow an existing explicit local restriction to be cleared only through
   a focused optional confirmation.
6. Update three-language texts and user-facing documentation. Keep existing
   API/CLI compatibility and clarify empty versus nonempty local-port lists.
   Build the embedded UI and run make vet, make test and local browser suites.
   Use the isolated Preview bundle for desktop build verification. Package
   a separate candidate for manual installation; leave production running.

## Acceptance

- Login and approval transition directly to devices. No inbound/outbound
  setup or local-port input is required.
- Opening, copying, polling and returning from details issue no settings or
  core-start requests. Unchanged settings issue no mutation and no reload.
- Browser success is shown only after native opening succeeds; failures
  have retry, QR and copy alternatives. Pending machine approval never
  requests another login.
- One effective exit selector updates only through the live API; failures
  retain the previous choice and network-policy source remains visible.
- Profile edits keep hidden fields, preserve explicit restrictions and
  reject stale revisions. Sharing and using an exit remain exclusive.
- The fixed header and scrollable body fit both desktop test widths, short
  windows, both themes and all three supported languages.
- Offline compile cases protect Linker's listeners before local routing,
  while ordinary local services work without an allowlist. No unauthorized
  subnet or public forwarding is enabled by basic login.

Real account authentication and traffic between actual tailnet devices are
manual acceptance steps. Mock browser fixtures are not proof of those.
