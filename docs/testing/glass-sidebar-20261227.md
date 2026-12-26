# Glass sidebar on macOS (2026-12-27)

The sidebar is solid by default, with a **Glass sidebar** switch in Settings on
macOS 26 or later. How it works is in
[appearance.md](../appearance.md#glass-sidebar-macos).

## Facts

- **Transparent web view.** `WKWebView` has no public property for it. The
  macOS 26.1 SDK header and Apple's documented `drawsBackground` (the legacy
  `WebView` only) offer nothing; `underPageBackgroundColor` only colours the
  overscroll area ([Apple](https://developer.apple.com/documentation/webkit/wkwebview/underpagebackgroundcolor)).
  Wails 3.1.0 does it in `mac_private_api_darwin.go`, compiled only with
  `-tags private_mac_apis`: `[webView setValue:@NO forKey:@"drawsBackground"]`,
  a private key. Without the tag it is a no-op (`mac_public_api_darwin.go`).
  WebKit has an open request to make it public
  ([bug 221663](https://bugs.webkit.org/show_bug.cgi?id=221663)).
- **Public routes.** (a) SwiftUI's `WebView` has `webViewContentBackground(_:)`
  from macOS 26 (SDK interface `_WebKit_SwiftUI`), but that is not the
  `WKWebView` Wails builds. (b) A native sidebar beside the web view
  (`NSSplitViewItem` [sidebar behaviour](https://developer.apple.com/documentation/appkit/nssplitviewitem/behavior-swift.enum/sidebar))
  is public, and means rebuilding the navigation, badges and status natively.
  A material view *over* the web view would cover the sidebar's text. So
  Linker uses the private route.
- **Liquid Glass.** `NSGlassEffectView` is public, macOS 26.0 and later
  ([Apple](https://developer.apple.com/documentation/appkit/nsglasseffectview)).
  Linker's oldest macOS is 12.0 (`Info.plist`, `-mmacosx-version-min`). Older
  versions stay solid: their
  [sidebar material](https://developer.apple.com/documentation/appkit/nsvisualeffectview/material-swift.enum/sidebar)
  looked almost solid and hardly changed with what was behind it.
- **Direct DMG and notarisation.** Notarisation "is not App Review" and scans for
  malicious content and code-signing problems
  ([Apple](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution)).
  Inference: a private KVC key does not stop notarisation. Not tried.
- **Mac App Store.** Guideline 2.5.1: "Apps may only use public APIs"
  ([Apple](https://developer.apple.com/app-store/review/guidelines/)), and 2.4.5
  requires sandboxing. Inference: a build with the private key would be rejected.
  The app already calls another private method, `-[WKWebView _close]`.
- **Risk of the private key (inference).** A future WebKit may refuse or ignore
  it. Both cases are covered under Fallbacks below.

## In the native window

Linker Preview with its own `LINKER_HOME`, port and test lines, macOS 26.
Captures composited only the preview window and a test backdrop (black, white, coloured blocks with text).

- Off: the sidebar is one solid colour over all three backdrops (light
  238 238 240, dark 17 17 19) on all 13 pages; only the selection differs.
- On and off again from Settings takes effect at once. All 13 pages looked
  right, light and dark, on and off.
- Launch: off is solid from the first frame; on is glass from the first
  frame in light, and in dark after one plain dark frame (about 70 ms). The
  choice survives a restart, both ways.
- Lightweight close frees the web view; reopening shows glass from the first
  frame.
- 860x640: the last sidebar item is visible. Resizing: nothing showed
  through the content in the sampled frames.
- A real drag on the glass title strip moved the window.
- Full screen: the glass is flat grey (light about 201, dark about 20).

Lowest contrast of sidebar text over the three backdrops, focused and not:

| | section labels and status | items | count badge |
|---|---|---|---|
| Glass, light | 7.70 | 6.28 | 6.73 |
| Glass, dark | 9.09 | 7.36 | 7.46 |

## Fallbacks

`LINKER_GLASS_TEST` (read by Linker Preview only) fakes a system:

| Value | Result |
|---|---|
| `reduce-transparency`, `increase-contrast` | solid; the switch explains why |
| `no-key` (the private key does not exist) | solid; the switch says it cannot be shown; logged |
| `ignored-key` (the key is accepted and ignored) | a solid, readable tinted sidebar; no notice |
| `unsupported` (as on older macOS) | no switch, solid |

## Automated checks

`make web`, `npm test` (59 of 59), typecheck, `make vet`, `make test` and
`tailscale.cjs` (28 of 28) passed. `make ui-smoke`: 168 passed, 1 failed, the
[enhanced-mode step](pages-refresh-20261226.md#the-failing-ui-smoke-step).

## Not verified

- The real accessibility switches, a real wallpaper, and switching the system
  appearance while running.
- Scrolling the sidebar: it fits at the smallest window height reached (594),
  so it did not need to scroll.
- macOS 12 to 25, Intel Macs, multiple displays, battery and GPU cost,
  notarisation.
- A Linux app build with cgo (not possible on this Mac); the Windows app
  compiles and Linux passes `go vet` with the `purego` tag.
