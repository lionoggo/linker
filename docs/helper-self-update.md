# Updating the Linker Helper without a password (proposal)

Status: proposal, not implemented. Today an outdated Helper is updated by
`POST /v1/helper/install` (the app's Update button, the tray item, or
`linker helper update`), and macOS asks for the administrator password.

## Why it matters

In enhanced mode the Helper runs the core. An app update does not touch the
Helper, so the core keeps the old version's behaviour until the Helper is
updated. While it is outdated, Linker's own group types even compile to
url-test (`NoLinkerGroups`). `helper_stale` in `/v1/status` and the banner
on Home now say so. Updating without asking would close the gap entirely.

## What is not safe

The Helper runs as root and answers a local socket that the user's
processes can reach. A request like "replace your binary with this file"
from that socket would let any program running as the user get root: it
would hand the Helper its own binary. Checking the request's origin (the
app's process) does not help, because the same user's processes can
impersonate or inject into one another.

## A safe design (macOS)

1. The app asks the Helper to update itself and names the new binary's
   path inside the app bundle.
2. The Helper copies that file into a root-owned directory first
   (`/Library/PrivilegedHelperTools/<label>.new`). Every later check reads
   the copy, so the user cannot swap the file in between.
3. On the copy, the Helper checks the code signature with
   `SecStaticCodeCheckValidity` and a requirement pinned in the running
   Helper: `anchor apple generic and certificate leaf[subject.OU] =
   "<TEAMID>" and identifier "<helper id>"`. The check must reject ad-hoc
   and unsigned binaries.
4. The Helper reads the copy's version (embedded, signed) and refuses
   anything that is not newer than itself, so an old, vulnerable build
   cannot be put back.
5. It swaps the file in with an atomic rename and asks launchd to restart
   it. The daemon sees the new version (`helper` becomes `ready`) and
   reloads the core, as the install path already does.

`SMAppService` (macOS 13+) would let the system manage the Helper and
replace it from the app bundle on update, also without a password. That
needs a launchd plist in the bundle and Developer ID signing. It is a
larger move, which also changes how the Helper is installed and removed.

## Limits

- Preview builds and local builds are not Developer ID–signed. They keep
  the password prompt, and a signed Helper must refuse them.
- Linux (systemd) has no code-signing equivalent; the prompt stays.
- Windows does not run a Helper.

## Suggested order

1. Ship the prompt (done: banner, tray item, `helper_stale`, `linker helper update`).
2. Implement steps 1–5 behind the Developer ID signature, with tests that a
   tampered, unsigned, ad-hoc or older binary is refused.
3. Consider `SMAppService` when the minimum macOS version allows.
