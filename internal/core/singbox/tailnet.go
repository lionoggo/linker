package singbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"

	"github.com/chenhg5/linker/internal/core"
)

// The embedded tailnet (profile tailscale) is the official sing-box
// Tailscale endpoint. Linker drives it only through the exported
// adapter.TailscaleEndpoint interface: no Tailscale internals.

var (
	_ core.Tailnet           = (*Core)(nil)
	_ core.Taildrop          = (*Core)(nil)
	_ core.TailnetCapability = (*Core)(nil)
)

// SupportsTailnet implements core.TailnetCapability.
func (c *Core) SupportsTailnet() bool { return tailnetBuilt }

// tailnetWatch keeps the endpoint's latest status: the endpoint reports
// changes to a subscriber, so reading the status is a lookup, not a new
// subscription each time.
type tailnetWatch struct {
	ep  adapter.TailscaleEndpoint
	tag string

	mu    sync.Mutex
	last  *core.TailnetStatus
	ready chan struct{} // closed with the first status
}

// tailnetEndpoint is the running config's Tailscale endpoint, if any.
func tailnetEndpoint(eps []adapter.Endpoint) (adapter.TailscaleEndpoint, string) {
	for _, e := range eps {
		if t, ok := e.(adapter.TailscaleEndpoint); ok {
			return t, e.Tag()
		}
	}
	return nil, ""
}

// watchTailnet subscribes to the endpoint's status until ctx ends.
func watchTailnet(ctx context.Context, ep adapter.TailscaleEndpoint, tag string) *tailnetWatch {
	w := &tailnetWatch{ep: ep, tag: tag, ready: make(chan struct{})}
	go func() {
		var once sync.Once
		for ctx.Err() == nil {
			err := ep.SubscribeTailscaleStatus(ctx, func(st *adapter.TailscaleEndpointStatus) {
				s := convertTailnetStatus(tag, st)
				w.mu.Lock()
				w.last = &s
				w.mu.Unlock()
				once.Do(func() { close(w.ready) })
			})
			if ctx.Err() != nil || err == nil {
				return
			}
			// Not started yet, or the bus restarted: try again shortly.
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}()
	return w
}

func (w *tailnetWatch) status(ctx context.Context) (core.TailnetStatus, error) {
	select {
	case <-w.ready:
	case <-ctx.Done():
		return core.TailnetStatus{Policy: w.tag, State: core.TailnetStarting}, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return *w.last, nil
}

func convertTailnetStatus(tag string, st *adapter.TailscaleEndpointStatus) core.TailnetStatus {
	out := core.TailnetStatus{
		Policy: tag, State: st.BackendState, AuthURL: st.AuthURL, Tailnet: st.NetworkName,
		MagicDNSSuffix: strings.Trim(st.MagicDNSSuffix, "."), KeyAuth: st.KeyAuth, CanShareFiles: st.CanShareFiles,
		WaitingFiles: int(st.WaitingFileCount), ReceivingFiles: int(st.ReceivingFileCount), Updated: time.Now(),
	}
	if st.Self != nil {
		p := convertTailnetPeer(st.Self, "")
		for _, g := range st.UserGroups {
			if st.Self.UserID != 0 && g.UserID == st.Self.UserID {
				p.Owner = g.LoginName
				break
			}
		}
		out.Self = &p
	}
	for _, g := range st.UserGroups {
		for _, p := range g.Peers {
			out.Peers = append(out.Peers, convertTailnetPeer(p, g.LoginName))
		}
	}
	if st.ExitNode != nil {
		p := convertTailnetPeer(st.ExitNode, "")
		// The fallback status carries the ID only: fill in the rest.
		for _, q := range out.Peers {
			if q.ID == p.ID {
				p = q
				break
			}
		}
		out.ExitNode = &p
	}
	return out
}

func convertTailnetPeer(p *adapter.TailscalePeer, owner string) core.TailnetPeer {
	out := core.TailnetPeer{
		ID: p.StableID, HostName: p.HostName, DNSName: strings.TrimSuffix(p.DNSName, "."), OS: p.OS,
		IPs: append([]string(nil), p.TailscaleIPs...), Owner: owner, Online: p.Online,
		ExitNode: p.ExitNode, ExitNodeOption: p.ExitNodeOption, Active: p.Active,
		CanReceiveFiles: p.CanReceiveFiles, Expired: p.Expired,
	}
	if p.LastSeen > 0 {
		out.LastSeen = time.Unix(p.LastSeen, 0)
	}
	return out
}

func (c *Core) tailnet() (*tailnetWatch, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.box == nil {
		return nil, core.ErrNotRunning
	}
	if c.tn == nil {
		return nil, core.ErrNoTailnet
	}
	return c.tn, nil
}

// TailnetStatus implements core.Tailnet. Right after a start, before the
// endpoint first reports, the state is Starting.
func (c *Core) TailnetStatus(ctx context.Context) (core.TailnetStatus, error) {
	w, err := c.tailnet()
	if err != nil {
		return core.TailnetStatus{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return w.status(ctx)
}

// TailnetSetExitNode implements core.Tailnet: the endpoint takes a
// StableID, so the name is looked up among the peers first.
func (c *Core) TailnetSetExitNode(ctx context.Context, peer string) error {
	w, err := c.tailnet()
	if err != nil {
		return err
	}
	id := ""
	if peer != "" {
		st, err := w.status(ctx)
		if err != nil {
			return err
		}
		if st.State == core.TailnetStarting && ctx.Err() != nil {
			// Still starting: no peers to look the name up in yet.
			return fmt.Errorf("tailnet not ready: %w", ctx.Err())
		}
		p, err := core.FindPeer(st.Peers, peer)
		if err != nil {
			return err
		}
		if !p.ExitNodeOption {
			return &core.PeerError{Peer: peer, Code: "not_exit_node"}
		}
		id = p.ID
	}
	return w.ep.SetTailscaleExitNode(ctx, id)
}

// TailnetLogout implements core.Tailnet.
func (c *Core) TailnetLogout(ctx context.Context) error {
	w, err := c.tailnet()
	if err != nil {
		return err
	}
	return w.ep.Logout(ctx)
}

// TaildropInbox implements core.Taildrop: one look at the inbox.
func (c *Core) TaildropInbox(ctx context.Context) (core.TaildropInbox, error) {
	w, err := c.tailnet()
	if err != nil {
		return core.TaildropInbox{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var out core.TaildropInbox
	var once sync.Once
	done := make(chan struct{})
	errc := make(chan error, 1)
	go func() {
		errc <- w.ep.SubscribeTaildropInbox(ctx, func(in *adapter.TaildropInbox) {
			once.Do(func() { out = convertInbox(in); close(done) })
			cancel()
		})
	}()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
		return out, nil
	case err := <-errc:
		select {
		case <-done:
			return out, nil
		default:
		}
		if err == nil {
			err = errors.New("the tailnet stopped listing its Taildrop files")
		}
		return out, err
	case <-timer.C:
		cancel()
		<-errc
		return out, errors.New("the tailnet did not list its Taildrop files in time")
	}
}

func convertInbox(in *adapter.TaildropInbox) core.TaildropInbox {
	out := core.TaildropInbox{Files: []core.TaildropFile{}}
	if in == nil {
		return out
	}
	for _, f := range in.Files {
		x := core.TaildropFile{Name: f.Name, Size: f.Size, Sender: f.SenderName}
		if f.ModifiedAt > 0 {
			x.Modified = time.Unix(f.ModifiedAt, 0)
		}
		out.Files = append(out.Files, x)
	}
	for _, f := range in.Receiving {
		out.Receiving = append(out.Receiving, core.TaildropReceiving{Name: f.Name, Size: f.Size, Received: f.ReceivedBytes, SenderID: f.SenderID, Sender: f.SenderName})
	}
	return out
}

// TaildropOpen implements core.Taildrop.
func (c *Core) TaildropOpen(_ context.Context, name string) (io.ReadCloser, int64, error) {
	w, err := c.tailnet()
	if err != nil {
		return nil, 0, err
	}
	return w.ep.OpenTaildropFile(name)
}

// TaildropDelete implements core.Taildrop.
func (c *Core) TaildropDelete(name string) error {
	w, err := c.tailnet()
	if err != nil {
		return err
	}
	return w.ep.DeleteTaildropFile(name)
}

// TaildropCancel implements core.Taildrop.
func (c *Core) TaildropCancel(sender, name string) error {
	w, err := c.tailnet()
	if err != nil {
		return err
	}
	return w.ep.CancelTaildropReceiving(sender, name)
}

// TaildropSend implements core.Taildrop.
func (c *Core) TaildropSend(ctx context.Context, peer, name string, size int64, r io.Reader, progress func(int64)) error {
	w, err := c.tailnet()
	if err != nil {
		return err
	}
	st, err := w.status(ctx)
	if err != nil {
		return err
	}
	p, err := core.FindPeer(st.Peers, peer)
	if err != nil {
		return err
	}
	if progress == nil {
		progress = func(int64) {}
	}
	return w.ep.SendTaildropFile(ctx, p.ID, name, size, r, progress)
}
