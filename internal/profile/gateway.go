package profile

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Gateway makes Linker a transparent proxy for a router's LAN (OpenWrt and
// other Linux routers): traffic that devices send through the router is
// captured without any setting on the devices. It needs Linux and root;
// the daemon refuses it elsewhere. It is separate from TUN (enhanced mode),
// which captures this computer's own traffic through the Linker Helper.
type Gateway struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Interfaces are the LAN interfaces whose traffic is captured (default
	// br-lan, OpenWrt's LAN bridge). The router's own traffic is not.
	Interfaces []string `yaml:"interfaces,omitempty" json:"interfaces,omitempty"`
	// ExcludeMAC lists devices that always connect directly, by MAC
	// address, whatever the rules say.
	ExcludeMAC []string `yaml:"exclude_mac,omitempty" json:"exclude_mac,omitempty"`
	// DNSListen is where Linker answers DNS for the LAN (default
	// 127.0.0.1:1053); the router's DNS server (dnsmasq) forwards to it.
	DNSListen string `yaml:"dns_listen,omitempty" json:"dns_listen,omitempty"`
}

// Gateway defaults.
const (
	DefaultGatewayInterface = "br-lan"
	DefaultGatewayDNS       = "127.0.0.1:1053"
)

// GatewayOn reports whether the profile captures a LAN as a router.
func (p *Profile) GatewayOn() bool { return p.Gateway != nil && p.Gateway.Enabled }

// GatewayInterfaces are the captured LAN interfaces.
func (p *Profile) GatewayInterfaces() []string {
	if p.Gateway == nil || len(p.Gateway.Interfaces) == 0 {
		return []string{DefaultGatewayInterface}
	}
	return p.Gateway.Interfaces
}

// GatewayDNS is the LAN DNS listen address.
func (p *Profile) GatewayDNS() string {
	if p.Gateway == nil || p.Gateway.DNSListen == "" {
		return DefaultGatewayDNS
	}
	return p.Gateway.DNSListen
}

func (p *Profile) checkGateway() []error {
	if p.Gateway == nil {
		return nil
	}
	var errs []error
	g := p.Gateway
	if g.Enabled && p.TUN {
		errs = append(errs, fmt.Errorf("gateway and tun cannot both be on: a router captures its LAN with gateway"))
	}
	for _, name := range g.Interfaces {
		if name == "" || strings.ContainsAny(name, " /\t") || len(name) > 15 {
			errs = append(errs, fmt.Errorf("gateway interface %q: not an interface name", name))
		}
	}
	for _, m := range g.ExcludeMAC {
		if _, err := net.ParseMAC(m); err != nil {
			errs = append(errs, fmt.Errorf("gateway exclude_mac %q: %v", m, err))
		}
	}
	if g.DNSListen != "" {
		_, port, err := net.SplitHostPort(g.DNSListen)
		if n, perr := strconv.Atoi(port); err != nil || perr != nil || n <= 0 || n > 65535 {
			errs = append(errs, fmt.Errorf("gateway dns_listen %q: want host:port", g.DNSListen))
		}
	}
	return errs
}
