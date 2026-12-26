# Core benchmark

`make bench` measures Linker's proxy core against three others on one Linux machine:

| Core | What runs | Version |
|---|---|---|
| Linker | `linker daemon run` (sing-box embedded), built from this checkout with the release tags | this checkout |
| mihomo | the official release binary | pinned in [scripts/bench/cores.json](../scripts/bench/cores.json) |
| Concord | the official release binary (the Rust core FlClash 0.9.6 and later use) | pinned |
| sing-box | the official release binary, running the config Linker compiles | pinned (the version Linker embeds) |

It is not part of `make test` or `make check`. A weekly workflow runs the quick set for Linker alone and fails when a number is more than 15% worse than the stored baseline ([below](#weekly-check)).

## Running it

```bash
make bench                 # the full set, 5 rounds: about 6 hours on 4 CPUs
make bench QUICK=1         # without the 15-minute memory-under-load test: about 1.5 hours
make bench SOAK=24h        # one core under steady traffic for 24 hours
```

It needs Linux, root (it uses `sudo` when not root), `iperf3`, `ip`, `nsenter`, `unshare` and `taskset`, and Go to build the driver. Variables, all optional:

| Variable | Meaning |
|---|---|
| `CLIENTS` | cores to measure, comma-separated (default `linker,mihomo,concord,sing-box`; `SOAK` takes the first) |
| `RUNS` | rounds (default 5) |
| `QUICK=1` | leave out the memory-under-load test |
| `TUN=0` | leave out the TUN-mode measurements |
| `BENCH_OUT` | results folder (default `bench-results/<UTC time>`, ignored by git) |
| `BENCH_CACHE` | where the downloaded cores are kept (default `~/.cache/linker-bench`) |
| `BENCH_FLAGS` | more driver flags: `--cpus core=0-1,server=2,load=3`, `--mem-load 5m`, `--mem-after 10m`, `--conns 1000` |
| `BENCH_KEEP=1` | keep the work folder with every core's log and config |

Before measuring, the third-party cores are downloaded from their projects' GitHub releases and checked against the SHA256 in `scripts/bench/cores.json`; nothing is downloaded while measuring, and no binary is committed. Concord's digest is the one its release's `SHA256SUMS` lists; mihomo and sing-box publish no checksum file for these assets, so theirs were taken from the first download. To move to a new version, change its `version`, `url` and `sha256` together.

The results folder holds `results.json` (every round's value of every number, plus the raw request times and memory series) and `results.md` (the table).

## Setup

Everything runs on the one machine, in two private network namespaces joined by a veth pair; the machine's own network is not touched and no packet leaves it.

```
client namespace (unshare -n)                           upstream namespace
  driver: load, SOCKS forwarder for iperf3     veth        official sing-box server: Shadowsocks 2022
  core under test (mixed port 127.0.0.1:17890) ------        (2022-blake3-aes-128-gcm) and VLESS + REALITY (Vision)
  iperf3 client                               192.0.2.1/30   origin 203.0.113.3: HTTP, TCP echo, iperf3 server,
  default route via 192.0.2.2                                 and the TLS 1.3 server REALITY hands unknown clients to
```

- The proxy server (203.0.113.2) and the origin (203.0.113.3) sit behind the client's default route, not on its connected subnet, so TUN mode captures traffic to them as it would on a real network. Anything else the client sends (a core looking for the internet) is answered at once with "network unreachable".
- The server, its keys and the origin are made afresh each run; the keys stay in the run's temporary folder.
- CPUs are pinned with `taskset` so the pieces do not take each other's time: on 4 or more CPUs the core under test gets CPUs 0-1, the upstream (server, origin, iperf3 server) CPU 2, and the load (driver, iperf3 client) CPU 3. On fewer CPUs nothing is pinned. Both Go and Rust cores size their worker threads to the CPUs they are allowed.
- Each round starts every core afresh, in an order that rotates from round to round. Each profile below gets a fresh process. A test that fails is recorded in the results' errors and the others go on.
- The open-file limit is raised to 65536 for everything started, so 1,000 connections fit every core.

### One profile, four cores

There is one source, a Clash YAML profile:

- mihomo and Concord read it as it is.
- Linker imports it with `linker profile import-clash`, the way a user would.
- The official sing-box runs the config Linker compiles from it (`linker profile compile`), with its own log and cache file. The one Linker-only piece, the DNS server that falls back through a list in TUN mode (`linker-dns-fallback`), becomes the first server of its list; the test traffic uses addresses, not names.

So the sing-box column is Linker's configuration on the upstream core: where Linker and sing-box agree, the cost is in the configuration (what Linker compiles); where they differ, it is in Linker's daemon or its build.

Each core's defaults are kept, apart from what the profile says (mixed port, `ipv6: false`, rule mode) and what the test needs (mihomo's controller, used only to reload it). In particular Linker's compiled config sniffs every connection (sing-box's `sniff` action, 300 ms timeout) and turns on `find_process` (the Connections view names the app behind each connection); mihomo's and Concord's sniffing and process lookup stay at their defaults.

Profiles:

- **small**: 1 node and 10 rules (9 that never match the test traffic, then `MATCH,Proxy`).
- **large**: 200 nodes (all on the one server, half Shadowsocks 2022, half VLESS), 9 selector groups, and 30,001 rules: 45% `DOMAIN-SUFFIX`, 20% `DOMAIN`, 5% `DOMAIN-KEYWORD`, 30% `IP-CIDR` with `no-resolve`, spread over DIRECT, REJECT and the groups, then `MATCH,Proxy`. The rules are generated from a fixed seed, the same lines every run, rather than stored (a megabyte of text); `go run ./scripts/bench rules` prints them. None matches the test traffic, so every request walks the whole list.

Requests "by name" ask the core for `origin.bench.test`, which only the server can resolve, so name rules are checked; the rest ask for the origin's address.

## What is measured

| Number | How |
|---|---|
| Cold start | from launching the core to the first request through it that succeeds (polled every 5 ms). Linker is relaunched as the app opens it: `linker daemon run` with the core running when it last stopped, so the daemon starts and resumes the core. |
| Idle memory | resident memory (VmRSS) 15 s after the first request, small and large profile. For Linker in TUN mode, the daemon and the Linker Helper (which runs the core in enhanced mode) together. |
| Throughput | iperf3 through the core's SOCKS5 port, 10 s after 2 s warm-up: TCP download with 1 and 8 streams, TCP upload with 1, UDP download offered at 1 Gbit/s (1200-byte datagrams). iperf3 speaks no SOCKS, so the driver forwards its TCP (CONNECT) and UDP (UDP ASSOCIATE); every core gets the same forwarder. The "share of direct" rows divide by the same test without a proxy in the same round. |
| Peak memory under throughput | the highest RSS sampled every 200 ms during the 8-stream download. |
| CPU at 200 Mbit/s | a 15 s download capped at 200 Mbit/s; the core's CPU time (user + system) over the steady middle, 100% = one CPU. |
| Latency | 500 HTTP requests, one at a time, each on a new connection (dial, SOCKS5 handshake, proxy handshake, a 1 KB answer), by name. "Added" is the proxied p50/p99 minus a direct request's in the same round. |
| Large vs small profile | the same latency test with the large profile, minus the small profile's. |
| New connections per second | 16 workers for 10 s, each opening a connection through the core, making one HTTP request (1 KB answer) and closing it. |
| Server speaks first | 50 connections, one after another, to a server that sends a greeting as soon as it accepts (as SSH, SMTP, IMAP and FTP servers do, so the client sends nothing first): the time from dialling until the greeting arrives, p50. A core that waits for the client's first bytes (to sniff the protocol) before it connects onwards waits out its timeout here. |
| Reload | the rule change `IP-CIDR,203.0.113.3/32,DIRECT` is added before the others, and the time measured until the origin's `/ip` page shows the client's own address (the request went DIRECT). Linker: `linker rule add`; mihomo: rewritten profile and `PUT /configs`; Concord and sing-box: rewritten file and SIGHUP. |
| Memory under load | 1,000 connections opened through the core to the echo server, each sending 64 bytes a second and reading them back for 5 minutes, then closed; RSS every 5 s, its peak and last value under load, and the RSS 10 minutes after they closed. Failed exchanges are counted. Left out with `QUICK=1`. |
| TUN mode | each core's TUN with auto-route (stack `mixed` where the core has one), the small profile: idle memory, throughput, CPU at 200 Mbit/s and latency, with traffic sent straight to the origin's address and captured by the TUN interface. A session first checks that the origin sees the proxy server, not this machine. Linker runs it as the app does on Linux: enhanced mode through the Linker Helper (a private label, as in `make tun-e2e`). Interfaces, policy rules or nftables tables a core leaves behind after it stops are removed and reported in the errors. |
| VLESS + REALITY | the TCP downloads, CPU at 200 Mbit/s and latency again with the small profile's node on VLESS + REALITY (Vision). UDP is only measured over Shadowsocks 2022. |

Every number is given as the median of the rounds, with the lowest and highest round.

### Soak

`make bench SOAK=24h` runs one core (the first in `CLIENTS`, default Linker) with the large profile under steady traffic: 20 HTTP requests a second (each on a new connection) and a 20 Mbit/s iperf3 download, taking the link down for 10 seconds every 15 minutes. It records crashes (the core is started again and the soak goes on), failed requests outside the link's down time and the 20 seconds after, failed iperf3 runs, RSS every minute, open files (sockets included) and OS threads every minute (from `/proc`), and Linker's goroutines (`linker diag export`; other cores don't report theirs), with the slope of each after the first hour (least squares, per hour). A count that keeps climbing under steady traffic is a leak even when memory hides it. Results: `soak.json` and `soak.md`. It is not run in CI.

## Results (December 2026)

A full run (`RUNS=5`, enhanced mode included) on a 4-CPU Intel Xeon (2.1 GHz) VM, then two follow-ups: the latency split (`CLIENTS=linker,mihomo,sing-box,sing-box-nofp,sing-box-nosniff,sing-box-bare RUNS=3 QUICK=1`) and Linker's Go heap (`CLIENTS=linker RUNS=2`). Linker is built from commit 3ab41503 (main after #378); the others are the versions in cores.json.

What they show for Linker:

1. **A large profile starts slowly and applies changes slowly.** Cold start takes 4.5 s (sing-box 2.0 s, mihomo 0.14 s, Concord 0.10 s), and a rule change takes 5.9 s to apply (sing-box 3.7 s, mihomo 0.13 s). Linker builds the whole config twice: once to check it and name its rules (`CheckRules` in the daemon), then again to start the core. That matches it taking about twice as long as sing-box. Taking the rule names from the started core instead would halve it. The rest is sing-box building 10,000 inline rules, which mihomo and Concord do in about 0.1 s.
2. **Each new connection costs about 2 ms more than direct, half of it the process lookup.** In the latency split, sing-box with Linker's config adds 2.10 ms at p50. Without `find_process` it adds 1.11 ms, without sniffing 1.93 ms, and without both 1.03 ms; mihomo adds 0.91 ms. Linker turns the process lookup on whenever the connections view is available (`clash_api`), in system proxy mode too, where it is not needed to route. Turning it off there, or looking the process up only for connections a rule or the view needs, would bring new connections per second from about 2,300 to about 3,200, as mihomo's.
3. **When the server speaks first (SSH, SMTP, FTP), the greeting comes 300 ms late.** This is not sniffing: it stays at 302–304 ms in every sing-box variant, bare included. sing-box's connection manager waits up to `ReadPayloadTimeout` (300 ms) for the client's first bytes, to send them with the protocol's header (`kickWriteHandshake` in `route/conn.go`). Concord waits 200 ms, and mihomo sends the header at once (0.5 ms). Fixing it means a change in the core, for example a shorter wait for ports where the server speaks first.
4. **Memory.** Idle with the small profile, Linker uses 50 MB RSS, of which the Go heap in use is 5 MB. The rest is mostly the binary's own pages, which are about the same for sing-box (54 MB). With the large profile, Linker uses 294 MB against sing-box's 156 MB. Ten minutes after the 1000-connection load, Linker is still at 74 MB (sing-box 60, mihomo 42). The "Go heap in use" rows come from the diagnostics report, which reads the runtime's numbers without collecting garbage first, so they include garbage not yet collected (23.5 MB). A heap profile taken after a collection, at the same moment, shows 8.4 MB live against 5.1 MB idle. The 3.3 MB more are bounded lists: sing-box's last 1,000 closed connections, Linker's request log (1,000) and the usage sampler, which drops each connection when it closes. There is no leak. The rest of the RSS above idle is memory the Go runtime has not yet given back to the system. In enhanced mode it idles at 96 MB (sing-box 57).
5. **Throughput, UDP and REALITY are on par** with sing-box and Concord, and ahead of mihomo in single-stream TCP and UDP. Linker's small profile starts fastest (44 ms).

In the latency split, the first round of `sing-box-bare` measured a lower connection rate (2,538 against 3,199 and 3,825) while other work ran on the machine. The medians, and the p50 latencies the conclusions rest on, are consistent across the three rounds.

The full run (each cell is the median, with the lowest and highest round in brackets):

Machine: Intel(R) Xeon(R) Processor @ 2.10GHz, 4 CPUs, 16 GiB, Linux 6.18.44-fc-v5705. CPUs: core 0-1, server 2, load 3. 5 rounds; each cell is the median, with the lowest and highest round in brackets.

| Metric | Linker (commit 3ab41503) | mihomo v1.19.35 | concord v0.1.1+3 | sing-box 1.14.6 | direct |
|---|---|---|---|---|---|
| Cold start to first request, small profile, ms ↓ | 44.5 (43.8–51.3) | 453 (241–2073) | 119 (102–1293) | 137 (70.1–178) | |
| Cold start to first request, large profile, ms ↓ | 4515 (4228–4795) | 141 (107–167) | 101 (95.7–113) | 2031 (1534–2258) | |
| Idle memory (RSS), small profile, MB ↓ | 50.4 (49.9–50.5) | 38.6 (38.1–39.3) | 21.2 (20.9–21.6) | 53.5 (53.2–54.4) | |
| Idle memory (RSS), large profile, MB ↓ | 294 (291–294) | 50.4 (49.5–52.5) | 24.4 (24.4–24.8) | 156 (156–158) | |
| TCP download, 1 stream (SS2022), Mbit/s ↑ | 8891 (7892–9528) | 6570 (5586–7994) | 9477 (8204–10978) | 8846 (8212–12416) | 18577 (18399–20130) |
| TCP download, 1 stream, share of direct, % ↑ | 44.2 (42.9–50.5) | 35.6 (30.4–42.4) | 50.2 (44.6–54.5) | 46.9 (40.8–67.2) | |
| TCP upload, 1 stream (SS2022), Mbit/s ↑ | 7029 (6435–7651) | 8220 (7120–8620) | 8521 (7607–11443) | 7417 (6629–8629) | 18728 (18412–18964) |
| TCP download, 8 streams (SS2022), Mbit/s ↑ | 9679 (7257–9971) | 8008 (7304–10588) | 9357 (7565–12379) | 9639 (7743–12117) | 29103 (27747–29419) |
| TCP download, 8 streams, share of direct, % ↑ | 34.0 (24.7–34.4) | 28.7 (24.8–37.1) | 33.7 (25.8–43.4) | 32.8 (26.4–41.6) | |
| Peak memory during 8-stream download, MB ↓ | 59.4 (58.8–60.3) | 61.3 (60.1–63.0) | 23.4 (22.6–23.6) | 60.2 (59.5–60.5) | |
| UDP download, offered 1 Gbit/s (SS2022), Mbit/s ↑ | 526 (469–559) | 361 (333–471) | 495 (475–562) | 549 (465–594) | 999 (995–999) |
| UDP download, share of direct, % ↑ | 52.7 (47.0–56.2) | 36.1 (33.4–47.2) | 49.6 (47.6–56.5) | 55.1 (46.6–59.4) | |
| UDP download loss, % ↓ | 47.4 (44.0–53.1) | 63.9 (52.8–66.6) | 50.5 (43.8–52.5) | 45.1 (40.6–53.5) | 0.14 (0.07–0.46) |
| CPU at 200 Mbit/s download (100 = one CPU), % ↓ | 3.82 (3.61–4.09) | 5.36 (5.09–6.27) | 2.36 (2.09–2.46) | 3.54 (2.91–3.82) | |
| HTTP request on a new connection, p50 (small), ms ↓ | 2.26 (2.15–2.37) | 1.05 (0.79–1.08) | 0.82 (0.76–0.92) | 2.13 (1.80–2.36) | 0.10 (0.09–0.12) |
| HTTP request on a new connection, p99 (small), ms ↓ | 5.30 (4.89–5.52) | 4.47 (3.85–5.58) | 4.08 (3.71–5.08) | 4.56 (4.46–6.74) | 0.22 (0.17–0.29) |
| Added latency vs direct, p50, ms ↓ | 2.17 (2.04–2.26) | 0.94 (0.71–0.98) | 0.70 (0.68–0.82) | 2.05 (1.69–2.27) | |
| Added latency vs direct, p99, ms ↓ | 5.01 (4.67–5.35) | 4.25 (3.68–5.38) | 3.88 (3.48–4.86) | 4.34 (4.29–6.54) | |
| HTTP request, p50 (large profile), ms ↓ | 5.94 (4.87–6.31) | 4.71 (4.13–5.79) | 1.96 (1.83–1.99) | 6.06 (4.58–6.36) | |
| HTTP request, p99 (large profile), ms ↓ | 9.92 (7.69–11.5) | 7.56 (6.19–8.03) | 5.05 (4.51–5.68) | 10.2 (7.92–12.5) | |
| Large minus small profile, p50, ms ↓ | 3.68 (2.50–4.04) | 3.92 (3.17–4.74) | 1.08 (1.01–1.17) | 3.70 (2.77–4.17) | |
| Large minus small profile, p99, ms ↓ | 4.40 (2.80–6.06) | 3.28 (1.72–4.11) | 0.59 (-0.00–1.98) | 5.70 (3.35–6.61) | |
| New connections per second, an HTTP request each (16 at a time), conn/s ↑ | 2192 (1989–2327) | 3267 (3062–4304) | 3380 (3287–3984) | 2074 (1333–2823) | 20966 (19878–21648) |
| New connections per second, share of direct, % ↑ | 10.5 (9.94–11.1) | 16.4 (14.1–21.4) | 17.0 (15.2–18.6) | 10.3 (6.16–13.2) | |
| Server speaks first (SSH-like): connect to greeting, p50, ms ↓ | 304 (304–304) | 0.52 (0.39–0.67) | 202 (202–202) | 304 (303–304) | 0.05 (0.04–0.06) |
| Rule change until it applies, small profile, ms ↓ | 49.0 (45.3–54.3) | 12.9 (12.6–13.6) | 13.0 (12.7–13.8) | 31.9 (24.6–39.9) | |
| Rule change until it applies, large profile, ms ↓ | 5920 (5652–6618) | 127 (97.9–146) | 114 (102–131) | 3734 (3331–4150) | |
| VLESS+REALITY TCP download, 1 stream, Mbit/s ↑ | 6942 (6229–7293) | 7011 (6552–9472) | 6856 (6460–8421) | 6820 (6532–9895) | |
| VLESS+REALITY TCP download, 8 streams, Mbit/s ↑ | 7535 (6706–8520) | 7867 (5771–9579) | 6424 (5907–7290) | 7868 (6333–9124) | |
| VLESS+REALITY CPU at 200 Mbit/s, % ↓ | 4.73 (4.46–5.09) | 4.46 (3.73–4.54) | 2.82 (2.64–3.06) | 4.54 (4.02–4.91) | |
| VLESS+REALITY HTTP request, p50, ms ↓ | 4.76 (4.46–5.14) | 3.45 (2.50–3.65) | 2.42 (2.00–2.54) | 5.00 (3.54–5.44) | |
| VLESS+REALITY HTTP request, p99, ms ↓ | 8.54 (7.98–9.70) | 6.70 (6.06–7.63) | 6.59 (5.94–7.89) | 9.59 (7.43–13.5) | |
| Memory, peak with 1000 open connections, MB ↓ | 95.7 (95.5–97.5) | 84.9 (84.5–85.6) | 35.3 (34.8–35.7) | 95.7 (94.9–97.3) | |
| Memory, end of the 5-minute load, MB ↓ | 90.8 (90.3–91.7) | 84.9 (84.5–85.6) | 35.3 (34.8–35.7) | 91.1 (89.8–91.9) | |
| Memory, 10 minutes after the load, MB ↓ | 73.8 (73.2–75.4) | 41.5 (41.2–41.7) | 35.3 (34.8–35.7) | 60.3 (60.2–60.8) | |
| Failed exchanges under load ↓ | 0.00 (0.00–0.00) | 0.00 (0.00–0.00) | 0.00 (0.00–0.00) | 0.00 (0.00–0.00) | |
| TUN: idle memory, MB ↓ | 96.4 (95.6–97.1) | 40.3 (40.3–40.8) | 23.5 (22.9–23.9) | 56.6 (55.7–56.8) | |
| TUN: TCP download, 1 stream, Mbit/s ↑ | 7635 (6738–11410) | 4814 (4053–5320) | 8342 (7615–11068) | 7621 (6751–8481) | |
| TUN: TCP download, 8 streams, Mbit/s ↑ | 8022 (7420–11036) | 4000 (3627–4263) | 8082 (7895–11064) | 9255 (8157–9608) | |
| TUN: peak memory during 8-stream download, MB ↓ | 107 (106–108) | 61.4 (59.9–63.3) | 33.4 (32.1–36.7) | 62.9 (62.3–63.7) | |
| TUN: UDP download, offered 1 Gbit/s, Mbit/s ↑ | 524 (488–618) | 484 (442–540) | 482 (450–594) | 535 (492–589) | |
| TUN: UDP download loss, % ↓ | 47.6 (38.2–51.1) | 51.5 (46.0–55.8) | 51.8 (40.6–55.0) | 46.6 (41.1–50.8) | |
| TUN: CPU at 200 Mbit/s, % ↓ | 6.36 (4.54–8.36) | 8.82 (8.18–9.64) | 3.36 (3.00–3.64) | 5.64 (5.64–6.00) | |
| TUN: HTTP request, p50, ms ↓ | 2.07 (1.64–2.26) | 0.93 (0.83–0.99) | 0.85 (0.68–0.92) | 2.11 (1.48–2.21) | |
| TUN: HTTP request, p99, ms ↓ | 4.67 (4.18–5.64) | 5.00 (3.75–5.23) | 4.31 (3.53–4.85) | 5.39 (5.04–6.25) | |
| TUN: server speaks first, connect to greeting, p50, ms ↓ | 304 (303–305) | 0.70 (0.47–0.81) | 202 (201–202) | 304 (304–304) | |

↓ lower is better, ↑ higher is better.

## Limits

- One machine and loopback-speed links: these numbers compare cores with each other on the same machine, not what a user sees over the internet, where the link is the limit.
- The upstream server and the origin share one CPU, so at the top of the throughput tests the server may be what limits, the same for every core.
- iperf3's UDP and TCP go through the driver's SOCKS forwarder, which costs the same in every column but takes CPU from the load side.
- The large profile's rules are inline; profiles that keep their rules in rule sets or providers are not measured.
- Only Linux and x86_64 (cores.json pins those builds). macOS, Windows and the phones are not measured here; for the desktop apps, `bench profile` gives the same profile to measure them by hand ([below](#desktop-apps-macos-windows)).

## Desktop apps (macOS, Windows)

The measuring itself runs only on Linux. To compare the desktop apps by hand on a Mac or a Windows PC, give every app the same profile: `bench profile` writes the benchmark's Clash profile (the same nodes, groups and 30,001 rules, generated the same way) pointed at a real server, and runs on every platform.

1. Run a server the test machine can reach: any Shadowsocks 2022 server with the method `2022-blake3-aes-128-gcm` and, for the VLESS half of the large profile, a VLESS + REALITY (Vision) server.
2. Put the secrets in the environment, or in a `KEY=VALUE` file passed with `--secrets`. They are never taken from flags (other users can read those in the process list) and never printed:

   ```bash
   export BENCH_SS_KEY=...              # the server's key, base64 of 16 bytes
   export BENCH_VLESS_UUID=...          # with --vless-server
   export BENCH_REALITY_PUBLIC_KEY=...  # with --vless-server
   export BENCH_REALITY_SHORT_ID=...    # with --vless-server
   ```

3. Write the profiles:

   ```bash
   go run ./scripts/bench profile --size small --server ss.example:8388 --out bench-small.yaml
   go run ./scripts/bench profile --size large --server ss.example:8388 \
     --vless-server vless.example:8443 --reality-sni www.example.com --out bench-large.yaml
   ```

   `--proto vless` makes the node in use the VLESS one, and `--tun` turns TUN on in the profile. Without `--vless-server` the large profile's 200 nodes are all Shadowsocks. The file holds the secrets and is written with mode 0600; do not commit or share it.

4. Import that one file into every app: in Linker with `linker profile import-clash --file bench-large.yaml` (or the app's Clash import), and in mihomo-based clients and Concord (FlClash) as a local profile. The profile's mixed port is 17890 on 127.0.0.1; Linker keeps its own listen address on import, so point the load at each app's own port.

On Windows, `go run ./scripts/bench` needs Go; or build it once with `go build -o bench.exe ./scripts/bench`. `bench rules` prints the large profile's rules on every platform too.

## Weekly check

[.github/workflows/bench.yml](../.github/workflows/bench.yml) runs `make bench QUICK=1` with `CLIENTS=linker` and 5 rounds every Monday, and whenever a pull request changes the benchmark. It then runs

```bash
go run ./scripts/bench compare --baseline scripts/bench/baseline.json --result results.json
```

which fails when a gated number's median is more than 15% worse than the baseline's, and also worse by more than that number's floor (so a few hundredths of a millisecond on a shared runner do not fail it), or when a test failed. The gated numbers, with their floors, are marked `gate` in `metrics` in [report.go](../scripts/bench/report.go): cold start, idle memory, throughput as a share of direct, peak memory, CPU at 200 Mbit/s, added p50 latency, new connections as a share of direct, the server-speaks-first time, and reload time.

GitHub's hosted runners are not all the same machine, and the numbers differ more between them than between two runs of the same Linker. On the same code, an Intel Xeon 8370C runner measured 2.5 ms added latency and 69% of direct UDP, and an AMD EPYC 7763 runner measured 4.3 ms and 23%. So `scripts/bench/baseline.json` holds one baseline per kind of machine (CPU model and number of CPUs), and a run is compared only with the baseline of its own kind. On a kind with no baseline it compares nothing and says so in the job summary.

Each baseline is the `results.json` of a run on GitHub's runners (the artifact `bench-results`), not of a developer's machine. To add one for a new kind of runner, or to replace one after a change that moves the numbers on purpose, run the workflow by hand, download its `results.json`, and run

```bash
go run ./scripts/bench compare --update --result results.json
```

which stores it under its kind of machine (Linker's column and the direct reference, without the raw request times). Then commit `scripts/bench/baseline.json`.
