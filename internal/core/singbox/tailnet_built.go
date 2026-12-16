//go:build with_tailscale && with_gvisor

package singbox

// tailnetBuilt: this build has the Tailscale endpoint (with_tailscale; it
// needs with_gvisor).
const tailnetBuilt = true
