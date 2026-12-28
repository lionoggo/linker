# Linker for Android end to end (emulator)

`run.sh` installs the debug APK on a running emulator, connects the VPN the
way a person does (VPN permission, then Turn on) and checks where
the emulator's traffic goes. CI runs it in the `android-e2e` job on an
x86_64 API 34 emulator and uploads the screenshots and logs.

```bash
make android-aar && (cd android && ./gradlew assembleDebug)
emulator -avd <name> &             # or a phone with USB debugging
sh scripts/android-e2e/run.sh      # APK=... to test another APK
```

It needs `adb`, Go, `python3` and an emulator or device that `adb` sees. The
APK must be a debug build (`run-as` writes the test profile into the app's
files). It uses no internet: only loopback and reserved addresses.

## Setup

- A web server on this machine at `127.0.0.1:18080`.
- The "remote server": a Shadowsocks inbound on `127.0.0.1:28388`
  (`ss-server.json`, run by `ssserver/`, Linker's embedded core) whose
  outbound always dials `127.0.0.1`. The emulator reaches it as `10.0.2.2`.
- Requests go from `adb shell` (the app `com.android.shell`) to
  `http://203.0.113.5:18080/ok`. That address (TEST-NET-3) answers only
  through the node, so a reply proves the request went through Linker's
  tunnel and the node, and no reply means it went direct.
- A UDP echo at `127.0.0.1:18053` (`udpecho.py`): through the node,
  `203.0.113.5:18053` answers.
- `netprobe/`, built for the emulator and pushed to `/data/local/tmp`, makes
  single TCP, UDP and DNS exchanges as the shell or, with `run-as`, as
  Linker's own app.

Each case starts from fresh app data with its own `profile.yaml`.

## Checks

1. The APK installs, the VPN connects, and the system shows a VPN network.
2. An `IP-CIDR` rule sends the request through the node. Screenshots of the
   app and of the notification.
3. After Disconnect the request goes direct again.
4. Per-app VPN, `exclude: [com.android.shell]`: the shell goes around the VPN.
   A socket bound to the VPN interface by the shell (an app outside the VPN)
   is refused. Linker's own unconnected UDP and DNS still go through.
5. Per-app VPN, `include: [com.android.shell]`: the shell goes through it,
   unconnected UDP and DNS included.
6. `PROCESS-NAME,com.android.shell,Proxy`: the package rule matches the shell.
7. The same rule for another package does not match.
8. The node's log shows the connections.
9. Apps: the shell, routed through a line of its own, reaches the server
   while the Home choice does not; back on the Home choice it does not.
10. The screens a person uses (Lines, policy groups, Requests, Settings,
   the guide, the tile, shortcuts, the widget), with screenshots; in
   Settings, Scan QR code opens the scanner (the camera allowed
   beforehand) and Appearance switches the accent colour and back.
11. The AI assistant, from Settings, against a stand-in model service on
   this machine (`fakemodel.py`, OpenAI-compatible, port 18081): the setup
   card, then a question gives a tool step, a reply and a card that changes
   nothing until Apply adds the rule. Screenshots in light and dark.

Output is one `PASS` or `FAIL` line per check and `RESULT pass=N fail=M`;
the exit code is 0 when everything passes, 1 when anything fails and 2 when
there is no emulator or APK. `ANDROID_E2E_DIR` keeps `screens/*.png`,
`logcat.txt` (Linker's lines), `ss.log` and the test profiles.
