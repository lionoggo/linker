// Package netaudit observes network configuration without changing it.
package netaudit

import "time"

// Interface attribution is deliberately a hypothesis, not a process handle.
type Interface struct {
	Name       string   `json:"name"`
	Addresses  []string `json:"addresses,omitempty"`
	Owner      string   `json:"owner"`
	Confidence string   `json:"confidence"`
	Evidence   []string `json:"evidence,omitempty"`
}
type Route struct {
	Family      string `json:"family,omitempty"`
	Destination string `json:"destination"`
	Gateway     string `json:"gateway,omitempty"`
	Interface   string `json:"interface"`
	Flags       string `json:"flags,omitempty"`
}
type Resolver struct {
	Domain    string   `json:"domain,omitempty"`
	Servers   []string `json:"servers,omitempty"`
	Interface string   `json:"interface,omitempty"`
	Scope     string   `json:"scope"`
	// Port is the servers' port when it is not 53 (an /etc/resolver file
	// may set one).
	Port int `json:"port,omitempty"`
}
type ServiceDNS struct {
	Service   string   `json:"service"`
	Servers   []string `json:"servers"`
	Automatic bool     `json:"automatic"`
}
type Lookup struct {
	Target    string `json:"target"`
	Interface string `json:"interface,omitempty"`
	Error     string `json:"error,omitempty"`
}
type Finding struct {
	ID       string   `json:"id"`
	Severity string   `json:"severity"` // info, warning; observations are not proof of conflict
	Summary  string   `json:"summary"`
	Evidence []string `json:"evidence,omitempty"`
}
type Snapshot struct {
	At         time.Time   `json:"at"`
	Interfaces []Interface `json:"interfaces"`
	Routes     []Route     `json:"routes"`
	Resolvers  []Resolver  `json:"resolvers"`
	Errors     []string    `json:"errors,omitempty"`
}
type DNSEntry struct {
	Before    []string `json:"before"`
	Installed []string `json:"installed"`
	// RestoredDNS records the actual verified restore target. An explicit
	// empty list means automatic DNS after removing an orphaned self-resolver.
	RestoredDNS *[]string `json:"restored_dns,omitempty"`
	Status      string    `json:"status"` // pending, applied, restored, external_change, failed
	Error       string    `json:"error,omitempty"`
}
type DNSChanges struct {
	Version  int                  `json:"version"`
	At       time.Time            `json:"at"`
	Services map[string]*DNSEntry `json:"services"`
}
type Session struct {
	StartedAt time.Time  `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at,omitempty"`
	Before    Snapshot   `json:"before"`
	Active    *Snapshot  `json:"active,omitempty"`
	After     *Snapshot  `json:"after,omitempty"`
	Residuals []Finding  `json:"residuals,omitempty"`
}
type Changes struct {
	DNS     *DNSChanges `json:"dns,omitempty"`
	Session *Session    `json:"session,omitempty"`
}
type Report struct {
	TailscaleBypass bool         `json:"tailscale_bypass"`
	Supported       bool         `json:"supported"`
	Platform        string       `json:"platform"`
	Redacted        bool         `json:"redacted"`
	Snapshot        Snapshot     `json:"snapshot"`
	Services        []ServiceDNS `json:"services,omitempty"`
	KnownSoftware   []string     `json:"known_software,omitempty"`
	Port53          []string     `json:"port53,omitempty"`
	Lookups         []Lookup     `json:"lookups,omitempty"`
	Findings        []Finding    `json:"findings"`
	Changes         *Changes     `json:"changes,omitempty"`
	Limitations     []string     `json:"limitations"`
}
