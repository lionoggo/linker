import { describe, expect, it } from "vitest";
import { dnsHost, maskIP } from "./text";

describe("maskIP", () => {
  it("looks the same for every address of a family", () => {
    expect(maskIP("1.1.1.1")).toBe(maskIP("203.0.113.70"));
    expect(maskIP("::1")).toBe(maskIP("2001:db8:1:2:3:4:5:6"));
  });
  it("keeps no digit", () => {
    for (const ip of ["203.0.113.7", "2001:db8::7"]) expect(maskIP(ip)).not.toMatch(/[0-9a-f]/i);
  });
});

describe("dnsHost", () => {
  it("leaves out the scheme, port and path", () => {
    expect(dnsHost("8.8.8.8")).toBe("8.8.8.8");
    expect(dnsHost("udp://1.1.1.1")).toBe("1.1.1.1");
    expect(dnsHost("https://dns.example:8443/secret-id")).toBe("dns.example");
    expect(dnsHost("tls://[2001:db8::1]:853")).toBe("2001:db8::1");
    expect(dnsHost("dns.example/secret-id")).toBe("dns.example");
  });
  it("is empty for a blank entry", () => {
    expect(dnsHost("  ")).toBe("");
  });
});
