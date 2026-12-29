# Enhanced mode end to end (Linux)

`run.sh` tests enhanced mode for real: a TUN interface, the Linker Helper,
the daemon and Fake IP DNS. It runs inside a private network namespace
(`unshare -n`) that has only `lo` and Linker's TUN interface, so it never
changes the host's routes or DNS, and it needs no internet access.

```bash
make tun-e2e                                   # builds bin/linker, then runs it (sudo if not root)
sudo unshare -n sh scripts/tun-e2e/run.sh      # same, with an existing bin/linker
make tun-e2e TUN_E2E_DIR=/tmp/tun-e2e          # keep logs in a known folder
```

It needs Linux, root (for the namespace and `/dev/net/tun`), `curl`,
`python3` and `ip` (iproute2). It refuses to run outside a namespace that has only `lo`.

Environment:

- `LINKER_BIN`: the binary to test (default `bin/linker`).
- `TUN_E2E_DIR`: work and log folder (default: a new `mktemp -d`). It is kept
  after the run; `helper.log`, `daemon.log` and `ss.log` are there.

Output is one `PASS` or `FAIL` line per check and a final
`RESULT pass=N fail=M`. The exit code is 0 when every check passes, 1 when
any fails and 2 when the environment is unsuitable. CI runs it in the
`tun-e2e` job on ubuntu and uploads the logs when it fails.

## Setup

Only loopback and reserved addresses are used: `127.0.0.1` and
`203.0.113.0/24` (TEST-NET-3, routed nowhere).

- A web server on `127.0.0.1:18080`.
- A DNS server on `127.0.0.1:5353` (`dnssrv.py`): `*.real.test` answers
  `127.0.0.1`, other names `10.9.9.9`. It is the profile's direct DNS.
- A second DNS fixture on `127.0.0.1:5354` returns `203.0.113.7`. The
  profile can reach it at `203.0.113.54:5354` only through the test
  Shadowsocks server. It is the named resolver for `bound.test`.
- The "remote server": a second `linker helper run` on its own socket, with a
  Shadowsocks inbound on `127.0.0.1:28388` (`ss-server.json`, started by
  `start_core.py`) whose outbound is pinned to `127.0.0.1`.
- The Linker Helper under test, on a label of its own
  (`dev.linker.helper.e2e<pid>`), and the daemon with a profile whose rules
  send `203.0.113.0/24` and `*.fake.test` through the `SS` node.

## Checks (49)

1. The SS server core starts through its helper.
2. `core start` in normal mode.
3. Normal mode: `203.0.113.5` is unreachable (no TUN).
4. `status` shows the helper ready.
5. `tun on` applies.
6. `status` shows `tun: true`.
7. Enhanced mode: curl to `203.0.113.5` is captured by TUN, goes through SS and gets 200.
8. Fake IP: a name whose real address hits an IP rule keeps its real answer.
9. Fake IP: other names get fake addresses (198.18.0.0/15).
10. Fake IP: DNS through the interface answers a fake address for `*.fake.test`.
11. The fake address maps back to the name: the `DOMAIN-SUFFIX` rule sends it through SS.
12. Connections name the app (curl) in enhanced mode.
13. Request history works in enhanced mode (through the helper).
14. Traffic totals come from the helper.
15. Switching the group to DIRECT in enhanced mode takes effect (DIRECT cannot reach it).
16. Switching back to SS works.
17. IPv6 off (`settings set --no-ipv6`): curl to a public IPv6 address is refused
    as it connects (exit 7), not accepted and then reset (#359).
18. The refusal is listed as a request (`conn.ipv6_off`).
19. IPv6 on again, and traffic is captured as before. (17 to 19 are skipped,
    with a `SKIP` line, on a kernel without IPv6.)
20. With the direct DNS server down, names still get fake addresses.
21. `tun off` applies.
22. After `tun off`, nothing is captured.
23. Normal mode through the proxy port still works.
24. After off, the core stays in the helper (no port handover).
25. `tun on` again from the helper's normal-mode core.
26. `tun off` again.
27. `core stop` and `core start`: the core is back inside Linker and the proxy port works.
28. The event log says the core moved back into Linker.
29. Linux DNS without changing `/etc/resolv.conf`: a local forwarder on
    `127.0.0.1:53` (`dnsfwd.py`, as dnsmasq or unbound would be) gets fake
    addresses, because its own upstream query goes through the interface.
30. Enhanced mode adds its routing rules (`ip rule`)...
31. ...in the helper's own range, not sing-box's defaults (table 2022, rules
    from 9000) that other programs use.
32. `kill -9` of the helper: the TUN interface is gone.
33. Loopback traffic still works.
34. The killed helper's policy rules are still there (the case below).
35. A new helper (systemd restarts it) removes exactly those rules at start.
36. Enhanced mode turns on again through the new helper.
37. After `tun off`, the routing rules are as they were before.
38. The helper refuses a config that names a file outside the owner's home.

Immediately after the Fake IP checks, four additional checks exercise the
named DNS rule. Through the TUN, `www.bound.test` gets the second fixture's
real IP (not Fake IP or the direct fixture's answer); an HTTP request with
that name reaches the web server through `Protected`; selecting `REJECT`
returns DNS `SERVFAIL` and blocks the HTTP request; selecting `SS` recovers both.

Seven more are about rule lists. The profile's list is downloaded and loaded
after `core start`. In enhanced mode, with a slow download through the
interface under way (after check 16), the list changes twice: each
`ruleset update` answers `reload: none`, a new connection is refused and then
works again, and the download is not cut. After check 35, the private copies
(`config-inputs-*`) the killed helper left are gone.

Files: `dnsq.py` (one DNS A query), `dnssrv.py` (the fake DNS server),
`dnsfwd.py` (a local DNS forwarder),
`lo_up.py` (brings `lo` up), `start_core.py` (posts a config to a helper
socket), `ss-server.json`, `bad-path.json`.

## A VPN's routes (`vpn.sh`)

`make tun-e2e` also runs `vpn.sh` (logs in `$TUN_E2E_DIR/vpn`): DIRECT
connections to addresses the system routes through a VPN (#445). Its
namespace plays a laptop with two veth links to two more namespaces: `wan0`
(the default route, to an "isp" with a web server on `198.51.100.7`) and
`vpn0` (`10.8.0.2/24` plus a route `10.16.0.0/16 via 10.8.0.1`, what an
OpenVPN client pushes, to a "corp" with a web server on `10.16.1.2` and a
DNS server on `10.16.1.53` answering `*.corp.test`). The isp does not
forward, so `10.16.1.2` is reachable through `vpn0` only.

In system-proxy mode and in enhanced mode, through the proxy port: DIRECT
to `10.16.1.2`, to a `dns.hosts` name for it, to a `dns.policy` name whose
server is behind the VPN, to a name only the system's hosts file has, and to
`198.51.100.7` by the default route. For the hosts file the script puts a
file of its own over `/etc/hosts`, which needs a mount namespace of its own
(`unshare -n -m`, as `make tun-e2e` runs it; without one those checks are
skipped). In
enhanced mode also an app's own connections, captured by the TUN interface:
to `198.51.100.7` (out `wan0`, no loop) and to `10.16.1.2`. It needs
`unshare` and `nsenter` besides what `run.sh` needs.
