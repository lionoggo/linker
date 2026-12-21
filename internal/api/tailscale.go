package api

import (
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// TailscaleStatus is the embedded tailnet (profile tailscale): how it is
// set up here and, while Linker runs, what the tailnet reports.
type TailscaleStatus struct {
	// Configured: the profile has a tailscale block. Nothing else is set
	// without one, except ProfileRevision.
	Configured bool `json:"configured"`
	// Policy is the tailnet's policy name (TAILNET unless renamed).
	Policy string `json:"policy,omitempty"`
	// Running: the core runs the tailnet now; State and the fields after
	// it come from the tailnet then. State is Tailscale's backend state:
	// NeedsLogin, NeedsMachineAuth, Starting, Running, ...
	Running        bool               `json:"running"`
	State          string             `json:"state,omitempty"`
	AuthURL        string             `json:"auth_url,omitempty"`
	Tailnet        string             `json:"tailnet,omitempty"`
	MagicDNSSuffix string             `json:"magic_dns_suffix,omitempty"`
	Self           *core.TailnetPeer  `json:"self,omitempty"`
	Peers          []core.TailnetPeer `json:"peers,omitempty"`
	// ExitNode is the peer used as exit node now.
	ExitNode *core.TailnetPeer `json:"exit_node,omitempty"`
	// ExitNodeWant is the exit node Linker keeps the tailnet on ("" for
	// none), and ExitNodeFrom where that choice comes from: "profile"
	// (tailscale.exit_node), "chosen" (picked live) or "network_policy".
	ExitNodeWant string `json:"exit_node_want"`
	ExitNodeFrom string `json:"exit_node_from"`
	// ExitNodeError says why ExitNodeWant is not in use, when it is not
	// (an unknown or offline peer); ExitNodeErrorCode is its reason code.
	ExitNodeError     string `json:"exit_node_error,omitempty"`
	ExitNodeErrorCode string `json:"exit_node_error_code,omitempty"`
	// Joined: this computer has a node identity (it logged in before).
	// KeySaved: a login key waits to be used (it is deleted after the
	// first login unless the node is ephemeral).
	Joined   bool `json:"joined"`
	KeySaved bool `json:"key_saved"`
	// ExternalClient is the network interface of a Tailscale app running
	// on this computer, if one is.
	ExternalClient string `json:"external_client,omitempty"`
	// TaildropDir is where received files go.
	TaildropDir string `json:"taildrop_dir,omitempty"`
	// TaildropError is why received files wait in the Linker Helper
	// (enhanced mode: Linker moves them to TaildropDir); TaildropErrorCode
	// is its reason code.
	TaildropError     string `json:"taildrop_error,omitempty"`
	TaildropErrorCode string `json:"taildrop_error_code,omitempty"`
	// Config is the profile's tailscale block as stored (it holds no key),
	// and ProfileRevision the profile it was read from: together they let a
	// client change the block and write it back without losing an edit.
	Config          *profile.Tailscale `json:"config,omitempty"`
	ProfileRevision string             `json:"profile_revision,omitempty"`
	// Error is why the status could not be read from the core.
	Error string `json:"error,omitempty"`
}

// TailscaleLogin is POST /v1/tailscale/login. AuthKey, when set, is kept
// in the secret store (never in the profile or the API's answers) and
// used once; without it the tailnet's login page is returned.
type TailscaleLogin struct {
	AuthKey string `json:"auth_key,omitempty"`
	DryRun  bool   `json:"dry_run,omitempty"`
}

// TailscaleLoginResult says how the login went: State is the tailnet's
// state after it, AuthURL the page to log in at when it still needs one.
type TailscaleLoginResult struct {
	Change
	State   string `json:"state,omitempty"`
	AuthURL string `json:"auth_url,omitempty"`
}

// TailscaleLogout is POST /v1/tailscale/logout.
type TailscaleLogout struct {
	DryRun bool `json:"dry_run,omitempty"`
}

// TailscaleExitNode is PUT /v1/tailscale/exit-node: use Peer (a name,
// MagicDNS name or tailnet address) as exit node, live; "" uses none.
type TailscaleExitNode struct {
	Peer   string `json:"peer"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// TailscaleSet is PUT /v1/tailscale: replace the profile's tailscale block
// with Config, or remove it with Off (the node's identity and a saved key
// stay until a logout). Exactly one of the two is given. ProfileRevision,
// when set, must be the profile's current revision.
type TailscaleSet struct {
	// PreserveExternal changes tun_preserve_tailscale in the same profile
	// transaction. Nil keeps it unchanged for existing clients.
	PreserveExternal *bool              `json:"preserve_external,omitempty"`
	Config           *profile.Tailscale `json:"config,omitempty"`
	Off              bool               `json:"off,omitempty"`
	ProfileRevision  string             `json:"profile_revision,omitempty"`
	DryRun           bool               `json:"dry_run,omitempty"`
}

// TaildropList is GET /v1/taildrop: files received and being received.
type TaildropList struct {
	Dir string `json:"dir"`
	core.TaildropInbox
}

// TaildropFileRequest names a received file (delete) or, with Sender, a
// file being received (cancel).
type TaildropFileRequest struct {
	Name   string `json:"name"`
	Sender string `json:"sender,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
}
