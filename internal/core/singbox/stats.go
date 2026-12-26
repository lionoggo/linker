package singbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/option"

	"github.com/chenhg5/linker/internal/core"
)

var _ core.Stats = (*Core)(nil)

// controller is the in-process stats API sing-box serves when the config
// enables experimental.clash_api on a loopback address.
type controller struct {
	base   string
	secret string
}

func controllerFrom(opts option.Options) *controller {
	if opts.Experimental == nil || opts.Experimental.ClashAPI == nil || opts.Experimental.ClashAPI.ExternalController == "" {
		return nil
	}
	c := opts.Experimental.ClashAPI
	return &controller{base: "http://" + c.ExternalController, secret: c.Secret}
}

var statsClient = &http.Client{Timeout: 6 * time.Second}

func (c *Core) ctl() (*controller, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.box == nil {
		return nil, core.ErrNotRunning
	}
	if c.ctrl == nil {
		return nil, fmt.Errorf("stats are not enabled in this config")
	}
	return c.ctrl, nil
}

func (k *controller) do(method, path string, out any) error {
	return k.doCtx(context.Background(), method, path, out)
}

func (k *controller) doCtx(ctx context.Context, method, path string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, k.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+k.secret)
	resp, err := statsClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("stats API: %s", resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type snapshot struct {
	UploadTotal   int64 `json:"uploadTotal"`
	DownloadTotal int64 `json:"downloadTotal"`
	Connections   []struct {
		ID       string `json:"id"`
		Metadata struct {
			Network         string `json:"network"`
			SourceIP        string `json:"sourceIP"`
			SourcePort      string `json:"sourcePort"`
			Type            string `json:"type"`
			DestinationIP   string `json:"destinationIP"`
			DestinationPort string `json:"destinationPort"`
			Host            string `json:"host"`
			ProcessPath     string `json:"processPath"`
		} `json:"metadata"`
		Upload   int64     `json:"upload"`
		Download int64     `json:"download"`
		Start    time.Time `json:"start"`
		Chains   []string  `json:"chains"`
		Rule     string    `json:"rule"`
	} `json:"connections"`
}

// Totals implements core.Stats, from in-process counters (cheap enough to
// call every second).
func (c *Core) Totals() (int64, int64, error) {
	c.mu.Lock()
	m := c.totals
	c.mu.Unlock()
	if m != nil {
		up, down := m.Total()
		return up, down, nil
	}
	k, err := c.ctl()
	if err != nil {
		return 0, 0, err
	}
	var s snapshot
	if err := k.do(http.MethodGet, "/connections", &s); err != nil {
		return 0, 0, err
	}
	return s.UploadTotal, s.DownloadTotal, nil
}

// ConnectionCount implements core.ConnCounter.
func (c *Core) ConnectionCount() (int, error) {
	c.mu.Lock()
	m := c.totals
	c.mu.Unlock()
	if m != nil {
		return len(m.Connections()), nil
	}
	list, err := c.Connections()
	return len(list), err
}

// Connections implements core.Stats.
func (c *Core) Connections() ([]core.Connection, error) {
	c.mu.Lock()
	m, notes := c.totals, c.notes
	c.mu.Unlock()
	if m != nil {
		list := m.Connections()
		out := make([]core.Connection, 0, len(list))
		for _, md := range list {
			conn := trackerConnection(md, false)
			notes.apply(&conn, md.ID)
			out = append(out, conn)
		}
		c.smartHops(out)
		return out, nil
	}
	k, err := c.ctl()
	if err != nil {
		return nil, err
	}
	var s snapshot
	if err := k.do(http.MethodGet, "/connections", &s); err != nil {
		return nil, err
	}
	out := make([]core.Connection, 0, len(s.Connections))
	for _, x := range s.Connections {
		chain := make([]string, len(x.Chains))
		// sing-box lists the chain innermost (node) first.
		for i, v := range x.Chains {
			chain[len(x.Chains)-1-i] = v
		}
		out = append(out, core.Connection{
			SourceIP: x.Metadata.SourceIP, SourcePort: x.Metadata.SourcePort,
			ID: x.ID, Network: x.Metadata.Network, Host: x.Metadata.Host,
			DestIP: x.Metadata.DestinationIP, DestPort: x.Metadata.DestinationPort,
			Process: stripUser(x.Metadata.ProcessPath), Inbound: x.Metadata.Type,
			Rule: cleanRule(x.Rule), Chain: chain, Upload: x.Upload, Download: x.Download, Start: x.Start,
		})
	}
	c.smartHops(out)
	return out, nil
}

// smartHops ends the chain of each open connection through a smart group
// with the member it went through: the group picks per destination, so
// its own pick says nothing about one connection.
func (c *Core) smartHops(conns []core.Connection) {
	b, err := c.running()
	if err != nil {
		return
	}
	obs := b.Outbound()
	if m, ok := obs.(*outbound.Manager); !ok || m == nil {
		return // a box that never started (tests)
	}
	for i, conn := range conns {
		if len(conn.Chain) == 0 || conn.SourceIP == "" || conn.SourcePort == "" {
			continue
		}
		ob, ok := obs.Outbound(conn.Chain[len(conn.Chain)-1])
		if !ok {
			continue
		}
		sm, ok := ob.(*smart)
		if !ok {
			continue
		}
		ip, err := netip.ParseAddr(conn.SourceIP)
		if err != nil {
			continue
		}
		if m, ok := sm.MemberFor(net.JoinHostPort(ip.Unmap().String(), conn.SourcePort)); ok {
			conns[i].Chain = append(slices.Clone(conn.Chain), m)
		}
	}
}

// CloseConnection implements core.Stats.
func (c *Core) CloseConnection(id string) error {
	c.mu.Lock()
	m := c.totals
	c.mu.Unlock()
	if m != nil {
		// In process, like Connections: phone configs have no stats API.
		if id == "" {
			m.CloseAllConnections()
			return nil
		}
		u, err := uuid.FromString(id)
		if err != nil {
			return fmt.Errorf("no connection %q", id)
		}
		if t := m.Connection(u); t != nil {
			return t.Close()
		}
		return nil // already closed
	}
	k, err := c.ctl()
	if err != nil {
		return err
	}
	return k.do(http.MethodDelete, "/connections/"+url.PathEscape(id), nil)
}

var processUsers sync.Map

// stripUser is only for the Clash API's decorated process path. A real
// executable path is kept, including parenthesized helper names. Otherwise
// only a numeric uid or an existing account can be an appended user suffix.
func stripUser(p string) string {
	if i := strings.LastIndex(p, " ("); i > 0 && strings.HasSuffix(p, ")") {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		name := p[i+2 : len(p)-1]
		if _, err := strconv.ParseUint(name, 10, 32); err == nil {
			return p[:i]
		}
		if _, ok := processUsers.Load(name); ok {
			return p[:i]
		}
		if _, err := user.Lookup(name); err == nil {
			processUsers.Store(name, true)
			return p[:i]
		}
	}
	return p
}

// cleanRule turns "domain_suffix=openai.com => route(AI)" into
// "domain_suffix=openai.com"; the route is shown by the chain.
func cleanRule(r string) string {
	if i := strings.Index(r, " => "); i >= 0 {
		r = r[:i]
	}
	return r
}
