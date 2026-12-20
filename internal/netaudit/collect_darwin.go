package netaudit

import (
	"context"
	"fmt"
	"net/netip"
	"os/exec"
	"strings"
	"time"
)

func command(ctx context.Context, path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, path, args...).Output()
	if err != nil {
		return nil, fmt.Errorf("%s observation unavailable", path)
	}
	return b, nil
}

// SnapshotNow reads only configuration, never sends network probes.
func SnapshotNow(ctx context.Context) Snapshot {
	s := Snapshot{At: time.Now().UTC(), Interfaces: []Interface{}, Routes: []Route{}, Resolvers: []Resolver{}}
	if b, e := command(ctx, "/sbin/ifconfig", "-a"); e != nil {
		s.Errors = append(s.Errors, e.Error())
	} else {
		s.Interfaces = ParseInterfaces(string(b))
	}
	for _, family := range []string{"inet", "inet6"} {
		if b, e := command(ctx, "/usr/sbin/netstat", "-rn", "-f", family); e != nil {
			s.Errors = append(s.Errors, e.Error())
		} else {
			s.Routes = append(s.Routes, ParseRoutes(string(b))...)
		}
	}
	if b, e := command(ctx, "/usr/sbin/scutil", "--dns"); e != nil {
		s.Errors = append(s.Errors, e.Error())
	} else {
		s.Resolvers = ParseResolvers(string(b))
	}
	return s
}

// Supported says whether Collect inspects this system.
const Supported = true

func Collect(ctx context.Context, targets []string) Report {
	r := Report{Supported: true, Platform: "darwin", Snapshot: SnapshotNow(ctx), Limitations: []string{"Interface ownership is inferred, not a verified process-to-interface mapping.", "System route lookups do not prove an application's actual path, firewall permission or end-to-end connectivity.", "No DNS queries, pings, settings changes or VPN stop/start operations are performed.", "No guarantee is made for two VPN exit nodes or default-route owners. Inspect VPN settings explicitly."}}
	if b, e := command(ctx, "/bin/ps", "-axo", "comm="); e == nil {
		seen := map[string]bool{}
		for _, line := range strings.Split(string(b), "\n") {
			for _, name := range []string{"tailscale", "easytier", "zerotier", "clash", "surge", "wireguard", "cloudflare"} {
				if strings.Contains(strings.ToLower(line), name) && !seen[name] {
					r.KnownSoftware = append(r.KnownSoftware, name)
					seen[name] = true
				}
			}
		}
	}
	if b, e := command(ctx, "/usr/sbin/networksetup", "-listallnetworkservices"); e == nil {
		for i, svc := range strings.Split(string(b), "\n") {
			svc = strings.TrimSuffix(svc, "\r")
			if i == 0 || svc == "" || strings.HasPrefix(svc, "*") {
				continue
			}
			out, e := command(ctx, "/usr/sbin/networksetup", "-getdnsservers", svc)
			if e != nil {
				r.Snapshot.Errors = append(r.Snapshot.Errors, "network service DNS observation unavailable")
				continue
			}
			d := ServiceDNS{Service: svc, Servers: []string{}}
			valid := false
			for _, line := range strings.Split(string(out), "\n") {
				line = strings.TrimSpace(line)
				if _, e := netip.ParseAddr(line); e == nil {
					d.Servers = append(d.Servers, line)
					valid = true
				}
				if strings.Contains(line, "There aren't any DNS Servers set") {
					d.Automatic = true
					valid = true
				}
			}
			if valid {
				r.Services = append(r.Services, d)
			} else {
				r.Snapshot.Errors = append(r.Snapshot.Errors, "unrecognized network service DNS observation")
			}
		}
	} else {
		r.Snapshot.Errors = append(r.Snapshot.Errors, e.Error())
	}
	// lsof may return 1 for an empty result, or hide processes without permission.
	if b, e := command(ctx, "/usr/sbin/lsof", "-nP", "-iUDP:53", "-iTCP:53", "-Fpcn"); e == nil {
		proc := ""
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "c") {
				proc = strings.TrimPrefix(line, "c")
			}
			if strings.HasPrefix(line, "n") {
				r.Port53 = append(r.Port53, proc+" "+strings.TrimPrefix(line, "n"))
			}
		}
	} else {
		r.Snapshot.Errors = append(r.Snapshot.Errors, "port 53 listeners are not visible (none, denied or unavailable)")
	}
	if len(targets) == 0 {
		targets = []string{"1.1.1.1", "100.100.100.100", "2606:4700:4700::1111"}
	}
	for _, target := range targets {
		a, e := netip.ParseAddr(target)
		if e != nil {
			continue
		}
		family := "-inet"
		if a.Is6() {
			family = "-inet6"
		}
		q := Lookup{Target: target}
		b, e := command(ctx, "/sbin/route", "-n", "get", family, target)
		if e != nil {
			q.Error = "system route lookup unavailable"
		} else {
			for _, line := range strings.Split(string(b), "\n") {
				p := strings.SplitN(strings.TrimSpace(line), ":", 2)
				if len(p) == 2 && p[0] == "interface" {
					q.Interface = strings.TrimSpace(p[1])
				}
			}
			if q.Interface == "" {
				q.Error = "route lookup returned no interface"
			}
		}
		r.Lookups = append(r.Lookups, q)
	}
	Analyze(&r)
	return r
}
