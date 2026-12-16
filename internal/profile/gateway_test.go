package profile

import (
	"strings"
	"testing"
)

func TestGateway(t *testing.T) {
	p, err := Parse([]byte("gateway: {enabled: true}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatal(err)
	}
	if !p.GatewayOn() || p.GatewayInterfaces()[0] != "br-lan" || p.GatewayDNS() != "127.0.0.1:1053" || !p.UsesFakeIP() {
		t.Fatalf("defaults: %+v", p.Gateway)
	}
	for y, want := range map[string]string{
		"tun: true\ngateway: {enabled: true}":                 "cannot both",
		"gateway: {enabled: true, interfaces: [\"br lan\"]}":  "not an interface",
		"gateway: {enabled: true, exclude_mac: [\"nope\"]}":   "exclude_mac",
		"gateway: {enabled: true, dns_listen: \"127.0.0.1\"}": "dns_listen",
	} {
		p, _ := Parse([]byte(y))
		if _, err := p.Resolve(nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", y, err, want)
		}
	}
}
