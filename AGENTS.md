# AGENTS.md

Guidance for coding agents working in this repository.

## What this is

Linker is an agent-friendly proxy client (Surge-like) for macOS and Windows. One Go module ships one binary, `linker`, which is both the CLI and the daemon (`linker daemon run`, called linkerd in docs). The daemon embeds sing-box as its proxy core. The desktop app (Wails v3, React) arrives in M1. Design and roadmap: [docs/research-architecture.md](docs/research-architecture.md).

## Layout

```
cmd/linker              entry point; wires the sing-box core into the CLI
internal/node           protocol-neutral Node model; share-link, base64 and Clash proxy codecs
internal/profile        user profile (YAML): proxies, subscriptions, groups, rules; Clash config import
internal/compile        profile -> sing-box JSON (pure, no core dependency)
internal/core           Core interface; core/singbox embeds sing-box
internal/route          offline "which rule / node would this request use" explainer
internal/unlock         service checks (Netflix, ChatGPT, ...): target list, strict loader, paced engine, cache
internal/sysproxy       OS proxy settings (_darwin.go, _windows.go, _other.go)
internal/secretstore    small secrets kept for later (macOS keychain, Windows DPAPI, else an encrypted file)
internal/daemon         Service (all operations) and the HTTP API server
internal/api            JSON contract shared by daemon and clients
internal/client         Go client for the daemon API
internal/cli            command table, output, exit codes
internal/integration    daemon + HTTP + client + CLI + real core in one process
internal/appshell       the desktop app's logic that needs no Wails: window state, UI-thread watchdog (tested)
```

Dependencies point inward: `node` and `profile` know nothing about sing-box; only `core/singbox` and `cmd/linker` import it.

## Commands

```bash
make build    # bin/linker
make vet      # gofmt check + go vet
make test     # go test -race with sing-box build tags
make check    # vet + test (what CI runs on Linux, macOS and Windows)
make cross    # release binaries for darwin/windows/linux
make tun-e2e  # Linux, root or sudo: enhanced mode end to end in a private netns (scripts/tun-e2e)
make bench    # Linux, root or sudo, iperf3: the core against mihomo, Concord and sing-box, about 6 h (QUICK=1: 1.5 h; docs/benchmark.md); not part of check
make server-e2e # Linux with systemd, root, throwaway machine: `linker server install` for real (scripts/server-e2e)
make ui-smoke # every page of the built UI against a real daemon in Chromium (scripts/ui-smoke; needs Playwright)
make ios-archive TEAM=<id> # Mac: signed iOS Release archive, no upload (ios/scripts/testflight.sh uploads)
```

Always build and test through `make` (or pass `-tags "$(TAGS)"`): without the tags, QUIC, uTLS/REALITY and TUN support are compiled out and configs using them fail.

Before you finish a change, run `make vet` and `make test`.

Test desktop-app changes on a Mac with `make preview-app` ("Linker Preview": separate data, port 9098, CLI `linker-preview`), not by replacing or quitting the user's official Linker.app. Never touch the user's real profile (`~/Library/Application Support/linker`) in tests; use `LINKER_HOME` and test ports.

## Rules

- **Format.** `gofmt` all Go files; CI fails otherwise.
- **Platforms.** CI runs on Linux, macOS and Windows. Keep OS-specific code in `_darwin.go`, `_windows.go`, `_other.go` files.
- **CLI design.** Commands are `noun verb` with long flags; JSON when stdout is not a terminal; structured errors with code, suggestion and retryable; distinct exit codes; `--dry-run` on state-changing commands. Commands are declared once in `internal/cli/commands.go`, which drives parsing, help and `linker schema`; keep it accurate.
- **API changes.** Update `internal/api`, `docs/api.md` and the CLI together. Keep old clients working.
- **Desktop app UI thread.** In `cmd/linker-app`, callbacks on the UI thread never block or wait, and no lock is held across a Wails call (`NewWithOptions`, `InvokeSync`, dialogs, menu updates): on Windows these run the message loop and can re-enter the same code (#212). New OS event handlers hand their work to a goroutine or `application.InvokeAsync`. The process ends only through `exitApp`. Logic that needs no Wails (window state, the UI-thread watchdog) lives in `internal/appshell` and `internal/traymenu`, where it is tested.
- **Memory.** The app runs for days, so anything repeated must not grow it.
  - Do not rebuild native UI (menus above all) on a timer or on a state change nobody is looking at: Wails v3.1.0 never frees the title of a menu item it creates. The macOS tray menu is rebuilt only as it is about to be shown (`watchMenu` in `cmd/linker-app`).
  - A hidden or closed page must not keep polling: Wails never answers a request from a window that is gone, and WebKit keeps it for good.
  - Rule lists are stored as binary `.srs`; a large sing-box JSON set costs hundreds of MB to load.
  - After merging upstream or upgrading Wails, check that these still hold and measure the app's memory before merging to `main` (`footprint` and `leaks` on the preview app, across many menu changes). A clean merge is not proof: `watchMenu` also turns itself off, silently, if Wails starts answering `menuNeedsUpdate:`.
- **Linker Helper upgrades (macOS).** Register the service again (`bootout`, then `bootstrap`) after replacing the Helper's binary; `launchctl kickstart -k` keeps the old code signature and launchd then refuses an ad hoc signed build (EX_CONFIG, the Helper never starts). A fresh install does not show this: before handing out a build that changes the Helper, install it over the previous one on a real Mac.
- **sing-box upgrades.** Only `internal/compile` and `internal/core/singbox` should need changes. Desktop device identity wraps the first rule returned by `Router.Rules()`; this relies on the pinned version returning its backing slice. Keep `TestPinnedRouterDeviceMatchReadsFreshIdentityAndFailsClosed` passing and recheck that lifecycle/actions and MAC metadata capture still work when upgrading. `TestCheckDefaultAndRichProfiles` runs every construct the compiler emits through the embedded sing-box; extend it when the compiler learns something new.
- **Tests.** Prefer unit tests next to the code; use `internal/integration` for flows across daemon, API and CLI. Tests must not depend on `LINKER_HOME` or the user's real config (pass `--home` / temp dirs) and must not need internet access.
- **Secrets.** Node passwords and UUIDs are secrets. Never log them; the API masks them unless asked (`?secrets=true`). Profile and cache files are written with mode 0600.
- **License.** GPL-3.0-or-later. Do not use the sing-box name for the product or imply endorsement (sing-box license, additional terms).
- **Docs.** User-facing behaviour changes go into `README.md` or `docs/`. Write docs, comments and commit messages in English.
- **Phone app words.** The phone apps copy desktop texts from `web/src/i18n.tsx`. iOS copies every key with a prefix in `PREFIXES` of `ios/scripts/strings-from-i18n.mjs`, plus its `KEYS`, into `ios/App/<lang>.lproj/Shared.strings`. Android copies the keys in `KEYS` of `android/scripts/strings-from-i18n.mjs` into `strings_shared.xml`. Those lists are the source of truth: check them rather than a copy here. After changing a copied key, run both scripts (`node ios/scripts/strings-from-i18n.mjs`, `node android/scripts/strings-from-i18n.mjs`); the `ios` and `android` CI jobs fail when the copies are stale (`--check`). Keep these entries on one line (`"key": "value",`), which is all the scripts read.
