"""Review only the tested window; never print unrelated DNS names or payloads."""
import argparse
import collections
import ipaddress
import json
import pathlib
import re
import subprocess
import urllib.parse
from capture_receipt import verify as verify_capture


def review(path, report, helper_pid, fixed_server):
    counts = collections.Counter()
    interfaces = collections.Counter()
    sample = []
    public_ips = {a["data"] for t in report["tests"] if "dns" in t
                  and t["dns"]["name"] in ("claude.ai", "api.anthropic.com")
                  for a in t["dns"].get("answers", [])}
    if report.get("ipv6_target"):
        public_ips.add(report["ipv6_target"])
    peer_targets = set()
    for test in report["tests"]:
        if "url" not in test:
            continue
        url = urllib.parse.urlsplit(test["url"])
        try:
            ip = ipaddress.ip_address(url.hostname)
        except ValueError:
            continue
        if ip in ipaddress.ip_network("100.64.0.0/10") or ip in ipaddress.ip_network("fd7a:115c:a1e0::/48"):
            peer_targets.add(str(ip) + "." + str(url.port))
    process = subprocess.Popen(
        ["/usr/sbin/tcpdump", "-r", str(path), "-tt", "-n", "-k", "INPD",
         "port 53 or port 443 or net 100.64.0.0/10 or net fd7a:115c:a1e0::/48"],
        stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
    for line in process.stdout:
        try:
            stamp = float(line.split(" ", 1)[0])
        except ValueError:
            continue
        if not report["start"] <= stamp <= report["end"]:
            continue
        counts["window_packets"] += 1
        interface = re.search(r"\(([^, )]+)", line)
        interface = interface.group(1) if interface else ""
        physical = interface.startswith("en")
        owned = re.search(r"(?:e?proc) [^:]+:" + str(helper_pid) + r"\b", line) is not None
        outgoing = ", out)" in line
        dest = re.search(r" > ([^ ]+)", line)
        dest = dest.group(1).rstrip(":") if dest else ""
        if physical and outgoing and "100.100.100.100.53" == dest:
            counts["physical_quad100_sends"] += 1
        if physical and any(name in line for name in
                            ("claude.ai.", "api.anthropic.com.", "console.anthropic.com.")) and ".53" in line:
            counts["physical_claude_clear_dns"] += 1
        if outgoing and dest == "100.100.100.100.53" and interface.startswith("utun"):
            # Outgoing utun frames may omit process metadata. The explicit
            # wire queries and their responses still establish the path.
            if any(name in line for name in ("macbook.tail845fde.ts.net.",
                                             "lionoggo-macstudio.tail845fde.ts.net.")):
                counts["helper_quad100_queries"] += 1
                interfaces[interface] += 1
                if len(sample) < 6:
                    # These are the explicit test domains, never arbitrary queries.
                    for name in ("macbook.tail845fde.ts.net.", "lionoggo-macstudio.tail845fde.ts.net."):
                        if name in line:
                            sample.append({"interface": interface, "target": "Quad100", "name": name})
        if owned and outgoing:
            if physical and dest == fixed_server + ".443":
                counts["helper_fixed_proxy_packets"] += 1
            if physical and any(dest == ip + ".443" for ip in public_ips):
                counts["helper_direct_claude_ip_packets"] += 1
        if dest in peer_targets and outgoing:
            counts["helper_peer_service_packets"] += 1
            if physical:
                counts["physical_helper_peer_service_packets"] += 1
    if process.wait():
        raise RuntimeError("Capture decoder did not complete")
    for key in ("physical_quad100_sends", "physical_claude_clear_dns",
                "helper_direct_claude_ip_packets", "physical_helper_peer_service_packets"):
        counts.setdefault(key, 0)
    result = {"counts": dict(counts), "quad100_interfaces": dict(interfaces),
              "test_samples": sample, "window": [report["start"], report["end"]]}
    result["passed"] = (counts["helper_quad100_queries"] > 0 and
                        counts["helper_fixed_proxy_packets"] > 0 and
                        counts["helper_peer_service_packets"] > 0 and
                        counts["physical_quad100_sends"] == 0 and
                        counts["physical_claude_clear_dns"] == 0 and
                        counts["helper_direct_claude_ip_packets"] == 0 and
                        counts["physical_helper_peer_service_packets"] == 0 and
                        all(name.startswith("utun") for name in interfaces))
    return result


def review_window(path, report, helper_pid, fixed_server, window_start=None, window_end=None):
    report = dict(report)
    if window_start is not None:
        report["start"] = window_start
    if window_end is not None:
        report["end"] = window_end
    if not report["start"] < report["end"]:
        raise ValueError("Capture review requires a positive time window")
    verify_capture(path, report)
    return review(path, report, helper_pid, fixed_server)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--capture", required=True)
    parser.add_argument("--report", required=True)
    parser.add_argument("--state", required=True)
    parser.add_argument("--helper-pid", required=True, type=int)
    parser.add_argument("--output", required=True)
    parser.add_argument("--window-start", type=float)
    parser.add_argument("--window-end", type=float)
    args = parser.parse_args()
    report = json.loads(pathlib.Path(args.report).read_text())
    state = json.loads(pathlib.Path(args.state).read_text())
    result = review_window(pathlib.Path(args.capture), report, args.helper_pid, state["fixed_server"],
                           args.window_start, args.window_end)
    out = pathlib.Path(args.output)
    out.write_text(json.dumps(result, indent=2) + "\n")
    out.chmod(0o600)
    print(json.dumps(result, ensure_ascii=False))
