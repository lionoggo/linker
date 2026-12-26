# Linker for Android

The Android app: Kotlin and Jetpack Compose, with the Go side
(`mobile/linkerkit`, shared with iOS) built into `app/libs/linkerkit.aar`.
Design and roadmap: [docs/android-plan.md](../docs/android-plan.md).

## Build

Needs JDK 17, Go (the version in `go.mod`), and the Android SDK with
platform 35 and NDK r27:

```bash
export ANDROID_HOME=~/Android/Sdk
sdkmanager "platforms;android-35" "build-tools;35.0.1" "ndk;27.3.13750724"

make android-aar                    # from the repository root: app/libs/linkerkit.aar
cd android && ./gradlew assembleDebug   # app/build/outputs/apk/debug/app-debug.apk
```

`make android-aar` builds arm64 (phones) and x86_64 (emulators). Set
`ANDROID_TARGETS=android/arm64` to build only for phones, which is faster.

Builds declare `QUERY_ALL_PACKAGES`, so the per-app picker's "Show system
apps" lists every installed app. Google Play restricts that permission: a
Play build adds `-PlinkerPlay` (`./gradlew assembleRelease -PlinkerPlay`),
which removes it (`app/src/play/AndroidManifest.xml`); its picker then lists
only the apps with a launcher entry. The GitHub release APKs are built
without it.

Words shared with the desktop app come from `web/src/i18n.tsx` (`{name}` placeholders become `%1$s`; ICU plurals listed in the script become `<plurals>`). After
changing them there, or adding a key to `scripts/strings-from-i18n.mjs`, run
`node android/scripts/strings-from-i18n.mjs`; CI checks the generated files
are current. Android-only texts are in `res/values*/strings.xml`.

## Layout

| File | What it does |
|---|---|
| `LinkerApplication.kt` | The app process: creates the daemon (`Linkerkit.newManager`) on first use |
| `LinkerApi.kt` | Calls the daemon's HTTP API in process (`Manager.call`), see `docs/api.md` |
| `LinkerHost.kt` | What the daemon asks of the app: start and stop the VPN service |
| `LinkerVpnService.kt` | The VPN, in its own `:vpn` process: runs the core (`Linkerkit.startTunnel`) from `tunnel.json` and implements `Platform` (tun, `protect`, connection owner, network monitor) |
| `MainActivity.kt` | The app shell: bottom bar (Home, Lines, Apps, Requests, Settings), the theme from Linker's accent, VPN consent, notification permission |
| `AppState.kt` | What the screens show, polled from the daemon while visible; runs changes |
| `Model.kt` | The API's status, traffic and latency, parsed; the line in use (as `web/src/simple.ts`) |
| `NetworkInfo.kt` | The physical network for the daemon, and a callback when it changes |
| `ui/Theme.kt` | The desktop's look as a Material 3 theme: its colour tokens (`web/src/index.css`) light and dark, the five accent colours following Linker's `accent` (GET /v1/status, as the desktop app and the web UI), the type scale and corners; `ThemeTest` checks the colours against `index.css` |
| `ui/Components.kt` | The desktop's building blocks (`web/src/index.css` components, `components/ui.tsx`, `filters.tsx`): card, card rows in lists, page header, primary and ghost buttons, segmented control, filter chips, tags, status dot, latency bars, empty state, switch rows, dialogs, text fields |
| `ui/QrScanner.kt` | Scan QR code: CameraX shows the camera, ZXing's core decodes on the phone (no Google Play services); the camera permission is asked for when used |
| `Scan.kt` | What a scanned code holds: a subscription address (also Clash's install links), share links or a config as lines, or something else |
| `ui/HomeScreen.kt` | Home: Connect, mode, the line and its latency, speed (`web/src/pages/Home.tsx`) |
| `ui/OnboardingScreen.kt` | The first-run guide on Home: add lines, pick a line and turn on, done (`web/src/components/Onboarding.tsx`); Settings opens it again |
| `ui/AddLines.kt` | Adding lines from Settings and the guide: subscription, pasted links or config, a scanned QR code, what was copied |
| `Onboarding.kt` | Whether the guide shows, and its step |
| `ui/RulesScreen.kt` | Settings → Rules and Modules, read only: rules in match order with source tags and search; each module's counts, address, rules, rules not used now and skipped parts (`web/src/pages/Rules.tsx`, `web/src/components/Modules.tsx`) |
| `Rules.kt` | The rules and modules API, parsed, and the rule row and search rules |
| `Overrides.kt` | Subscription overrides, read only: `GET /v1/overrides` parsed, per-scope counts, subscriptions that are gone, the status line, and the rules overrides add or take out placed among the rules |
| `ui/OverridesScreen.kt` | The overrides rows under Settings → Subscriptions and one scope's overrides, read only (`web/src/components/Overrides.tsx`) |
| `ui/Toolbar.kt` | The one-row toolbar pieces (desktop LNK-65): a search icon that opens a focused field, and a Filters menu for sorting and less used filters |
| `ui/PolicyScreen.kt` | Policy groups under the lines, and a group's page: kind, member in use, why a fallback is on its backup, a smart group's scores and last switch, test and pick (`web/src/pages/Policies.tsx`) |
| `Policy.kt` | The policy group rules apart from the words (current member, down reasons, score state, search and sort) |
| `ui/LinesScreen.kt` | Lines, as the desktop's v0.3.9 page (`web/src/pages/Locations.tsx`): one row of region chips, search, a Filters menu (source, grouping, sort, list or cards, remembered), the line in use marked and located, test the lines shown, pick a line |
| `Lines.kt` | How the Lines page filters, groups and sorts lines, and which region chips it shows |
| `ui/AppsScreen.kt` | Apps: each app's route as the desktop's Apps page (`web/src/pages/Apps.tsx`): the Home choice, Fastest, a country, a line or Direct; launcher apps and apps seen online; the route menu |
| `Apps.kt` | The Apps page apart from the screen: `GET /v1/apps` parsed (apps by package), which apps it lists and in what order, search, how a route choice reads |
| `ui/RequestsScreen.kt` | Requests: open and recent connections, app, rule, line, traffic, why one failed; close (`web/src/pages/Requests.tsx`) |
| `ui/SettingsScreen.kt` | Settings: subscriptions (add, update, remove), add lines from links or a QR code, appearance (light, dark or the system's; the accent colour Linker keeps), about (`web/src/pages/Subscriptions.tsx`, `Settings.tsx`, the import dialog) |
| `ui/PerAppSection.kt` | Per-app VPN in Settings: all apps, only the chosen ones or all except them, and the app picker (launchable apps; "Show system apps" adds the rest) |
| `ui/AutoConnectSection.kt` | Connect automatically in Settings: connect at startup, Always-on VPN and lockdown state, the system's VPN settings |
| `QuickActions.kt` | Connect, disconnect and switch the mode without the app's screen (shortcuts, widget); what the widget shows (`widget.json`) |
| `ShortcutActivity.kt` | The launcher's shortcuts: Connect/Disconnect (labelled by the VPN's state) and the three modes |
| `widget/LinkerWidget.kt` | The home screen widget (Glance): on or off, the line, a switch |
| `LinkerTileService.kt` | The Quick Settings tile: connect and disconnect, with the line in use |
| `BootReceiver.kt` | Connect at startup: after a restart or an update, connect again if Linker was connected |
| `VpnState.kt` | What the VPN process tells the app: whether the person wants the VPN on, Always-on and lockdown |
| `AppLabels.kt` | Names and icons of the apps behind connections |
| `Region.kt` | Where a node is: its measured exit, else a guess from its name (a port of `web/src/region.ts`) |

## Look

The app is the desktop app's design on a phone, in Material 3: black,
white and neutral grey with one accent colour (docs/appearance.md), cards
with a hairline ring, the desktop's Lucide icons (`res/drawable/lc_*.xml`,
ISC licence) and the Linker mark as the launcher icon. Screens use the
pieces in `ui/Components.kt` and the tokens in `ui/Theme.kt`
(`linkerColors`) rather than Material's defaults; the accent is the one
Linker keeps, chosen in Settings → Appearance here or on the desktop.

## Release signing

Release APKs are signed only in CI, from repository secrets the owner sets
(`docs/android-plan.md` §6). Never commit a keystore or put its password in
a file in this repository.

A release (`release.yml`) builds `Linker_<version>_android_arm64-v8a.apk`,
`..._x86_64.apk` and `..._universal.apk`, checks their signatures with
`apksigner` and publishes them with the desktop builds. The version name is
the tag without its `v`; the version code is `major*1000000 + minor*1000 +
patch`, so every release can update the one before. Until the four
`ANDROID_*` secrets are set, releases go out without APKs and the run shows a
warning. CI builds the same release APKs unsigned on every push.
