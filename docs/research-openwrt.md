# Research: Linker on OpenWrt routers

Status: research (LNK-69), December 2026. No production code yet. Numbers below come from builds of `main` (49354a0, sing-box 1.14.6, Go 1.26) and from running `linker daemon` inside the official `openwrt/rootfs:x86-64-24.10.4` image, with local test servers and a generated test subscription only.

**Recommendation:** worth doing, for routers with **256 MB RAM or more** and **arm64, armv7 or x86-64**, as a headless service with Linker's own web UI, in three phases (below). 128 MB devices only after the rule-set memory work in phase 1; MIPS routers are possible but not worth targeting first.

## 1. Architectures and size

All targets build with the current `TAGS` (`CGO_ENABLED=0`, `-trimpath -s -w`):

| Target | Builds | Size, full TAGS | Size, trimmed¹ | UPX `--lzma` | Runs (qemu-user) |
|---|---|---|---|---|---|
| linux/arm64 | yes | 44.2 MB | — | 10.2 MB | yes |
| linux/arm (GOARM=7) | yes | 43.6 MB | — | 9.9 MB | yes |
| linux/mipsle (softfloat) | yes | 50.1 MB | 45.0 MB | 9.9 MB | yes |
| linux/mips (softfloat) | yes | 50.1 MB | — | — | yes |
| linux/amd64 | yes | 47.5 MB | — | 12.4 MB | yes (native) |

¹ Trimmed = `with_quic,with_utls,with_clash_api`: drops gVisor (not needed on a router, see section 3), WireGuard and DHCP DNS. Going further saves little: no tags at all is still 40.5 MB on mipsle. The size is sing-box and its protocol stacks, not Linker (Linker's own packages are about 1.6 MB; the web UI 0.8 MB). xz-compressed the mipsle binary is 8.6 MB, which is roughly what an ipk would weigh.

What can be cut for a router build: `with_gvisor` (use the system stack and nftables, section 3), `with_wireguard` (unless people ask), `with_dhcp` (the router *is* the DHCP server). Keep `with_quic` (Hysteria2, TUIC) and `with_utls` (REALITY), which are what users' nodes need.

**Flash:** about 45 MB uncompressed. Fine on routers with 128 MB+ NAND (most current arm64 routers); too big for 16/32 MB NOR flash, where only an extroot (USB) or running from `/tmp` would work.

**UPX is not worth it on a router.** It saves flash but costs RAM: measured in OpenWrt, the plain binary at idle uses 41 MB RSS of which only **6 MB is private** (the rest is the file mapped from flash, which the kernel can drop and re-read under pressure); the UPX binary holds **52 MB private** that can never be dropped. Startup is also 5–6× slower. Ship uncompressed binaries in a compressed package instead.

## 2. Memory

Measured in the OpenWrt 24.10 x86-64 image (64-bit; 32-bit ARM/MIPS should be similar or a little lower):

| Situation | RSS | Peak (HWM) |
|---|---|---|
| Daemon idle, core running, 200 test nodes, `MATCH,DIRECT` | 45 MB (6 MB private) | 47 MB |
| Same after 300 proxied requests and 40 MB of downloads | 47 MB | 47 MB |
| 1000 nodes + one 108k-entry rule list (100k domains, 8k CIDRs, the size of geosite-cn) | 62 MB | **209 MB** |
| Same with `GOMEMLIMIT=40MiB GOGC=50` | 57 MB | 104 MB |

Step by step, the large peak comes from rule lists, not from the proxy:

| Step | RSS | Peak |
|---|---|---|
| Daemon started | 33 MB | 33 MB |
| 1000-node subscription added | 48 MB | 51 MB |
| Rule list downloaded and converted | 136 MB | 144 MB |
| Core started (loads the converted list) | 63 MB | 209 MB |

Linker converts a `list` rule set to a sing-box **source (JSON)** file (2.5 MB here) and the core parses it at start; both the conversion and the JSON parse hold the whole list several times over.

**Update (phase 1):** lists are now converted to binary `.srs` (449 KB here). Starting or reloading the core with it allocates 8 MB instead of about 300 MB, so the 209 MB peak at core start is gone. Converting a large list still peaks at about 80 MB of live heap, because sing-box's domain index builder keeps a node per character while it runs; it happens only when a list is added or updated. Measured again in the same image: peak 127 MB, then 59 MB steady (103 MB peak with `GOMEMLIMIT=40MiB`).

**Verdict:**
- **256 MB+:** fine today, including large rule lists (with `GOMEMLIMIT` set by the init script).
- **128 MB:** OpenWrt itself leaves about 60–80 MB free. Fine with node subscriptions and small lists; **not safe with geosite-sized lists** until phase 1 fixes the peak. The fixes: write rule sets as binary `.srs` (sing-box's own compiled format, loaded without a JSON parse), convert in a streaming way instead of building the whole list in memory, and set `GOMEMLIMIT` by default on routers. sing-box's `route_address_set` (section 3) can also move CN IP lists into nftables sets, out of the Go heap.
- **64 MB:** no.

## 3. Transparent proxy

On a router Linker runs as root, so no Linker Helper is needed: the daemon runs the core in-process, with a TUN or redirect inbound instead of (or besides) the local proxy port.

| Option | How | Fits OpenWrt 23/24 (fw4, nftables) | Notes |
|---|---|---|---|
| **TUN + `auto_route` + `auto_redirect`** (recommended) | sing-box creates a TUN interface; with `auto_redirect` it writes its own nftables table that redirects TCP to its redirect listener and sends UDP through the TUN | yes: nftables only, its own table beside fw4's | What sing-box documents for routers; no gVisor needed (system stack). Rules removed on stop. Needs `kmod-tun` and nftables modules (`kmod-nft-*`) installed. |
| `tproxy` inbound + our own nft rules | `ip rule`/`fwmark` + nft `tproxy` for TCP and UDP | yes, but we write and maintain the nft rules | What homeproxy does. More control, more code to keep right. |
| `redirect` inbound | nft `redirect` for TCP only | yes | No UDP (QUIC, games); not enough alone. |

**Per-device routing:** sing-box 1.14 has what the Devices page needs: TUN `include_mac_address`/`exclude_mac_address` (which LAN devices are captured at all), and route rules on `source_ip_cidr`, `source_mac_address` and `source_hostname` (from the DHCP leases). Linker already writes `SRC-IP-CIDR` device rules (the gateway work, PR #6); MAC and hostname rules would be new rule types.

**DNS:** OpenWrt's dnsmasq owns port 53 and serves DHCP names. Two ways: (a) TUN/auto_redirect hijack-DNS for LAN clients (sing-box answers, Fake IP works for the whole LAN), keeping dnsmasq for local names via a `dns.policy` entry for `lan`; or (b) dnsmasq forwards to sing-box on `127.0.0.1:1053`. (a) is closer to how enhanced mode already works; (b) is the conventional OpenWrt setup and simpler to undo. Phase 1 should try (a) and keep (b) as the documented fallback.

**IPv6:** sing-box's TUN and `auto_redirect` handle v6; Fake IP has a v6 range. Risk: many ISPs hand out v6 by default, so v6 must be captured too (or v6 DNS answers filtered), otherwise traffic leaks around the proxy. Test on a real dual-stack line.

**Compared with the desktop enhanced mode:** the same compiler path (`tun: true`), plus `auto_redirect`, the MAC/interface options and `route_address_set`, and without the Helper and its macOS DNS handling.

## 4. Packaging

- **Format:** OpenWrt 23.05/24.10 use **ipk** (opkg). OpenWrt snapshots have moved to **apk** (apk-tools v3), and the next stable release is expected to follow, so plan for both. Building them is cheap outside the OpenWrt SDK for a static Go binary: an ipk is three tar/gzip members; an apk needs `apk mkpkg`. A feed (or GitHub Releases plus `opkg install <url>`) per architecture.
- **Layout:** `/usr/bin/linker`; config and state in **`/etc/linker`** (the profile, listed in the package's conffiles and in `/lib/upgrade/keep.d/linker`, so it survives package upgrades and sysupgrade); caches, rule sets and logs in `/var/lib/linker` or `/tmp/linker` (RAM), so flash is not worn by rule-set updates.
- **procd init script** `/etc/init.d/linker`: `linker daemon run --home /etc/linker`, `procd_set_param respawn`, `GOMEMLIMIT` from available memory, start after network, and a `reload` action that asks the running daemon to re-read the profile through its API rather than restarting it (a small new command).
- **Upgrades:** by the package manager. Linker's in-app updater should be off in this build (as the preview build does with `NoUpdates`).
- **Web UI:** prefer **Linker's own web UI** served by the daemon on the LAN, over a LuCI app. The UI is the product (same pages as the desktop app), LuCI would mean rewriting it in Lua/ucode, and the daemon already has the API. New work: serve `internal/webui` from the daemon (today only the desktop app does), bind it to the LAN address, and add a **login** (password set on first run or through `linker` on the SSH console; session cookie; rate limiting; the API token stays for CLI and agents). A tiny LuCI page that only links to the UI and shows status is a nice-to-have.

## 5. Compared with existing router proxies

| | OpenClash | homeproxy | passwall / passwall2 | Linker (proposed) |
|---|---|---|---|---|
| Core | mihomo (Clash Meta) | sing-box | Xray, sing-box, others | sing-box (embedded) |
| UI | LuCI, big | LuCI, small | LuCI | Linker's web UI (same as desktop) |
| Config | Clash YAML | UCI → sing-box JSON | UCI | Linker profile (YAML), Clash import |
| Transparent proxy | redirect/tproxy/TUN | tproxy/TUN | iptables/nft rules | TUN + auto_redirect |
| Footprint | large (core + LuCI + scripts) | small | medium | ~45 MB binary, 45–60 MB RAM |

**Where Linker is better:** the same profile and UI on Mac, Windows, Linux and the router; agent-friendly CLI, local API and MCP (an agent can explain and change routing on the router); `route explain`; measured exit country and speed-picked groups; per-device pages; Clash and Surge import.

**Where it is weaker:** no LuCI integration (people expect it on OpenWrt); one large static binary where homeproxy uses the system's sing-box package; younger and untested on routers; the rule-set memory peak above; no OpenWrt-specific features yet (UCI, firewall zones).

## 6. Conclusion and phases

Do it, targeting **arm64 and x86-64 first, armv7 second, MIPS later or never**, 256 MB+ officially and 128 MB after phase 1.

| Phase | What | Effort |
|---|---|---|
| **1. Headless router build** | Router build tags; `tun` + `auto_redirect` + LAN capture in the compiler (with `TestCheckDefaultAndRichProfiles` coverage); DNS hijack with dnsmasq coexistence; IPv6 capture; rule sets as binary `.srs` with streaming conversion and a default `GOMEMLIMIT`; ipk with procd init and `/etc/linker`; CLI only. Tests: an OpenWrt-container end-to-end test like `scripts/tun-e2e` (netns, a LAN client namespace behind the "router"), plus one real router. | 1.5–2 weeks |
| **2. LAN web UI** | Daemon serves the web UI on the LAN with login and sessions; router-specific pages (LAN devices from DHCP leases, MAC/hostname rules, WAN status); updater off. | 1–1.5 weeks |
| **3. Distribution** | apk packages for newer OpenWrt; a package feed; optional minimal LuCI status page; armv7 builds; docs for popular routers. | about 1 week |

The real-router check needs one arm64 router with 256 MB+ RAM (for example a Filogic MT7981 or IPQ60xx device) running OpenWrt 24.10.

## How this was measured

- Cross builds: `GOOS=linux GOARCH=<arch> [GOARM=7|GOMIPS=softfloat] CGO_ENABLED=0 go build -tags "<TAGS>" -trimpath -ldflags "-s -w" ./cmd/linker`; `upx -q --lzma`; runs checked with `qemu-<arch>-static linker version`.
- Memory: `docker run --network host openwrt/rootfs:x86-64-24.10.4`, the amd64 binary mounted read-only, a fresh `--home` per run, a local HTTP server serving a generated base64 subscription (Shadowsocks nodes on unused 10.x addresses) and a generated 108k-entry list; load by `curl -x` through the mixed port to a local file server; `VmRSS`, `VmHWM`, `RssAnon` and `RssFile` from `/proc/<pid>/status`.
