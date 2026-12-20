# Tailscale login opening and one-action controls

Date: 2026-12-17. Candidate: `v0.3.16-local.20261217.7`.

## Fixed behaviour

Desktop login now calls an explicit app route backed by Wails's system
browser manager. The old target-blank webview link could fail to create an
external browser window. When an authentication URL is already available,
one click opens it without requesting another login URL. Missing URLs are
obtained before opening. Progress, opening success and errors remain in
the panel. QR login uses the same URL and the same native opening action.
A compatible live URL remains usable even when the Helper reports an older
app version; changing or starting the core still respects Helper checks.

Enable and log in performs one confirmed profile transaction, then opens
the login flow. There is no interactive dry-run or ambiguous Review changes
step. Tailnet settings uses Save tailnet settings. Validation and profile
revision checks still happen in the backend. Compiler notes are removed
from the confirmation; relevant DNS/routing notes are localized connection
notes, with remaining diagnostics accessible separately. An already signed-in
node connects without requesting another browser authorization.

The additive desktop contract is POST /v1/app/open-url with URL and result
opened. GET /v1/app advertises open_url. Only HTTP/HTTPS without userinfo is
accepted. URLs are not logged or echoed; opening failures carry the localized
app.open_url_failed code. Browser clients retain normal direct links.

## Verification

- make web, make vet, complete tagged make test: PASS.
- make ui-smoke: **159 PASS, 0 FAIL** in the full real-daemon suite
  (290.7 s), followed by **22 PASS, 0 FAIL** in focused Chromium checks.
  Evidence: /var/folders/h1/c_11jnyn5r399ltn5s9hxvhw0000gn/T/linker-ui-smoke-SLW8qH/log.json.
- Final focused Chromium/WebKit: **44 PASS, 0 FAIL**. Includes one-action
  enable/save, actual desktop opening dispatch, no repeated authentication
  request for an existing URL, inline opening failure, QR, ordinary web
  links, configuration conflicts, hidden-field preservation, Helper
  authorization, device details, wheel input and all three languages/themes.
  Screenshots: /tmp/linker-tailscale-login-fix-20261217.H3ZOZ9/focused-final/tailnet.
- Additional cmd/linker-app unit tests: PASS for URL dispatch, failure
  reporting and invalid URL rejection. They never echo the authentication URL.
- Opt-in native test with LINKER_BROWSER_E2E=1: PASS. The actual OS browser
  loaded a complete local acceptance page through the native opener (0.21 s
  in the final verbose run). No real Tailscale login URL was used. The
  acceptance window was no longer listed at cleanup; the Cua session ended.
- Shared phone strings and patch whitespace checks: PASS.
- Isolated Preview and release bundles: PASS; strict signature checks,
  candidate version checks and full embedded JS/CSS comparison: PASS.

## Manual delivery

DMG: /Users/lionoggo/Downloads/Linker_0.3.16-local.20261217.7_macos_arm64.dmg
Size: 49,139,350 bytes.
SHA256: 0465d18ac97e5e840346c995f14705ddd82e8cc3e404aad4361c967ead7b81a3.

The DMG passes checksum verification and read-only mounting. Its bundle
passes strict signature checks and both executable hashes match the
candidate. It contains only the app and an Applications shortcut, without
personal data or test environment overrides. It is locally signed and not
Apple-notarized.

The installed app was not replaced. Final read-only status is
v0.3.16-local.20261217.6, running in Rule/enhanced mode, Helper ready, built-in
configured True, state NeedsLogin, joined False.
The browser authentication address is present; it was not printed or used
by the agent. No production profile or service was changed by this work.
Real account authorization and tailnet traffic remain for the user to verify.
