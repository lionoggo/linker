package node

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// FormatWireGuard is a WireGuard .conf file ([Interface] and [Peer]).
const FormatWireGuard = "wireguard"

// looksLikeWireGuardConf is true when the first section of body is
// [Interface], as in a wg-quick or AmneziaWG .conf file.
func looksLikeWireGuardConf(body []byte) bool {
	sc := bufio.NewScanner(bytes.NewReader(body))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		return strings.EqualFold(line, "[Interface]")
	}
	return false
}

// parseWireGuardConf reads a wg-quick or AmneziaWG .conf: one line with
// each [Peer]. AmneziaWG's settings (1.0, 2.0, 3.x) make it an AmneziaWG
// line; a file that uses 1.5's J1-J3 or Itime is reported as skipped.
func parseWireGuardConf(body []byte) (*ImportResult, error) {
	type section struct {
		name string
		kv   [][2]string
	}
	var secs []section
	sc := bufio.NewScanner(bytes.NewReader(body))
	for ln := 1; sc.Scan(); ln++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			secs = append(secs, section{name: strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))})
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || len(secs) == 0 {
			return nil, fmt.Errorf("wireguard configuration, line %d: expected key = value", ln)
		}
		secs[len(secs)-1].kv = append(secs[len(secs)-1].kv, [2]string{strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("wireguard configuration: %w", err)
	}

	w := &WireGuard{}
	amnezia := &Amnezia{}
	var amneziaErr error
	n := &Node{Type: TypeWireGuard, WireGuard: w}
	for _, s := range secs {
		switch s.name {
		case "interface":
			for _, kv := range s.kv {
				k, v := kv[0], kv[1]
				switch {
				case k == "privatekey":
					w.PrivateKey = v
				case k == "address":
					w.LocalAddress = append(w.LocalAddress, splitList(v)...)
				case k == "mtu":
					w.MTU, _ = strconv.Atoi(v)
				case isAmneziaKey(k):
					if err := amnezia.set(k, v); err != nil && amneziaErr == nil {
						amneziaErr = err
					}
				}
				// DNS, ListenPort, Table, PreUp/PostUp...: wg-quick's
				// own settings, not the tunnel's.
			}
		case "peer":
			var p WireGuardPeer
			for _, kv := range s.kv {
				k, v := kv[0], kv[1]
				switch k {
				case "publickey":
					p.PublicKey = v
				case "presharedkey":
					p.PreSharedKey = v
				case "allowedips":
					p.AllowedIPs = append(p.AllowedIPs, splitList(v)...)
				case "endpoint":
					host, port, err := net.SplitHostPort(v)
					if err != nil {
						return nil, fmt.Errorf("wireguard configuration: endpoint %q: %w", v, err)
					}
					p.Server = host
					if p.Port, err = strconv.Atoi(port); err != nil {
						return nil, fmt.Errorf("wireguard configuration: endpoint %q: bad port", v)
					}
				}
			}
			w.Peers = append(w.Peers, p)
		}
	}
	if len(w.Peers) == 0 {
		return nil, fmt.Errorf("wireguard configuration has no [Peer]")
	}
	// The node's server is the first peer with an endpoint; peers at the
	// same place leave theirs empty.
	for _, p := range w.Peers {
		if p.Server != "" {
			n.Server, n.Port = p.Server, p.Port
			break
		}
	}
	if n.Server == "" {
		return nil, fmt.Errorf("wireguard configuration: no [Peer] has an Endpoint")
	}
	for i := range w.Peers {
		if w.Peers[i].Server == n.Server && w.Peers[i].Port == n.Port {
			w.Peers[i].Server, w.Peers[i].Port = "", 0
		}
	}
	label := net.JoinHostPort(n.Server, strconv.Itoa(n.Port))
	res := &ImportResult{Format: FormatWireGuard}
	if amneziaErr != nil {
		if code := skipCode(amneziaErr); code != "" {
			res.Skipped = append(res.Skipped, SkippedItem{Item: label, Code: code, Reason: amneziaErr.Error()})
			return res, nil
		}
		return nil, fmt.Errorf("wireguard configuration: %w", amneziaErr)
	}
	n.Name = "WireGuard " + label
	if !amnezia.Plain() {
		w.Amnezia = amnezia
		n.Name = "AmneziaWG " + label
	}
	if err := n.Validate(); err != nil {
		return nil, fmt.Errorf("wireguard configuration: %w", err)
	}
	res.Nodes = append(res.Nodes, *n)
	return res, nil
}
