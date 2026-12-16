package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strings"
	"time"
)

// Tailnet is implemented by cores that can run the embedded Tailscale
// endpoint (profile tailscale). Peers are named by StableID, tailnet
// address, MagicDNS name (full or first label) or host name (FindPeer).
type Tailnet interface {
	// TailnetStatus is the endpoint's latest state. ErrNoTailnet when the
	// running config has no tailnet.
	TailnetStatus(ctx context.Context) (TailnetStatus, error)
	// TailnetSetExitNode uses peer as exit node, live; "" stops using one.
	TailnetSetExitNode(ctx context.Context, peer string) error
	// TailnetLogout logs this node out; the endpoint then waits for a new
	// login (TailnetStatus.AuthURL).
	TailnetLogout(ctx context.Context) error
}

// TailnetCapability is implemented by cores that say whether their build
// can run a tailnet at all.
type TailnetCapability interface {
	SupportsTailnet() bool
}

// Taildrop is implemented by cores whose tailnet can receive and send
// files (Taildrop). Received files are in the endpoint's Taildrop folder.
type Taildrop interface {
	TaildropInbox(ctx context.Context) (TaildropInbox, error)
	// TaildropOpen opens a received file by name. ctx bounds the open
	// and, for a file streamed from the helper, the reading too.
	TaildropOpen(ctx context.Context, name string) (io.ReadCloser, int64, error)
	TaildropDelete(name string) error
	// TaildropCancel stops receiving name from sender (a StableID).
	TaildropCancel(sender, name string) error
	// TaildropSend sends size bytes of r as name to peer (FindPeer),
	// calling progress with the bytes sent so far.
	TaildropSend(ctx context.Context, peer, name string, size int64, r io.Reader, progress func(int64)) error
}

// ErrNoTailnet means the running config has no tailnet.
var ErrNoTailnet = errors.New("the running config has no tailnet")

// ErrTailnetUnsupported means the core in use cannot drive a tailnet (or
// Taildrop): an older Linker Helper, or another core.
var ErrTailnetUnsupported = errors.New("this core cannot drive a tailnet")

// Backend states (TailnetStatus.State), as Tailscale names them.
const (
	TailnetNoState          = "NoState"
	TailnetNeedsLogin       = "NeedsLogin"
	TailnetNeedsMachineAuth = "NeedsMachineAuth"
	TailnetStopped          = "Stopped"
	TailnetStarting         = "Starting"
	TailnetRunning          = "Running"
)

// TailnetStatus is the endpoint's state.
type TailnetStatus struct {
	// Policy is the endpoint's tag: the tailnet's policy name.
	Policy string `json:"policy"`
	State  string `json:"state"`
	// AuthURL is where to log in, while State is NeedsLogin.
	AuthURL string `json:"auth_url,omitempty"`
	// Tailnet is the tailnet's name; MagicDNSSuffix its DNS suffix
	// (without dots around it).
	Tailnet        string        `json:"tailnet,omitempty"`
	MagicDNSSuffix string        `json:"magic_dns_suffix,omitempty"`
	Self           *TailnetPeer  `json:"self,omitempty"`
	ExitNode       *TailnetPeer  `json:"exit_node,omitempty"`
	Peers          []TailnetPeer `json:"peers,omitempty"`
	// KeyAuth says the node logged in with an auth key.
	KeyAuth       bool `json:"key_auth,omitempty"`
	CanShareFiles bool `json:"can_share_files,omitempty"`
	// Files waiting in the Taildrop inbox, and transfers in progress.
	WaitingFiles   int `json:"waiting_files,omitempty"`
	ReceivingFiles int `json:"receiving_files,omitempty"`
	// Updated is when the endpoint last reported a change.
	Updated time.Time `json:"updated"`
}

// TailnetPeer is one node of the tailnet.
type TailnetPeer struct {
	ID       string   `json:"id"` // StableID
	HostName string   `json:"host_name,omitempty"`
	DNSName  string   `json:"dns_name,omitempty"` // without the final dot
	OS       string   `json:"os,omitempty"`
	IPs      []string `json:"ips,omitempty"`
	Owner    string   `json:"owner,omitempty"` // the user's login name
	Online   bool     `json:"online,omitempty"`
	// ExitNode: this node uses the peer as exit node now. ExitNodeOption:
	// the peer offers to be one.
	ExitNode        bool      `json:"exit_node,omitempty"`
	ExitNodeOption  bool      `json:"exit_node_option,omitempty"`
	Active          bool      `json:"active,omitempty"`
	CanReceiveFiles bool      `json:"can_receive_files,omitempty"`
	Expired         bool      `json:"expired,omitempty"`
	LastSeen        time.Time `json:"last_seen,omitzero"`
}

// Name is the peer's short name: the first label of its MagicDNS name,
// else its host name.
func (p TailnetPeer) Name() string {
	if n, _, _ := strings.Cut(p.DNSName, "."); n != "" {
		return n
	}
	return p.HostName
}

// TaildropInbox is what the Taildrop folder holds.
type TaildropInbox struct {
	Files     []TaildropFile      `json:"files"`
	Receiving []TaildropReceiving `json:"receiving,omitempty"`
}

// TaildropFile is a received file.
type TaildropFile struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Sender   string    `json:"sender,omitempty"` // the sender's name
	Modified time.Time `json:"modified,omitzero"`
}

// TaildropReceiving is a file being received.
type TaildropReceiving struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Received int64  `json:"received"`
	SenderID string `json:"sender_id"`
	Sender   string `json:"sender,omitempty"`
}

// PeerError is a peer name FindPeer could not use; Code is
// "peer_unknown", "peer_ambiguous" or "not_exit_node".
type PeerError struct {
	Peer, Code string
	Matches    []string // peer_ambiguous: the names it matches
}

func (e *PeerError) Error() string {
	switch e.Code {
	case "peer_ambiguous":
		return fmt.Sprintf("tailnet peer %q is ambiguous: %s; use its address", e.Peer, strings.Join(e.Matches, ", "))
	case "not_exit_node":
		return fmt.Sprintf("tailnet peer %q does not offer to be an exit node", e.Peer)
	}
	return fmt.Sprintf("no tailnet peer %q", e.Peer)
}

// FindPeer finds the peer called name: by StableID, tailnet address,
// MagicDNS name (with or without the final dot, full or its first label)
// or host name, ignoring case. A name two peers share is an error.
func FindPeer(peers []TailnetPeer, name string) (TailnetPeer, error) {
	key := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if key == "" {
		return TailnetPeer{}, &PeerError{Peer: name, Code: "peer_unknown"}
	}
	if a, err := netip.ParseAddr(key); err == nil {
		for _, p := range peers {
			for _, ip := range p.IPs {
				if b, err := netip.ParseAddr(ip); err == nil && b.Unmap() == a.Unmap() {
					return p, nil
				}
			}
		}
		return TailnetPeer{}, &PeerError{Peer: name, Code: "peer_unknown"}
	}
	for _, p := range peers {
		if p.ID == name || strings.EqualFold(p.DNSName, key) {
			return p, nil
		}
	}
	var found []TailnetPeer
	for _, p := range peers {
		if strings.EqualFold(p.Name(), key) || strings.EqualFold(p.HostName, key) {
			found = append(found, p)
		}
	}
	switch len(found) {
	case 0:
		return TailnetPeer{}, &PeerError{Peer: name, Code: "peer_unknown"}
	case 1:
		return found[0], nil
	}
	e := &PeerError{Peer: name, Code: "peer_ambiguous"}
	for _, p := range found {
		e.Matches = append(e.Matches, p.DNSName)
	}
	return TailnetPeer{}, e
}

// TailscaleEnv are the environment variables the Tailscale library reads
// when its own settings are empty (an auth key, a control server).
// ClearTailscaleEnv removes them, so only the profile and the key Linker
// passes decide which tailnet a node joins.
var TailscaleEnv = []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CONTROL_URL"}

// ClearTailscaleEnv unsets TailscaleEnv in this process.
func ClearTailscaleEnv() {
	for _, k := range TailscaleEnv {
		_ = os.Unsetenv(k)
	}
}
