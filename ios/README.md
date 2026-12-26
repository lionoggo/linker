# Linker for iOS

The SwiftUI app and its Packet Tunnel. The Go side (daemon, compiler,
sing-box) is `mobile/linkerkit`, bound with gomobile into
`Frameworks/Linkerkit.xcframework`. Design: [docs/ios-plan.md](../docs/ios-plan.md). Look and feel: [docs/ios-design.md](../docs/ios-design.md) (the desktop's colours, accent and components in SwiftUI).

Status: phase 1b skeleton. It builds for the simulator. The real tunnel has not run on a device yet.

## Layout

```
project.yml      XcodeGen spec (Linker.xcodeproj is generated, not committed)
App/             the app: SwiftUI screens, AppModel, LinkerClient (the API), VPNController (starts the tunnel)
App/Design/      design tokens and shared components (docs/ios-design.md)
Tunnel/          the Packet Tunnel: PacketTunnelProvider, TunnelPlatform (tunnel settings, utun fd, default network)
Widgets/         the home screen widget and Control Center control (WidgetKit)
Shared/          code the targets share (App Group paths, widget state)
scripts/         testflight.sh (archive and upload), strings-from-i18n.mjs
Frameworks/      Linkerkit.xcframework (built, not committed)
```

## Build (macOS with Xcode)

```bash
brew install xcodegen
make ios-framework   # mobile/linkerkit -> ios/Frameworks/Linkerkit.xcframework
make ios-build       # generate the project, build for the simulator, unsigned
open ios/Linker.xcodeproj
```

### Simulator

The iOS Simulator does not run Network Extensions. In the simulator the app runs the core in its own process (`LinkerkitNewInProcessManager`), with an HTTP and SOCKS proxy on `127.0.0.1:17890` where the VPN would be.

The screens work the same as on a device. To send traffic through Linker from the Mac, run:

```bash
curl -x http://127.0.0.1:17890 https://example.com
```

### Device

Running on a device needs an Apple Developer account with these capabilities on the bundle IDs (`dev.linker.ios`, `dev.linker.ios.tunnel`; the App Group also on `dev.linker.ios.widgets`):

- Network Extension: Packet Tunnel
- App Groups: `group.dev.linker.ios`

Set the team, either in Xcode or with `xcodebuild DEVELOPMENT_TEAM=...`, and build with automatic signing. The first Connect asks the person to allow the VPN configuration.

## Releasing to TestFlight

`ios/scripts/testflight.sh` archives a signed Release build (the app, `LinkerTunnel` and `LinkerWidgets`) and uploads it to App Store Connect. It runs on a Mac with Xcode, XcodeGen and Go:

```bash
TEAM=ABCDE12345 UPLOAD=0 ios/scripts/testflight.sh   # archive only: a check, also `make ios-archive TEAM=...`
TEAM=ABCDE12345 ios/scripts/testflight.sh            # archive and upload
```

- `TEAM` is the developer team ID (developer account > Membership details).
- `BUILD`, the build number, defaults to the UTC time (`YYYYMMDDHHMM`), so each upload is higher than the last. The version (`MARKETING_VERSION` in `project.yml`) is not changed.
- The app is iPhone only for now (`TARGETED_DEVICE_FAMILY` 1 in `project.yml`); iPad returns once its layouts are tested.
- Signing is automatic with `-allowProvisioningUpdates`. The script signs in with the Apple ID added in Xcode > Settings > Accounts, or with an App Store Connect API key when `ASC_KEY_ID`, `ASC_ISSUER_ID` and `ASC_KEY_PATH` (the `.p8` file) are set. The key needs the Admin role. Never commit the key.
- Before uploading, the script checks that the archive holds all three bundles, each with its privacy manifest and without an encryption key in its Info.plist (the answer is given in App Store Connect). CI has no signing certificate, so it never archives or uploads.

### One-time setup (account holder)

1. **Identifiers** (developer account > Certificates, Identifiers & Profiles):
   - Register the App Group `group.dev.linker.ios`.
   - Register three App IDs, explicit, with these capabilities:

   | Bundle ID | Capabilities |
   |---|---|
   | `dev.linker.ios` | App Groups (`group.dev.linker.ios`), Network Extensions |
   | `dev.linker.ios.tunnel` | App Groups (`group.dev.linker.ios`), Network Extensions |
   | `dev.linker.ios.widgets` | App Groups (`group.dev.linker.ios`) |

   Automatic signing can create these, but doing it once by hand avoids surprises with the Network Extensions capability.
2. **The app record** (App Store Connect > Apps > New App):
   - Platform iOS, bundle ID `dev.linker.ios`, SKU `linker-ios`, primary language English.
   - The name must be unique on the whole App Store, and "Linker" is very likely taken. Candidates: **Linker Proxy**, **Linker: Rule Routing**, **Linker Client**. The home screen name stays "Linker" (`CFBundleDisplayName`). Do not use the sing-box name.
3. **App Privacy:** Data Not Collected. Privacy policy URL: <https://github.com/chenhg5/linker/blob/main/docs/privacy.md>.
4. **Encryption:** answer as in [Export compliance](#export-compliance) below.

With an individual account the seller name on the App Store is the person's name. Moving to an organization account later keeps the app.

### Internal testers

Internal testers are App Store Connect users of the team, up to 100 people:

1. Add each person under Users and Access with any role (Developer or Marketing is enough). They accept the email invitation.
2. In the app, open TestFlight, create an internal group and add them.
3. Add a processed build to the group. Internal builds need no Beta App Review.
4. Testers install the TestFlight app on their iPhone and accept.

External testing (anyone with a link, up to 10,000) needs Beta App Review. That waits until the account is an organization, and the app then goes through review as a VPN app.

### Export compliance

**The answer:** yes, the app uses non-exempt encryption. It is given in App Store Connect for each build, not in the Info.plists: an `ITSAppUsesNonExemptEncryption` of `true` without an approved `ITSEncryptionExportComplianceCode` makes the upload fail ("Invalid Export Compliance Code"). After a build is processed, TestFlight shows it as *Missing Compliance*; open it and answer:

1. Does the app use encryption? **Yes.**
2. Which algorithms? **Standard encryption algorithms instead of, or in addition to, the encryption within Apple's operating system.**
3. Will it be available in France? **No** (see below).

Apple then releases the build to testers.

**Why it is not exempt:** Linker's core implements encryption in its own code, not only through Apple's system frameworks: TLS 1.3 and REALITY, QUIC, AES-GCM, ChaCha20-Poly1305, X25519, WireGuard (Noise) and Shadowsocks AEAD. Its purpose is to encrypt and tunnel the user's traffic. Apple's exempt cases cover encryption limited to what Apple's operating system provides, or encryption used only for authentication and similar narrow purposes. A VPN fits neither. Copying `false` from an app that only uses HTTPS would be a wrong declaration.

**What follows on Apple's side** ([export compliance documentation](https://developer.apple.com/help/app-store-connect/reference/export-compliance-documentation-for-encryption)):

- **Algorithm type:** every algorithm is a published standard (IETF and similar), none proprietary. In App Store Connect choose *standard encryption algorithms instead of, or in addition to, the encryption within Apple's operating system*. Standard algorithms need no CCATS (US classification ruling).
- **France:** Apple asks for an approved French encryption declaration (ANSSI) if the app is distributed on the App Store in France. Until one exists, leave France out of the app's availability.
- **Compliance code:** Apple issues an `ITSEncryptionExportComplianceCode` only after it approves uploaded documentation. Add it, with `ITSAppUsesNonExemptEncryption` `true`, to the three Info.plists then, not before; the upload check in `testflight.sh` must change with it.

**United States (EAR):** the app is a mass-market encryption item (ECCN 5D992.c) exported under License Exception ENC, §740.17(b)(1). BIS requires an [annual self-classification report](https://www.bis.gov/learn-support/encryption-controls/annual-self-classification) for such items, unless a CCATS has been obtained for them:

- The report is due by February 1, covering the previous calendar year.
- It is emailed to `crypt-supp8@bis.doc.gov` and `enc@nsa.gov` with the subject "self-classification report".
- No report is due for a year in which nothing was exported.
- Publishing the source does not remove this. §740.17 says publicly available mass-market software stays subject to the EAR until its self-classification requirements are met.

**Open questions for the account holder** (with an export lawyer if possible):

1. Does internal TestFlight distribution already count as an export for the report, or only App Store and external TestFlight distribution?
2. §740.17(e)(3) leaves "complete binary images" out of "executable software". Does that change whether a whole-app binary needs the report?
3. Should Linker be offered in France: file the French declaration, or leave France out?
4. Who in the organization files the February report, once the account is an organization?

## First run

With no lines yet, Home shows the getting-started guide, as the desktop does: add lines (a subscription, pasted links or a config, whatever was copied, or a scanned QR code), pick a line, turn on. Add subscription also scans QR codes: the desktop shows one for each subscription; a subscription address is added as a subscription and share links are imported as lines. The camera is used only for this (`NSCameraUsageDescription`). A phone tests speed only while Linker is on (that is the VPN), so the guide picks a line without a test; the Lines page tests once Linker is on. Skip leaves it; Settings > Getting started guide opens it again. People who already have lines never see it unasked.

## Lines

The Lines tab follows the desktop's Lines page (v0.3.9): Auto and nested groups as rows of one card at the top (without an automatic group, an offer to add one), then the main group's lines with their place (measured from the real exit IP, else guessed from the name), latency and source. One row of region chips; search and a filter menu (source, grouping by place or subscription, sort, list or cards) in the navigation bar, remembered on the device. The line in use is marked; the scope button finds it, and the page scrolls to it when it opens. Long-press a line to rename it. Add (+) in the toolbar adds a subscription, pasted links or a config, or a scanned QR code (the import box no longer sits in Settings). Every policy group is in Settings > Advanced > Policy groups.

## Sites & services

The Sites tab is the desktop's Sites page: where kinds of sites (AI tools, Google, streaming, social, Telegram, GitHub, Microsoft, Apple, games, ads, mainland China), your own sites, subscribed rule lists and everything else go. Each row has a menu with the desktop's choices: Default, Home choice, Fastest, Direct, a country, a line, Block. iOS does not tell a Packet Tunnel which app made a connection, so per-app choices are not possible on iPhone; this page is how to route by service. It uses the desktop's API (`GET /v1/sites`, `POST /v1/sites/route`, `/v1/rulelists`); temporary routes are set on a computer.

## Tabs

Home, Lines, Sites and Settings: the desktop's main pages ([docs/design/ui-standard.md](../docs/design/ui-standard.md) §5.2). Requests, Subscriptions, Policy groups, Rules and Modules are Advanced on the desktop, so they are rows in Settings > Advanced. Failed actions show as toasts (red title and the next step), not system alerts.

## Data usage

Settings > Data usage (also Home's total in the status card) shows what Linker counted, as the desktop's Data usage page: today, the last 7 or 30 days and this month, a chart per hour or day, the lines that used the most, and per month (`GET /v1/stats`, `GET /v1/stats/series`). A phone breaks usage down by line only: iOS does not say which app made a connection.

## Overrides

Overrides already apply on the phone, resolved as on a desktop. The app shows them read only; they are edited in Linker on a computer:

- **Subscriptions screen:** a row for overrides that apply to all subscriptions, a small row under each subscription that has its own, and a row for overrides whose subscription is gone. Each row says how many there are, how many are off, and whether any has warnings. It opens the list in the order they apply, with each override's status and its warnings.
- **Rules screen:** each rule an override adds is shown in its place (no number), with "From override …". A rule an override takes out stays in its place, dimmed and struck through, with "Removed by override …".

The app reads `GET /v1/overrides` and `GET /v1/rules` and never changes overrides.

## Shortcuts

The app offers Shortcuts actions (App Intents, `App/Intents.swift`): **Turn On Linker**, **Turn Off Linker**, **Turn Linker On or Off**, **Set Linker Mode** (rule, global, direct) and **Choose Linker Line** (a line of the main group, or of another group picked by hand when Group is set). They match the desktop's `linker://` links ([docs/links.md](../docs/links.md)) plus on and off, run without opening the app, and answer with what changed in the desktop's words. Turn on, turn off, set mode and choose line are also ready-made in Spotlight and Siri ("Turn on Linker").

The app's screens and its actions share one Linker in the app process (`LinkerClient.shared()`).

## Widget and Control Center

`Widgets/` is a WidgetKit extension: a home screen widget (small and medium) that shows whether Linker is on, its line and mode, with a switch, and on iOS 18 a Control Center control that turns Linker on and off. The extension runs no Linker. It reads `widget.json` in the App Group directory, which the app writes when the state changes, and it asks NetworkExtension for the VPN's own state and starts or stops the Packet Tunnel directly (the tunnel starts from `tunnel.json`). Linker must have been turned on once in the app first, where iOS asks to allow the VPN.

In the Simulator there is no VPN, so the switch snaps back (a widget shows no errors; the Control Center control and Shortcuts say why). An unsigned build (`make ios-build`) has no App Group, so the widget cannot see what the app wrote either. To show real state in the Simulator, build with ad-hoc signing so the entitlements are kept.

## Words

`App/<lang>.lproj/Localizable.strings` holds the app's own texts.

`App/<lang>.lproj/Shared.strings` holds the texts for what Linker reports by code: problems (`reason.*`), changes (`chg.*`) and latency failures. They are copied from the desktop app's `web/src/i18n.tsx`, so both apps say the same thing. `Words.swift` fills in the `{name}` placeholders.

After changing those words on the desktop, run `node ios/scripts/strings-from-i18n.mjs`. CI checks that the files are current.

## How the parts talk

- **App to daemon.** The app calls the daemon's HTTP API in process (`LinkerkitManager.call`), as JSON (docs/api.md).
- **Daemon to tunnel.** The daemon writes the compiled config to `tunnel.json` in the App Group container. It starts the tunnel through `VPNController` and then drives the tunnel over `l.sock`.
- **Starting without the app.** The tunnel starts from `tunnel.json`, so it can start even when the app is not running.
