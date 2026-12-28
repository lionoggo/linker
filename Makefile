# sing-box features compiled into Linker. QUIC protocols (Hysteria2, TUIC)
# need with_quic, uTLS/REALITY need with_utls, TUN needs with_gvisor, the
# embedded Tailscale endpoint needs with_tailscale (and with_gvisor).
# with_xhttp links Xray (xray-core, MPL-2.0; NOTICE) for VLESS over XHTTP
# lines, which sing-box lacks (core/singbox xhttp_xray.go); without it
# such lines refuse connections. internal/helperrev/revgen has the same list.
TAGS ?= with_gvisor,with_quic,with_utls,with_wireguard,with_clash_api,with_dhcp,with_tailscale,with_xhttp
# The iOS Packet Tunnel: no Clash API (stats are counted in process) and no
# DHCP DNS (iOS keeps the system resolver), plus sing-box's low-memory
# buffers for the extension's ~50 MiB limit (docs/ios-plan.md).
# with_low_memory also caps XHTTP's buffers (core/singbox xhttp_lowmem.go).
IOS_TAGS ?= with_gvisor,with_quic,with_utls,with_wireguard,with_low_memory,with_xhttp
# Android's VpnService: the same, without the low-memory buffers (Android
# sets no 50 MiB limit on it; docs/android-plan.md).
ANDROID_TAGS ?= with_gvisor,with_quic,with_utls,with_wireguard,with_xhttp
SINGBOX_VERSION := $(shell go list -m -f '{{.Version}}' github.com/sagernet/sing-box)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# Info.plist wants a plain number: v0.1.0 -> 0.1.0, anything else -> 0.0.0.
APP_VERSION ?= $(shell echo "$(VERSION)" | sed -nE 's/^v?([0-9]+\.[0-9]+\.[0-9]+).*/\1/p' | grep . || echo 0.0.0)
LDFLAGS := -s -w \
	-X github.com/chenhg5/linker/internal/version.Version=$(VERSION) \
	-X github.com/chenhg5/linker/internal/cli.Flavor=$(FLAVOR) \
	-X github.com/sagernet/sing-box/constant.Version=$(SINGBOX_VERSION)
# Everything except the desktop app, which needs cgo + WebKit (macOS) to build.
PKGS = $(shell go list ./... | grep -v /cmd/linker-app)

.PHONY: helper-revision build vet test check cross clean web app preview-app windows-app windows-resource-check linux-app linux-package openwrt tun-e2e bench gateway-e2e server-e2e ui-smoke ios-framework ios-project ios-build ios-screenshots ios-archive android-aar xray-vendor

build:
	go build -tags "$(TAGS)" -trimpath -ldflags "$(LDFLAGS)" -o bin/linker ./cmd/linker

vet:
	@test -z "$$(gofmt -l cmd internal mobile)" || (echo "gofmt needed:"; gofmt -l cmd internal mobile; exit 1)
	go vet -tags "$(TAGS)" $(PKGS)
	# The phone apps' Go side compiles for iOS and Android (linking needs
	# Xcode or the Android NDK).
	CGO_ENABLED=0 GOOS=ios GOARCH=arm64 go build -tags "$(IOS_TAGS)" ./mobile/... ./internal/daemon
	CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -tags "$(ANDROID_TAGS)" ./mobile/... ./internal/daemon
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go vet -tags "purego,$(TAGS)" ./cmd/linker-app
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet -tags "$(TAGS)" ./cmd/linker-app

test:
	go test -race -tags "$(TAGS)" $(PKGS)
	# xray-core's XHTTP code has data races of its own, so its end-to-end
	# tests skip under -race and run here without it.
	go test -count=1 -tags "$(TAGS)" -run XHTTP ./internal/core/singbox
	go test -count=1 -tags "$(TAGS),with_low_memory" -run XHTTP ./internal/core/singbox

check: vet test

# macOS with Xcode: the Go side of the iOS app as an xcframework
# (ios/Frameworks/Linkerkit.xcframework). See docs/ios-plan.md.
ios-framework:
	IOS_TAGS="$(IOS_TAGS)" LDFLAGS="$(LDFLAGS)" sh scripts/ios-framework.sh

# Android SDK + NDK (ANDROID_HOME): the Go side of the Android app as an aar
# (android/app/libs/linkerkit.aar). See docs/android-plan.md.
android-aar:
	ANDROID_TAGS="$(ANDROID_TAGS)" LDFLAGS="$(LDFLAGS)" sh scripts/android-aar.sh

# macOS with Xcode and XcodeGen: ios/Linker.xcodeproj from ios/project.yml.
ios-project:
	cd ios && xcodegen generate

# The app and its Packet Tunnel for the simulator, unsigned (what CI
# builds). Needs ios-framework first. See ios/README.md.
ios-build: ios-project
	cd ios && xcodebuild -project Linker.xcodeproj -scheme Linker -configuration Debug \
		-sdk iphonesimulator -destination 'generic/platform=iOS Simulator' \
		-derivedDataPath build CODE_SIGNING_ALLOWED=NO build

# Mac only: PNGs of every iOS screen from fixture data, light and dark, in
# ios/build/screenshots (ios/scripts/screenshots.sh; CI uploads them).
ios-screenshots: ios-project
	ios/scripts/screenshots.sh

# Mac only: a signed Release archive of the iOS app, as TestFlight gets it,
# without uploading: a check before a release. TEAM=<developer team ID>.
# ios/scripts/testflight.sh uploads; see ios/README.md.
ios-archive:
	TEAM="$(TEAM)" UPLOAD=0 sh ios/scripts/testflight.sh

# Linux only: enhanced mode (TUN, Linker Helper, Fake IP) end to end in a
# private network namespace. Needs root; uses sudo when not root.
# TUN_E2E_DIR keeps the logs in a known folder. See scripts/tun-e2e/README.md.
TUN_E2E_DIR ?=
SUDO = $(shell [ "$$(id -u)" = 0 ] || echo sudo)

tun-e2e: build
	$(SUDO) env TUN_E2E_DIR="$(TUN_E2E_DIR)" unshare -n sh scripts/tun-e2e/run.sh
	$(SUDO) env TUN_E2E_DIR="$(if $(TUN_E2E_DIR),$(TUN_E2E_DIR)/vpn)" unshare -n -m sh scripts/tun-e2e/vpn.sh

# Core benchmark against mihomo, Concord and the official sing-box, in
# private network namespaces (scripts/bench, docs/benchmark.md). Linux, root
# or sudo, iperf3; downloads the pinned cores. Not part of check. QUICK=1
# leaves out the memory-under-load test; SOAK=24h runs the soak instead.
bench: build
	QUICK="$(QUICK)" SOAK="$(SOAK)" sh scripts/bench/run.sh

# The Linker Helper's revision (internal/helperrev/revision.txt): run after
# changing code that runs in the Helper; a test fails while it is stale.
helper-revision:
	go run ./internal/helperrev/gen

# third_party/xray-core: the Xray-core packages Linker links, patched
# (scripts/xray-vendor.sh). Rerun after changing its version or imports.
xray-vendor:
	TAG_SETS="$(TAGS) $(IOS_TAGS) $(ANDROID_TAGS)" sh scripts/xray-vendor.sh

# Router mode (profile gateway) end to end: a LAN device namespace behind a
# "router" namespace running Linker (scripts/gateway-e2e). Linux, root.
GATEWAY_E2E_DIR ?=
gateway-e2e: build
	$(SUDO) env GATEWAY_E2E_DIR="$(GATEWAY_E2E_DIR)" unshare -n sh scripts/gateway-e2e/run.sh
	$(SUDO) env GATEWAY_E2E_DIR="$(GATEWAY_E2E_DIR)" unshare -n sh scripts/gateway-e2e/desktop.sh

# The built UI (internal/webui/dist) against a real daemon in Chromium:
# every page in light and dark at 1100 and 860 px, plus key interactions.
# Needs Node and Playwright: cd scripts/ui-smoke && npm ci &&
# npx playwright install chromium. See scripts/ui-smoke/README.md.
ui-smoke: build
	node scripts/ui-smoke/smoke.cjs
	node scripts/ui-smoke/tailscale.cjs

# `linker server install` for real: systemd service, web UI password, upgrade,
# uninstall --purge (scripts/server-e2e). Linux with systemd, root; it
# installs into /usr/local/bin and /var/lib/linker, so throwaway machines only.
SERVER_E2E_DIR ?=
server-e2e: build
	$(SUDO) env SERVER_E2E_DIR="$(SERVER_E2E_DIR)" sh scripts/server-e2e/run.sh

CROSS_TARGETS ?= darwin/arm64 darwin/amd64 windows/amd64 windows/arm64 linux/amd64 linux/arm64

cross:
	@set -eu; resource=; \
	trap '[ -z "$$resource" ] || rm -f "$$resource"' 0 1 2 3 15; \
	for t in $(CROSS_TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
		echo "build $$t"; \
		if [ "$$os" = windows ]; then \
			resource="cmd/linker/rsrc_windows_$$arch.syso"; \
			$(GO_WINRES) make --arch "$$arch" --out cmd/linker/rsrc --in cmd/linker/winres.json \
				--file-version "$(VERSION)" --product-version "$(VERSION)"; \
			test -s "$$resource"; \
		fi; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -tags "$(TAGS)" -trimpath -ldflags "$(LDFLAGS)" \
			-o bin/linker-$$os-$$arch$$ext ./cmd/linker || exit 1; \
		if [ -n "$$resource" ]; then rm -f "$$resource"; resource=; fi; \
	done

# Rebuild the React UI into internal/webui/dist (Node 18+). Commit the result.
web:
	cd web && npm ci --no-audit --no-fund && npm run build

# macOS only: bin/Linker.app (Wails v3, cgo + WebKit) with the CLI inside.
# Signs with LINKER_SIGN_IDENTITY (Developer ID) when set, otherwise ad hoc.
# `make preview-app` builds "Linker Preview": its own name, bundle id, data,
# port (9098), CLI link (linker-preview) and login item, for testing beside
# the official app without touching it.
APP_NAME ?= Linker
APP_ID ?= dev.linker.app
# HELPER_LABEL is the Linker Helper the app registers (SMAppService): its
# socket and folder, and launchd label HELPER_LABEL.daemon. The preview has its own.
HELPER_LABEL ?= dev.linker.helper
# The URL scheme the app opens (linker://…); the preview app has its own.
APP_SCHEME ?= linker
FLAVOR ?=
# Run the resource tool on the build host, even for a cross-compiled app.
# Pin it independently of the runtime module's dependencies.
GO_WINRES = GOOS= GOARCH= CGO_ENABLED=0 go run github.com/tc-hib/go-winres@v0.3.3
# Set APP_BUILD_DIR for an isolated build without replacing an existing app.
APP_BUILD_DIR ?= bin
APP = "$(APP_BUILD_DIR)/$(APP_NAME).app"
# The glass sidebar (Settings, macOS 26) needs one private WebKit key, which
# this tag allows. An App Store build may not use private API: build it with
# MAC_APP_TAGS= and the app offers no switch (docs/appearance.md).
MAC_APP_TAGS ?= private_mac_apis
app:
	@test "$$(uname)" = Darwin || { echo "make app needs macOS"; exit 1; }
	mkdir -p "$(APP_BUILD_DIR)"
	CGO_ENABLED=1 CGO_CFLAGS=-mmacosx-version-min=12.0 CGO_LDFLAGS=-mmacosx-version-min=12.0 \
		go build -tags "production,$(TAGS),$(MAC_APP_TAGS)" -trimpath -ldflags "$(LDFLAGS) -X main.flavor=$(FLAVOR)" -o "$(APP_BUILD_DIR)/linker-app" ./cmd/linker-app
	rm -rf $(APP) "$(APP_BUILD_DIR)/Linker.iconset"
	mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Resources $(APP)/Contents/Library/LaunchDaemons "$(APP_BUILD_DIR)/Linker.iconset"
	cp "$(APP_BUILD_DIR)/linker-app" $(APP)/Contents/MacOS/linker-app
	CGO_ENABLED=0 go build -tags "$(TAGS)" -trimpath -ldflags "$(LDFLAGS)" -o $(APP)/Contents/Resources/linker ./cmd/linker
	sed -e 's/@VERSION@/$(APP_VERSION)/g' -e 's/@NAME@/$(APP_NAME)/g' -e 's/@ID@/$(APP_ID)/g' -e 's/@SCHEME@/$(APP_SCHEME)/g' cmd/linker-app/build/Info.plist > $(APP)/Contents/Info.plist
	sed -e 's/@DAEMON_LABEL@/$(HELPER_LABEL).daemon/g' -e 's/@HELPER_LABEL@/$(HELPER_LABEL)/g' -e 's/@ID@/$(APP_ID)/g' cmd/linker-app/build/helper-daemon.plist > $(APP)/Contents/Library/LaunchDaemons/$(HELPER_LABEL).daemon.plist
	for s in 16 32 128 256 512; do \
		sips -z $$s $$s cmd/linker-app/build/icon-1024.png --out "$(APP_BUILD_DIR)/Linker.iconset/icon_$${s}x$${s}.png" >/dev/null; \
		d=$$((s*2)); sips -z $$d $$d cmd/linker-app/build/icon-1024.png --out "$(APP_BUILD_DIR)/Linker.iconset/icon_$${s}x$${s}@2x.png" >/dev/null; \
	done
	iconutil -c icns "$(APP_BUILD_DIR)/Linker.iconset" -o $(APP)/Contents/Resources/Linker.icns
	rm -rf "$(APP_BUILD_DIR)/Linker.iconset"
	if [ -n "$$LINKER_SIGN_IDENTITY" ]; then \
		sh scripts/codesign.sh --force --options runtime --timestamp --sign "$$LINKER_SIGN_IDENTITY" $(APP)/Contents/Resources/linker && \
		sh scripts/codesign.sh --force --options runtime --timestamp --sign "$$LINKER_SIGN_IDENTITY" $(APP); \
	else \
		codesign --force --sign - $(APP)/Contents/Resources/linker && \
		codesign --force --sign - $(APP); \
	fi
	codesign --verify --strict $(APP) && sh scripts/check-mac-bundle.sh $(APP) && echo "built $(APP)"

# OpenWrt routers: bin/openwrt/linker-<arch> (static, no gVisor: routers
# use the system stack) and dist/linker_<version>_openwrt_<arch>.ipk and
# .apk (OpenWrt 25.12; needs apk-tools 3 or Docker, else skipped with a note)
# for each of OPENWRT_TARGETS. See packaging/openwrt, scripts/openwrt-package.sh,
# docs/openwrt.md and docs/profile.md ("Router mode").
OPENWRT_TAGS ?= with_quic,with_utls,with_clash_api,with_dhcp
OPENWRT_TARGETS ?= arm64 armv7 amd64
openwrt:
	@mkdir -p bin/openwrt
	@set -e; for a in $(OPENWRT_TARGETS); do \
		case $$a in armv7) env="GOARCH=arm GOARM=7";; mipsle|mips) env="GOARCH=$$a GOMIPS=softfloat";; *) env="GOARCH=$$a";; esac; \
		echo "build openwrt $$a"; \
		env $$env GOOS=linux CGO_ENABLED=0 go build -tags "$(OPENWRT_TAGS)" -trimpath -ldflags "$(LDFLAGS) -X github.com/chenhg5/linker/internal/daemon.BuiltinHome=/etc/linker" -o bin/openwrt/linker-$$a ./cmd/linker; \
		sh scripts/openwrt-package.sh "$(VERSION)" $$a bin/openwrt/linker-$$a; \
	done

# Linux only: bin/linux/linker-app (Wails v3, cgo + GTK 4 + WebKitGTK 6.0;
# apt install libgtk-4-dev libwebkitgtk-6.0-dev) and the CLI beside it, as
# the packages ship them. `make linux-package` then makes the .deb (the .rpm
# with rpmbuild installed, the AppImage with APPIMAGETOOL set) in dist/; see
# scripts/linux-package.sh.
linux-app:
	@test "$$(uname)" = Linux || { echo "make linux-app needs Linux"; exit 1; }
	mkdir -p bin/linux
	CGO_ENABLED=1 go build -tags "production,$(TAGS)" -trimpath -ldflags "$(LDFLAGS) -X main.flavor=$(FLAVOR)" -o bin/linux/linker-app ./cmd/linker-app
	CGO_ENABLED=0 go build -tags "$(TAGS)" -trimpath -ldflags "$(LDFLAGS)" -o bin/linux/linker ./cmd/linker

linux-package: linux-app
	sh scripts/linux-package.sh "$(VERSION)" "$$(go env GOARCH)"

# The Windows desktop app (no cgo): bin/Linker.exe for GOARCH (default amd64).
# FLAVOR=preview builds bin/Linker-Preview.exe: "Linker Preview" with its own
# data folder, port 9098 and login item, beside the official app.
# Resources are regenerated for every build so VERSION cannot go stale.
# Remove the object on success or failure; direct Go builds stay unaffected.
WINDOWS_EXE = $(if $(filter preview,$(FLAVOR)),Linker-Preview.exe,Linker.exe)
windows-app:
	@set -eu; \
		arch=$${GOARCH:-amd64}; \
		case "$$arch" in amd64|arm64) ;; *) echo "windows-app supports amd64 and arm64"; exit 1;; esac; \
		resource="cmd/linker-app/rsrc_windows_$$arch.syso"; \
		trap 'rm -f "$$resource"' 0 1 2 3 15; \
		$(GO_WINRES) make --arch "$$arch" --out cmd/linker-app/rsrc --in cmd/linker-app/build/winres.json \
			--file-version "$(VERSION)" --product-version "$(VERSION)"; \
		test -s "$$resource"; \
		GOOS=windows GOARCH=$$arch CGO_ENABLED=0 go build -tags "production,$(TAGS)" -trimpath \
			-ldflags "$(LDFLAGS) -X main.flavor=$(FLAVOR) -H windowsgui" -o bin/$(WINDOWS_EXE) ./cmd/linker-app

# Inspect the actual PE, extracted version/manifest, and every icon size.
# Example: make windows-resource-check EXE=bin/Linker.exe KIND=gui VERSION=v1.2.3
windows-resource-check:
	@set -eu; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' 0 1 2 3 15; \
		$(GO_WINRES) extract --dir "$$tmp" "$(EXE)"; \
		python3 scripts/check-windows-resources.py "$(EXE)" "$$tmp/winres.json" "$(VERSION)" "$(KIND)" "$${GOARCH:-amd64}"

preview-app:
	$(MAKE) app APP_NAME="Linker Preview" APP_ID=dev.linker.app.preview APP_SCHEME=linker-preview FLAVOR=preview HELPER_LABEL=dev.linker.helper.preview

clean:
	rm -rf bin
