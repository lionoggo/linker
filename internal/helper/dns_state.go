package helper

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/chenhg5/linker/internal/netaudit"
)

// dnsSystem distinguishes a failed read from a successful DHCP/automatic read.
type dnsSystem interface {
	Services() ([]string, error)
	Read(string) ([]string, error)
	Write(string, []string) error
}

// dnsProvider distinguishes an independent loopback DNS listener from the
// Helper's own listener, which disappears when the core stops.
type dnsProvider interface {
	IndependentDNS(string) (bool, error)
}
type dnsManager struct {
	dir string
	sys dnsSystem
}

func dnsBackupPath(dir string) string { return filepath.Join(dir, "dns-backup.json") }
func dnsReportPath(dir string) string { return filepath.Join(dir, "dns-report.json") }

// savePrivate replaces a record atomically; a failed write never truncates it.
func savePrivate(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".network-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func (d dnsManager) load() (*netaudit.DNSChanges, error) {
	b, err := os.ReadFile(dnsBackupPath(d.dir))
	if err != nil {
		return nil, err
	}
	var v netaudit.DNSChanges
	if err = json.Unmarshal(b, &v); err == nil && v.Version == 1 && v.Services != nil {
		return &v, validateDNSRecord(&v)
	}
	// Upgrade the old map format. The previous helper installed loopback DNS.
	var old map[string][]string
	if err = json.Unmarshal(b, &old); err != nil || old == nil {
		return nil, errors.New("invalid DNS recovery record; leaving settings and record untouched")
	}
	v = netaudit.DNSChanges{Version: 1, Services: map[string]*netaudit.DNSEntry{}}
	for svc, before := range old {
		v.Services[svc] = &netaudit.DNSEntry{Before: before, Installed: []string{"127.0.0.1"}, Status: "pending"}
	}
	return &v, validateDNSRecord(&v)
}
func (d dnsManager) save(v *netaudit.DNSChanges) error {
	v.At = time.Now().UTC()
	if err := savePrivate(dnsBackupPath(d.dir), v); err != nil {
		return err
	}
	return savePrivate(dnsReportPath(d.dir), v)
}
func dnsKeys(v *netaudit.DNSChanges) []string {
	keys := make([]string, 0, len(v.Services))
	for k := range v.Services {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
func (d dnsManager) prepare(addr string) error {
	v, err := d.load()
	if errors.Is(err, os.ErrNotExist) {
		svcs, e := d.sys.Services()
		if e != nil {
			return e
		}
		if len(svcs) == 0 {
			return errors.New("no network services could be inspected")
		}
		v = &netaudit.DNSChanges{Version: 1, Services: map[string]*netaudit.DNSEntry{}}
		for _, svc := range svcs {
			before, e := d.sys.Read(svc)
			if e != nil {
				return fmt.Errorf("read DNS before change: %w", e)
			}
			v.Services[svc] = &netaudit.DNSEntry{Before: before, Installed: []string{addr}, Status: "pending"}
		}
	} else if err != nil {
		return err
	}

	for _, entry := range v.Services {
		if !slices.Equal(entry.Installed, []string{addr}) {
			return errors.New("DNS listener changed; stop and recover the previous session first")
		}
	}
	return d.save(v)
}
func (d dnsManager) apply(addr string) error {
	if err := d.prepare(addr); err != nil {
		return err
	}
	v, err := d.load()
	if err != nil {
		return err
	}
	// Journal every planned write before performing any of them.
	if err = d.save(v); err != nil {
		return fmt.Errorf("save DNS recovery record: %w", err)
	}
	var errs []error
	for _, svc := range dnsKeys(v) {
		e := v.Services[svc]
		cur, rerr := d.sys.Read(svc)
		baseline := e.Before
		if e.Status == "restored" && e.RestoredDNS != nil {
			baseline = *e.RestoredDNS
		}
		switch {
		case e.Status == "external_change":
			e.Error = "DNS changed outside Linker; not overwritten"
		case e.Status == "restored" && rerr == nil && !slices.Equal(cur, baseline):
			e.Status = "external_change"
			e.Error = "restored DNS changed outside Linker; not overwritten"
		case rerr != nil:
			e.Status = "failed"
			e.Error = rerr.Error()
		case slices.Equal(cur, e.Installed):
			e.Status = "applied"
			e.Error = ""
		case e.Status == "applied" || e.Status == "external_change" || !slices.Equal(cur, baseline):
			e.Status = "external_change"
			e.Error = "DNS changed outside Linker; not overwritten"
		default:
			e.Installed = []string{addr}
			if rerr = d.sys.Write(svc, e.Installed); rerr == nil {
				cur, rerr = d.sys.Read(svc)
				if rerr == nil && !slices.Equal(cur, e.Installed) {
					rerr = errors.New("DNS write did not persist")
				}
			}
			if rerr != nil {
				e.Status = "failed"
				e.Error = rerr.Error()
			} else {
				e.Status = "applied"
				e.Error = ""
			}
		}
		if e.Error != "" {
			errs = append(errs, fmt.Errorf("DNS service %q: %s", svc, e.Error))
		}
		if err = d.save(v); err != nil {
			return errors.Join(append(errs, err)...)
		}
	}
	return errors.Join(errs...)
}
func (d dnsManager) restore() error {
	v, err := d.load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	var present map[string]bool // the services that exist, listed once on demand
	listed, listFailed := false, false
	gone := func(svc string) bool {
		if !listed && !listFailed {
			list := d.sys.Services
			if all, ok := d.sys.(interface{ AllServices() ([]string, error) }); ok {
				list = all.AllServices // a disabled service still exists
			}
			svcs, err := list()
			if listFailed = err != nil; !listFailed {
				listed, present = true, map[string]bool{}
				for _, s := range svcs {
					present[s] = true
				}
			}
		}
		// Unknown: never assume a service went away.
		return listed && !present[svc]
	}
	for _, svc := range dnsKeys(v) {
		e := v.Services[svc]
		// A previous external modification must never be claimed on a later retry.
		if e.Status == "external_change" || e.Status == "restored" {
			continue
		}
		cur, rerr := d.sys.Read(svc)
		switch {
		case rerr != nil && gone(svc):
			// A removed network service has no DNS left to restore; a
			// permanent read failure must not block every later stop.
			e.Status = "external_change"
			e.Error = "network service no longer exists; nothing to restore"
		case rerr != nil:
			e.Status = "failed"
			e.Error = rerr.Error()
		case !slices.Equal(cur, e.Installed) && slices.Equal(cur, e.Before):
			e.Status = "restored"
			e.Error = ""
		case !slices.Equal(cur, e.Installed):
			e.Status = "external_change"
			e.Error = "preserved DNS changed outside Linker"
		default:
			target, targetErr := d.restoreTarget(e.Before, e.Installed[0])
			if targetErr != nil {
				e.Status, e.Error = "failed", targetErr.Error()
				errs = append(errs, fmt.Errorf("restore DNS service %q: %s", svc, e.Error))
				continue
			}
			if slices.Equal(cur, target) {
				e.Status, e.Error = "restored", ""
				restored := append([]string{}, target...)
				e.RestoredDNS = &restored
				continue
			}
			if rerr = d.sys.Write(svc, target); rerr == nil {
				cur, rerr = d.sys.Read(svc)
				if rerr == nil && !slices.Equal(cur, target) {
					rerr = errors.New("DNS restore did not persist")
				}
			}
			if rerr != nil {
				e.Status = "failed"
				e.Error = rerr.Error()
			} else {
				e.Status = "restored"
				e.Error = ""
				restored := append([]string{}, target...)
				e.RestoredDNS = &restored
			}
		}
		if e.Status == "failed" {
			errs = append(errs, fmt.Errorf("restore DNS service %q: %s", svc, e.Error))
		}
	}
	// Keep the pending record on any failure, including a report write failure.
	if err = d.save(v); err != nil {
		return errors.Join(append(errs, err)...)
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return os.Remove(dnsBackupPath(d.dir))
}

// restoreTarget removes only this Helper's orphaned resolver from the
// original list. Other original servers and external changes stay intact.
// An empty list restores automatic/DHCP DNS rather than pinning today's
// DHCP address, which may change when the computer moves networks.
func (d dnsManager) restoreTarget(before []string, installed string) ([]string, error) {
	own := netip.MustParseAddr(installed).Unmap()
	var target []string
	checked, independent := false, false
	for _, server := range before {
		addr := netip.MustParseAddr(server).Unmap()
		if addr != own {
			target = append(target, server)
			continue
		}
		if !checked {
			provider, ok := d.sys.(dnsProvider)
			if !ok {
				return nil, errors.New("cannot verify the original loopback DNS provider")
			}
			var err error
			independent, err = provider.IndependentDNS(installed)
			if err != nil {
				return nil, fmt.Errorf("verify original loopback DNS provider: %w", err)
			}
			checked = true
		}
		if independent {
			target = append(target, server)
		}
	}
	return target, nil
}

func validateDNSRecord(v *netaudit.DNSChanges) error {
	for name, e := range v.Services {
		if name == "" || e == nil || len(e.Installed) != 1 {
			return errors.New("invalid DNS recovery entry; record preserved")
		}
		a, err := netip.ParseAddr(e.Installed[0])
		if err != nil || !a.IsLoopback() || !a.Is4() {
			return errors.New("invalid installed DNS in recovery entry")
		}
		for _, s := range e.Before {
			if _, err := netip.ParseAddr(s); err != nil {
				return errors.New("invalid original DNS in recovery entry")
			}
		}
		if e.RestoredDNS != nil {
			for _, s := range *e.RestoredDNS {
				if _, err := netip.ParseAddr(s); err != nil {
					return errors.New("invalid restored DNS in recovery entry")
				}
			}
		}
		switch e.Status {
		case "pending", "applied", "restored", "external_change", "failed":
		default:
			return errors.New("invalid DNS recovery status")
		}
	}
	return nil
}
