// What home cards make of an address before they show it.

// maskIP is the exit IP hidden: the same shape for every address, so a
// screenshot gives nothing away (not even the address's length).
export function maskIP(ip: string): string {
  return ip.includes(":") ? "••••:••••:••••::••••" : "•••.•••.•••.•••";
}

// dnsHost is the host of a DNS server address (udp://1.1.1.1,
// https://dns.example/x, 8.8.8.8): enough to recognise it, without a path
// that may hold an ID.
export function dnsHost(addr: string): string {
  const s = addr.trim();
  if (!s) return "";
  try {
    if (s.includes("://")) return new URL(s).hostname.replace(/^\[|\]$/g, "");
  } catch {
    /* not a URL: show it as written, up to a path */
  }
  return s.split("/")[0];
}
