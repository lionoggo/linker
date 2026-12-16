"""Prepare isolated fixtures and run a bounded, reversible Preview TUN trial."""
import argparse
import base64
import copy
import hashlib
import http.client
import ipaddress
import json
import os
import pathlib
import signal
import socket
import struct
import subprocess
import sys
import tempfile
import time
import urllib.request
import dnswire

REPO = pathlib.Path(__file__).resolve().parents[1]
CLI = str(REPO / "bin/Linker Preview.app/Contents/Resources/linker")
FRONT = pathlib.Path("/tmp/linker-ts-smoke.OdUhq7")
STATE = FRONT / "acceptance-state.json"
MIGRATION = REPO.parent / "flclash-claude-migration"
sys.path.insert(0, str(MIGRATION / "scripts"))
from app_api import call
from tailscale_dns import reconcile_runtime


def save(path, data):
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n")
    path.chmod(0o600)


def cli(home, *args, timeout=25):
    result = subprocess.run([CLI, "--home", str(home), *args],
                            capture_output=True, timeout=timeout)
    if result.returncode not in (0, 10):
        # Configuration output can contain credentials; never expose it here.
        raise RuntimeError("Preview operation failed: " + " ".join(args[:2]))
    return json.loads(result.stdout)


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def stop_children(children):
    for child in reversed(children):
        if child.poll() is None:
            child.terminate()
        try:
            child.wait(timeout=5)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait(timeout=5)


def gateway_health():
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open("http://127.0.0.1:2334/__proxy_health__", timeout=3) as r:
        return json.load(r)


def check_helper_types():
    config = {"dns": {"servers": [{"type": "linker-tailscale-dns",
                                  "tag": "ts", "server": "100.100.100.100",
                                  "network": "udp"}], "final": "ts"},
              "outbounds": [{"type": "linker-tailscale-direct", "tag": "ts-direct"}],
              "route": {"final": "ts-direct"}}
    conn = http.client.HTTPConnection("helper", timeout=5)
    conn.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    conn.sock.settimeout(5)
    conn.sock.connect("/var/run/dev.linker.helper.preview.sock")
    try:
        payload = json.dumps({"Config": base64.b64encode(json.dumps(config).encode()).decode()})
        conn.request("POST", "/check", payload, {"Content-Type": "application/json"})
        response = conn.getresponse()
        response.read()
        if response.status != 200:
            raise RuntimeError("Preview Helper does not accept the repaired transport/outbound")
    finally:
        conn.close()


def prepare():
    if STATE.exists():
        raise RuntimeError("A fixture already exists; inspect it before preparing again")
    if cli(FRONT, "status")["running"]:
        raise RuntimeError("Stop the isolated Preview core before preparing")
    exported = json.loads(subprocess.check_output(
        ["linker", "profile", "get", "--secrets"]))
    current = json.loads(subprocess.check_output(
        ["ruby", "-ryaml", "-rjson", "-e", "puts JSON.generate(YAML.load(STDIN.read))"],
        input=exported["yaml"].encode()))
    nodes = [n for n in current["proxies"] if n.get("name") in ("Trojan", "Hysteria2")]
    if len(nodes) != 2:
        raise RuntimeError("Expected fixed self-hosted nodes were not found")
    peers = json.loads(subprocess.check_output(["tailscale", "status", "--json"]))
    if peers.get("BackendState") != "Running":
        raise RuntimeError("External Tailscale is not connected")
    peer = next(p for p in peers["Peer"].values()
                if p.get("Online") and p.get("PeerAPIURL") and
                any(url.startswith("http://100.") for url in p["PeerAPIURL"]))
    peer_url = next(url for url in peer["PeerAPIURL"] if url.startswith("http://100."))
    self_name = peers["Self"]["DNSName"].rstrip(".")
    suffix = self_name.split(".", 1)[1]
    run = pathlib.Path(tempfile.mkdtemp(prefix="linker-ts-trial-"))
    run.chmod(0o700)
    bp, ap, dp = free_port(), free_port(), free_port()
    home = run / "fixed-backend"
    pinned = {"name": "自建代理", "type": "fallback",
              "proxies": ["Trojan", "Hysteria2"],
              "url": "https://1.1.1.1/cdn-cgi/trace", "interval": "24h"}
    backend = {"mode": "rule", "listen": f"127.0.0.1:{bp}",
               "dns": {"direct": ["udp://127.0.0.1:1"]}, "proxies": nodes,
               "groups": [pinned], "rules": ["MATCH,自建代理"]}
    save(home / "profile.yaml", backend)
    children = []
    try:
        with (run / "backend.log").open("wb") as log:
            child = subprocess.Popen([CLI, "--home", str(home), "daemon", "run",
                                      "--addr", f"127.0.0.1:{ap}"],
                                     stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
        children.append(child)
        for _ in range(60):
            if child.poll() is not None:
                raise RuntimeError("Isolated backend exited")
            if (home / "daemon.json").exists():
                break
            time.sleep(.1)
        else:
            raise RuntimeError("Isolated backend did not become ready")
        cli(home, "core", "start")
        sandbox = ('(version 1)(allow default)(deny network-outbound)'
                   '(deny mach-lookup (global-name "com.apple.mDNSResponder"))'
                   f'(allow network-outbound (remote tcp "localhost:{bp}"))'
                   '(allow network-outbound (remote udp "localhost:*"))')
        with (run / "dns.log").open("wb") as dns_log:
            dns_child = subprocess.Popen(
                ["/usr/bin/sandbox-exec", "-p", sandbox, sys.executable, "-B",
                 str(REPO.parent / "linker-flclash-setup/dns_bridge.py"),
                 "--port", str(dp), "--backend-port", str(bp)],
                stdout=dns_log, stderr=subprocess.STDOUT, start_new_session=True)
        children.append(dns_child)
        policy = [{"match": suffix, "server": "udp://100.100.100.100"}]
        policy += [p for p in current["dns"].get("policy", [])
                   if p["server"] in ("10.1.0.2", "10.2.0.2")]
        candidate = {
            "mode": "rule", "listen": "127.0.0.1:19090",
            "browser_listen": "127.0.0.1:19091",
            "tun_preserve_tailscale": True, "fake_ip": False,
            "dns": {"direct": [f"udp://127.0.0.1:{dp}"], "policy": policy},
            "proxies": nodes, "groups": [copy.deepcopy(pinned),
                {"name": "Claude", "type": "select", "proxies": ["自建代理", "REJECT"]}],
            "rules": [f"DOMAIN-SUFFIX,{suffix},DIRECT",
                      "IP-CIDR,100.64.0.0/10,DIRECT,no-resolve",
                      "IP-CIDR,fd7a:115c:a1e0::/48,DIRECT,no-resolve",
                      "DOMAIN-SUFFIX,byted.org,DIRECT",
                      "DOMAIN-SUFFIX,bytedance.net,DIRECT",
                      "DOMAIN-SUFFIX,claude.ai,Claude",
                      "DOMAIN-SUFFIX,anthropic.com,Claude",
                      "DOMAIN,api.ipify.org,Claude",
                      "MATCH,REJECT"]}
        save(run / "candidate.yaml", candidate)
        save(STATE, {"run": str(run), "backend_home": str(home),
                    "backend_pid": child.pid, "dns_pid": dns_child.pid,
                    "dns_port": dp, "binary_sha256": hashlib.sha256(pathlib.Path(CLI).read_bytes()).hexdigest(),
                    "self_name": self_name, "peer_name": peer["DNSName"].rstrip("."),
                    "peer_url": peer_url, "fixed_server": nodes[0].get("server"),
                    "gateway_revision": gateway_health()["revision"]})
    except Exception:
        stop_children(children)
        raise
    print(json.dumps({"prepared": True, "state": str(STATE), "run": str(run)}))


def curl_probe(url, proxy=True, headers=()):
    args = ["/usr/bin/curl", "--max-time", "10", "-sS", "-o", "/dev/null",
            "-w", "%{http_code}", "--noproxy", "" if proxy else "*"]
    if proxy:
        args += ["--proxy", "http://127.0.0.1:19090"]
    for header in headers:
        args += ["-H", header]
    r = subprocess.run(args + [url], capture_output=True, timeout=12)
    return {"url": url, "exit": r.returncode, "http": r.stdout.decode().strip()}


def query_tun_dns(name, kind="A"):
    """Probe the Helper wire listener and retry truncated responses over TCP."""
    kind_number = {"A": 1, "AAAA": 28}[kind]
    message_id = int.from_bytes(os.urandom(2), "big")
    question = b"".join(bytes([len(label)]) + label.encode("ascii")
                        for label in name.rstrip(".").split(".")) + b"\0"
    packet = struct.pack("!6H", message_id, 0x100, 1, 0, 0, 0)
    packet += question + struct.pack("!2H", kind_number, 1)
    query = dnswire.parse_query(packet)
    result = {"name": name, "type": kind, "transport": "helper-loopback-udp", "message_id": message_id}
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.settimeout(12)
            sock.connect(("127.0.0.1", 53))
            sock.send(packet)
            response = sock.recv(65536)
        parsed = dnswire.validate_response(query, response)
        if parsed.flags & 0x0200:
            deadline = time.monotonic() + 12
            with socket.create_connection(("127.0.0.1", 53), timeout=12) as sock:
                def exact(size):
                    data = bytearray()
                    while len(data) < size:
                        remaining = deadline - time.monotonic()
                        if remaining <= 0:
                            raise TimeoutError("DNS TCP deadline exceeded")
                        sock.settimeout(remaining)
                        chunk = sock.recv(size - len(data))
                        if not chunk:
                            raise ValueError("incomplete TCP DNS reply")
                        data.extend(chunk)
                    return bytes(data)
                sock.sendall(struct.pack("!H", len(packet)) + packet)
                size = struct.unpack("!H", exact(2))[0]
                parsed = dnswire.validate_response(query, exact(size))
            if parsed.flags & 0x0200:
                raise ValueError("TCP DNS reply is truncated")
            result["transport"] = "helper-loopback-tcp"
        answers = []
        for rr in parsed.answers:
            if rr.rtype == 1 and len(rr.data) == 4:
                answers.append({"type": "A", "data": socket.inet_ntop(socket.AF_INET, rr.data), "ttl": rr.ttl})
            elif rr.rtype == 28 and len(rr.data) == 16:
                answers.append({"type": "AAAA", "data": socket.inet_ntop(socket.AF_INET6, rr.data), "ttl": rr.ttl})
        result.update(live=True, rcode={0: "NOERROR", 2: "SERVFAIL", 3: "NXDOMAIN", 5: "REFUSED"}.get(parsed.flags & 15, str(parsed.flags & 15)),
                      answers=answers, answer_count=len(parsed.answers))
    except (OSError, ValueError, IndexError, struct.error) as error:
        result.update(live=False, live_error=type(error).__name__)
    return result


def preflight():
    state = json.loads(STATE.read_text())
    run = pathlib.Path(state["run"])
    candidate = json.loads((run / "candidate.yaml").read_text())
    candidate["rules"].insert(-1, "IP-CIDR,2606:4700:4700::1111/128,Claude,no-resolve")
    save(run / "candidate-ipv6.yaml", candidate)
    cli(FRONT, "profile", "set", "--file", str(run / "candidate-ipv6.yaml"), "--dry-run")
    if cli(FRONT, "status")["running"]:
        raise RuntimeError("Stop the isolated Preview core before preflight")
    before = cli(FRONT, "profile", "get", "--secrets")["yaml"]
    backup = run / "preflight-before.yaml"
    backup.write_text(before)
    backup.chmod(0o600)
    report = {"tests": [], "restored": False}
    try:
        cli(FRONT, "profile", "set", "--file", str(run / "candidate-ipv6.yaml"))
        cli(FRONT, "core", "start")
        for name in [state["peer_name"], "claude.ai", "api.anthropic.com",
                     "bnpm.byted.org", "aidp.bytedance.net"]:
            result = cli(FRONT, "dns", "query", "--name", name)
            report["tests"].append({"dns": result})
            if not result.get("live") or result.get("rcode") != "NOERROR":
                raise RuntimeError("Preflight DNS failed for " + name)
        for url in ("https://claude.ai/", "https://api.anthropic.com/"):
            result = curl_probe(url)
            report["tests"].append(result)
            if result["exit"] or result["http"] == "000":
                raise RuntimeError("Preflight Claude TLS failed")
        result = curl_probe(state["peer_url"] + "/")
        report["tests"].append(result)
        if result["http"] != "200":
            raise RuntimeError("Preflight peer service failed")
        report["passed"] = True
    except Exception as e:
        report["error"] = str(e)
    finally:
        for args in (("core", "stop"), ("profile", "set", "--file", str(backup))):
            try:
                cli(FRONT, *args)
            except Exception:
                report.setdefault("restore_errors", []).append("Preview " + " ".join(args[:2]))
        report["restored"] = not report.get("restore_errors")
        save(run / "preflight-report.json", report)
    print(json.dumps({k: report.get(k) for k in ("passed", "restored", "error")}))
    return 0 if report.get("passed") and report["restored"] else 1


def restore_trial(state, backup, original_tun, guard_path, guard_before, guard_test,
                  report, tailscale_paused):
    """Restore every required component before re-enabling the old guard."""
    report["restored"] = False
    if tailscale_paused:
        try:
            restored = subprocess.run(["tailscale", "up"], capture_output=True, timeout=5)
            if restored.returncode:
                raise RuntimeError("Tailscale restart failed")
        except Exception:
            report.setdefault("restore_errors", []).append("External Tailscale restart")
    try:
        cli(state["backend_home"], "core", "start")
    except Exception:
        report.setdefault("restore_errors", []).append("Isolated DNS backend restart")
    for args in (("core", "stop"), ("tun", "off"),
                 ("profile", "set", "--file", str(backup))):
        try:
            cli(FRONT, *args)
        except Exception:
            report.setdefault("restore_errors", []).append("Preview " + " ".join(args[:2]))
    try:
        subprocess.run(["/usr/bin/open", "-g", "/Applications/FlClash.app"],
                       capture_output=True, timeout=5, check=True)
    except Exception:
        report.setdefault("restore_errors", []).append("FlClash startup")
    runtime_restored = False
    for _ in range(60):
        try:
            cfg = call("GET", "/configs")
            enabled = cfg.get("tun", {}).get("enable")
            if type(enabled) is bool and enabled == original_tun:
                reconciled = reconcile_runtime(interrupt_claude=False)
                if isinstance(reconciled, dict) and reconciled.get("status") in ("current", "reloaded"):
                    runtime_restored = True
                    break
        except Exception:
            pass
        time.sleep(.25)
    if not runtime_restored:
        report.setdefault("restore_errors", []).append("FlClash runtime recovery")
    if runtime_restored and not report.get("restore_errors"):
        try:
            if guard_path.read_bytes() != guard_test:
                raise RuntimeError("Guard changed during recovery")
            guard_path.write_bytes(guard_before)
        except Exception:
            report.setdefault("restore_errors", []).append("Guard requires inspection")
    report["restored"] = runtime_restored and not report.get("restore_errors")


def trial(capture):
    state = json.loads(STATE.read_text())
    capture = pathlib.Path(capture)
    if not (capture / "headers.pcapng").exists() or not (capture / "pid").exists():
        raise RuntimeError("A verified capture is required before switching TUN")
    if not (capture / "root-stop-request").exists() or not (capture / "root-stop-result").exists():
        raise RuntimeError("The root capture coordinator is required for the root-owned FlClash core")
    try:
        os.kill(int((capture / "pid").read_text()), 0)
    except PermissionError:
        # EPERM means the root-owned capture process exists; the owner user
        # must not need signal privileges merely to check its liveness.
        pass
    if hashlib.sha256(pathlib.Path(CLI).read_bytes()).hexdigest() != state["binary_sha256"]:
        raise RuntimeError("Preview binary changed after fixture preparation")
    installed = pathlib.Path("/Library/PrivilegedHelperTools/dev.linker.helper.preview")
    try:
        if hashlib.sha256(installed.read_bytes()).hexdigest() != state["binary_sha256"]:
            raise RuntimeError("Preview Helper does not match the tested binary")
    except PermissionError:
        # The root capture script pins and installs the source hash. Verify
        # capabilities through the owner-authenticated, non-starting endpoint
        # when the root-owned helper is intentionally unreadable.
        check_helper_types()
        receipt = capture / "helper.json"
        if receipt.exists():
            proof = json.loads(receipt.read_text())
            if (proof.get("helper_sha256") != state["binary_sha256"] or
                    proof.get("source_sha256") != state["binary_sha256"]):
                raise RuntimeError("Root capture receipt has a different Helper hash")
    if gateway_health()["active_connections"]:
        raise RuntimeError("Claude gateway has active connections; no network change was made")
    run = pathlib.Path(state["run"])
    before = cli(FRONT, "profile", "get", "--secrets")["yaml"]
    backup = run / "preview-before.yaml"
    backup.write_text(before)
    backup.chmod(0o600)
    candidate = json.loads((run / "candidate.yaml").read_text())
    candidate["rules"].insert(-1, "IP-CIDR,2606:4700:4700::1111/128,Claude,no-resolve")
    save(run / "candidate-ipv6.yaml", candidate)
    cli(FRONT, "profile", "set", "--file", str(run / "candidate-ipv6.yaml"), "--dry-run")
    original_config = call("GET", "/configs")
    original_tun = bool(original_config.get("tun", {}).get("enable"))
    guard_path = MIGRATION / ".private/live-switch.json"
    guard_before = guard_path.read_bytes()
    guard = json.loads(guard_before)
    guard["monitor_disabled"] = True
    guard_test = json.dumps(guard, ensure_ascii=False, indent=2).encode() + b"\n"
    report = {"start": time.time(), "tests": [], "restored": False, "capture": str(capture)}
    tailscale_paused = False
    def interrupt(signum, _frame):
        raise RuntimeError("Bounded trial interrupted by signal " + str(signum))
    old_handlers = {sig: signal.signal(sig, interrupt)
                    for sig in (signal.SIGALRM, signal.SIGTERM, signal.SIGINT)}
    signal.alarm(90)
    try:
        guard_path.write_bytes(guard_test)
        time.sleep(.5)
        if gateway_health()["active_connections"]:
            raise RuntimeError("A Claude connection started before switching")
        rows = subprocess.check_output(["ps", "-axo", "pid=,comm="]).decode().splitlines()
        for row in rows:
            parts = row.strip().split(None, 1)
            if len(parts) == 2 and parts[1] == "/Applications/FlClash.app/Contents/MacOS/FlClash":
                try:
                    os.kill(int(parts[0]), signal.SIGTERM)
                except ProcessLookupError:
                    pass
        (capture / "root-stop-request").write_text("stop\n")
        for _ in range(50):
            ack = (capture / "root-stop-result").read_text().strip()
            if ack:
                if ack != "stopped":
                    raise RuntimeError("The root coordinator could not stop the FlClash core")
                break
            time.sleep(.1)
        else:
            raise RuntimeError("The root coordinator did not acknowledge the FlClash core stop")
        time.sleep(1)
        cli(FRONT, "profile", "set", "--file", str(run / "candidate-ipv6.yaml"))
        cli(FRONT, "tun", "on")
        cli(FRONT, "core", "start", timeout=40)
        helper = cli(FRONT, "helper", "status", "--label", "dev.linker.helper.preview")
        if not helper.get("core_running"):
            raise RuntimeError("Preview Helper core did not start")
        report["helper_running"] = True
        for name in [state["self_name"], state["peer_name"], "claude.ai",
                     "api.anthropic.com", "bnpm.byted.org", "aidp.bytedance.net"]:
            for kind in ("A", "AAAA"):
                result = query_tun_dns(name, kind)
                report["tests"].append({"dns": result})
                if not result.get("live") or result.get("rcode") != "NOERROR":
                    raise RuntimeError("DNS failed for " + name + " " + kind)
        report["tests"].append(curl_probe(state["peer_url"] + "/"))
        peer_authority = state["peer_url"].split("://", 1)[1]
        peer_port = peer_authority.rsplit(":", 1)[1]
        report["tests"].append(curl_probe(
            "http://" + state["peer_name"] + ":" + peer_port + "/",
            headers=("Host: " + peer_authority,)))
        if any(t.get("http") != "200" for t in report["tests"] if "url" in t):
            raise RuntimeError("Tailnet service access failed")
        for url in ("https://claude.ai/", "https://api.anthropic.com/"):
            result = curl_probe(url)
            report["tests"].append(result)
            if result["exit"] or result["http"] == "000":
                raise RuntimeError("Independent Claude TLS probe failed")
        r = subprocess.run(["/usr/bin/curl", "--noproxy", "", "--proxy",
                            "http://127.0.0.1:19090", "--max-time", "10", "-fsS",
                            "https://api.ipify.org"], capture_output=True, timeout=12)
        report["egress_matches_fixed_server"] = (
            r.returncode == 0 and r.stdout.decode().strip() == state["fixed_server"])
        if not report["egress_matches_fixed_server"]:
            raise RuntimeError("Public egress did not match the fixed self-hosted server")
        tail_status = json.loads(subprocess.check_output(["tailscale", "status", "--json"]))
        peer = next(p for p in tail_status["Peer"].values()
                    if p.get("DNSName", "").rstrip(".") == state["peer_name"])
        peer_v6 = next(url for url in peer.get("PeerAPIURL", [])
                       if url.startswith("http://[fd7a:115c:a1e0:"))
        result = curl_probe(peer_v6 + "/")
        report["tests"].append(result)
        report["tailnet_ipv6_service"] = result["exit"] == 0 and result["http"] == "200"
        ipv6_url = "https://[2606:4700:4700::1111]/cdn-cgi/trace"
        baseline_port = cli(state["backend_home"], "status")["listen"].rsplit(":", 1)[1]
        ipv6_exits = []
        for port in (baseline_port, "19090"):
            result = subprocess.run(["/usr/bin/curl", "--noproxy", "", "--proxy",
                                     "http://127.0.0.1:" + port, "--max-time", "8",
                                     "-fsS", ipv6_url], capture_output=True, timeout=10)
            trace = dict(line.split("=", 1) for line in result.stdout.decode().splitlines()
                         if "=" in line)
            address = trace.get("ip")
            if result.returncode or not address or ipaddress.ip_address(address).version != 6:
                raise RuntimeError("IPv6 fixed-proxy trace failed")
            ipv6_exits.append(address)
        report["ipv6_target"] = "2606:4700:4700::1111"
        report["ipv6_matches_fixed_backend"] = ipv6_exits[0] == ipv6_exits[1]
        if not report["tailnet_ipv6_service"] or not report["ipv6_matches_fixed_backend"]:
            raise RuntimeError("IPv6 tailnet/proxy acceptance failed")
        # Exercise disconnection only inside the empty-Claude maintenance window.
        tailscale_paused = True
        subprocess.run(["tailscale", "down"], check=True, capture_output=True, timeout=5)
        result = query_tun_dns(state["peer_name"])
        report["tailscale_down_dns_rejected"] = (
            not result.get("live") or result.get("rcode") in ("SERVFAIL", "REFUSED"))
        result = curl_probe(state["peer_url"] + "/")
        report["tailscale_down_data_rejected"] = (
            result["exit"] != 0 or result["http"] in ("000", "502", "503"))
        result = curl_probe("https://claude.ai/")
        report["public_tls_while_tailscale_down"] = result["exit"] == 0 and result["http"] != "000"
        subprocess.run(["tailscale", "up"], check=True, capture_output=True, timeout=5)
        tailscale_paused = False
        result = query_tun_dns(state["peer_name"])
        report["tailscale_reconnected_dns"] = result.get("live") and result.get("rcode") == "NOERROR"
        if not all(report.get(k) for k in (
                "tailscale_down_dns_rejected", "tailscale_down_data_rejected",
                "public_tls_while_tailscale_down", "tailscale_reconnected_dns")):
            raise RuntimeError("Tailscale failure/reconnect isolation failed")
        cli(FRONT, "group", "select", "--group", "Claude", "--member", "REJECT")
        result = curl_probe("https://claude.ai/")
        report["claude_reject_has_no_direct_fallback"] = result["exit"] != 0
        cli(FRONT, "group", "select", "--group", "Claude", "--member", "自建代理")
        if not report["claude_reject_has_no_direct_fallback"]:
            raise RuntimeError("Rejected Claude policy still established TLS")
        # The bridge cannot fall back to system DNS; stop its backend and query
        # an official domain not previously looked up in this candidate.
        cli(state["backend_home"], "core", "stop")
        result = query_tun_dns("console.anthropic.com")
        report["encrypted_dns_backend_failure_rejected"] = (
            not result.get("live") or result.get("rcode") in ("SERVFAIL", "REFUSED"))
        cli(state["backend_home"], "core", "start")
        if not report["encrypted_dns_backend_failure_rejected"]:
            raise RuntimeError("DNS backend failure did not reject the uncached query")
        report["trial_passed"] = True
    except Exception as e:
        report["error"] = str(e)
    finally:
        signal.alarm(0)
        for sig in old_handlers:
            signal.signal(sig, signal.SIG_IGN)
        restore_trial(state, backup, original_tun, guard_path, guard_before, guard_test,
                      report, tailscale_paused)
        report["end"] = time.time()
        save(run / "trial-report.json", report)
        for sig, handler in old_handlers.items():
            signal.signal(sig, handler)
    print(json.dumps({k: report.get(k) for k in
                      ("trial_passed", "restored", "error", "restore_errors")}))
    print("Private report: " + str(run / "trial-report.json"))
    return 0 if report.get("trial_passed") and report["restored"] else 1


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=("prepare", "preflight", "trial"))
    parser.add_argument("--capture")
    args = parser.parse_args()
    if args.action == "prepare":
        prepare()
    elif args.action == "preflight":
        raise SystemExit(preflight())
    else:
        if not args.capture:
            parser.error("--capture is required for a trial")
        raise SystemExit(trial(args.capture))
