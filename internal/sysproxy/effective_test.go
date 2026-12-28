package sysproxy

import "testing"

func TestParseScutil(t *testing.T) {
	out := `<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
    1 : 169.254/16
  }
  FTPPassive : 1
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 8443
  HTTPSProxy : proxy.corp.example
  ProxyAutoConfigEnable : 0
  SOCKSEnable : 0
  SOCKSPort : 7891
  SOCKSProxy : 127.0.0.1
}
`
	p := parseScutil(out)
	if p.HTTP != "127.0.0.1:7890" || p.HTTPS != "proxy.corp.example:8443" || p.SOCKS != "" || p.PAC {
		t.Fatalf("%+v", p)
	}
	if k, a := p.For("https"); k != "http" || a != "proxy.corp.example:8443" {
		t.Fatalf("https: %s %s", k, a)
	}
	p = parseScutil("<dictionary> {\n  ProxyAutoConfigEnable : 1\n  ProxyAutoConfigURLString : http://wpad/x.pac\n  SOCKSEnable : 1\n  SOCKSPort : 1080\n  SOCKSProxy : ::1\n}\n")
	if !p.PAC || p.SOCKS != "[::1]:1080" {
		t.Fatalf("%+v", p)
	}
	if k, a := p.For("https"); k != "socks5" || a != "[::1]:1080" {
		t.Fatalf("socks: %s %s", k, a)
	}
	if p := parseScutil("<dictionary> {\n  HTTPEnable : 0\n}\n"); p != (Proxies{}) {
		t.Fatalf("off: %+v", p)
	}
}

func TestParseWinINet(t *testing.T) {
	if p := parseWinINet(true, "127.0.0.1:7890", ""); p.HTTP != "127.0.0.1:7890" || p.HTTPS != "127.0.0.1:7890" || p.SOCKS != "" {
		t.Fatalf("one server: %+v", p)
	}
	p := parseWinINet(true, "http=10.0.0.1:3128;https=10.0.0.1:3129;socks=10.0.0.1:1080", "")
	if p.HTTP != "10.0.0.1:3128" || p.HTTPS != "10.0.0.1:3129" || p.SOCKS != "10.0.0.1:1080" {
		t.Fatalf("per kind: %+v", p)
	}
	if p := parseWinINet(false, "127.0.0.1:7890", "http://wpad/proxy.pac"); p.HTTP != "" || !p.PAC {
		t.Fatalf("off, PAC: %+v", p)
	}
	if p := parseWinINet(true, "socks=127.0.0.1:1080", ""); p.HTTPS != "" {
		t.Fatalf("socks only: %+v", p)
	} else if k, a := p.For("https"); k != "socks5" || a != "127.0.0.1:1080" {
		t.Fatalf("socks only: %s %s", k, a)
	}
}
