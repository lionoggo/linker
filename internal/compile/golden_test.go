package compile

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/golden from the current compiler")

// goldenProfile uses the settings the advanced network options sit
// beside (listen, allow_lan, browser port, fake IP, DNS), so a new option
// left unset must leave every byte of these configs as it was.
const goldenProfile = `
listen: 127.0.0.1:7890
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
  - {name: SOCKS, type: socks, server: 10.0.0.1, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [HK, SOCKS, DIRECT]}
dns:
  direct: [system]
  remote: ["https://1.1.1.1/dns-query"]
rules:
  - DOMAIN-SUFFIX,lan.example,DIRECT
  - IN-USER,work,Proxy
  - GEOIP,CN,DIRECT
  - MATCH,Proxy
`

// TestGoldenDefaults pins the compiled config of the four kinds of
// Linker (desktop, desktop in enhanced mode, router gateway, phone) for a
// profile without any advanced network option. Run with -update-golden
// only when a change to them is intended.
func TestGoldenDefaults(t *testing.T) {
	for _, c := range []struct {
		name  string
		extra string
		opt   Options
	}{
		{"desktop", "", Options{}},
		{"desktop-lan", "allow_lan: true\n", Options{}},
		{"tun", "tun: true\n", Options{TUNDNS: "127.0.0.1:53"}},
		{"tun-ipv4", "tun: true\n", Options{TUNIPv4Only: true}},
		{"gateway", "gateway: {enabled: true, interfaces: [br-lan]}\n", Options{}},
		{"ios", "", Options{Platform: PlatformIOS}},
		{"android", "", Options{Platform: PlatformAndroid}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := profile.Parse([]byte(goldenProfile + c.extra))
			if err != nil {
				t.Fatal(err)
			}
			r, err := p.Resolve(nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := SingBox(r, c.opt)
			if err != nil {
				t.Fatal(err)
			}
			got := res.JSON()
			path := filepath.Join("testdata", "golden", c.name+".json")
			if *updateGolden {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%s changed; if intended, run go test ./internal/compile -run TestGoldenDefaults -update-golden\ngot:\n%s", c.name, got)
			}
		})
	}
}
