// Adapted from sing-box v1.14.6 transport/wireguard/endpoint.go
// (GPL-3.0-or-later, Copyright (C) SagerNet), to drive amneziawg-go (MIT)
// instead of wireguard-go. Changes are Linker's, under the same licence.

package awg

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// EndpointOptions configure one AmneziaWG tunnel.
type EndpointOptions struct {
	DeviceOptions // its Logger logs the tunnel too
	Dialer        N.Dialer
	PrivateKey    string // base64
	Peers         []PeerOptions
	// Obfuscation are the AmneziaWG device settings as UAPI lines
	// ("jc=4", "h1=1020-1040", ...), already checked.
	Obfuscation []string
	// ResolvePeer turns a peer's server name into addresses.
	ResolvePeer func(domain string) ([]netip.Addr, error)
}

type PeerOptions struct {
	Endpoint                    M.Socksaddr
	PublicKey                   string // base64
	PreSharedKey                string // base64
	AllowedIPs                  []netip.Prefix
	PersistentKeepaliveInterval uint16
}

type Endpoint struct {
	options     EndpointOptions
	peers       []peerConfig
	tunDevice   Device
	device      *device.Device
	stateAccess sync.Mutex
}

type peerConfig struct {
	destination     M.Socksaddr
	endpoint        netip.AddrPort
	publicKeyHex    string
	preSharedKeyHex string
	allowedIPs      []netip.Prefix
	keepalive       uint16
}

func hexKey(name, b64 string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", E.Cause(err, "decode ", name)
	}
	if len(b) != 32 {
		return "", E.New(name, ": ", len(b), " bytes, want 32")
	}
	return hex.EncodeToString(b), nil
}

func NewEndpoint(options EndpointOptions) (*Endpoint, error) {
	if options.PrivateKey == "" {
		return nil, E.New("missing private key")
	}
	if _, err := hexKey("private key", options.PrivateKey); err != nil {
		return nil, err
	}
	if len(options.Peers) == 0 {
		return nil, E.New("missing peers")
	}
	var peers []peerConfig
	for i, raw := range options.Peers {
		peer := peerConfig{allowedIPs: raw.AllowedIPs, keepalive: raw.PersistentKeepaliveInterval}
		if raw.Endpoint.Addr.IsValid() {
			peer.endpoint = raw.Endpoint.AddrPort()
		} else if raw.Endpoint.IsDomain() {
			peer.destination = raw.Endpoint
		}
		var err error
		if peer.publicKeyHex, err = hexKey(fmt.Sprint("public key of peer ", i), raw.PublicKey); err != nil {
			return nil, err
		}
		if raw.PreSharedKey != "" {
			if peer.preSharedKeyHex, err = hexKey(fmt.Sprint("pre-shared key of peer ", i), raw.PreSharedKey); err != nil {
				return nil, err
			}
		}
		if len(raw.AllowedIPs) == 0 {
			return nil, E.New("missing allowed ips for peer ", i)
		}
		peers = append(peers, peer)
	}
	if options.MTU == 0 {
		options.MTU = 1408
	}
	tunDevice, err := NewDevice(options.DeviceOptions)
	if err != nil {
		return nil, E.Cause(err, "create AmneziaWG device")
	}
	return &Endpoint{options: options, peers: peers, tunDevice: tunDevice}, nil
}

// HasDomainPeer is true when a peer's server is a name: such a tunnel
// starts once DNS works (sing-box's post-start stage).
func (e *Endpoint) HasDomainPeer() bool {
	return common.Any(e.peers, func(p peerConfig) bool { return p.destination.IsDomain() })
}

// Start brings the tunnel up: peers named by domain are resolved now
// (the first address is used; a change is picked up on the next start).
func (e *Endpoint) Start() error {
	e.stateAccess.Lock()
	defer e.stateAccess.Unlock()
	for i := range e.peers {
		p := &e.peers[i]
		if !p.destination.IsDomain() {
			continue
		}
		addrs, err := e.options.ResolvePeer(p.destination.Fqdn)
		if err != nil {
			return E.Cause(err, "resolve ", p.destination.Fqdn)
		}
		if len(addrs) == 0 {
			return E.New("resolve ", p.destination.Fqdn, ": no address")
		}
		p.endpoint = netip.AddrPortFrom(addrs[0], p.destination.Port)
	}
	destination := M.Socksaddr{Addr: netip.IPv4Unspecified()}
	if len(e.peers) == 1 && e.peers[0].endpoint.IsValid() {
		destination = M.SocksaddrFromNetIP(e.peers[0].endpoint)
	}
	bind := newClientBind(e.options.Context, e.options.Logger, e.options.Dialer, destination)
	if err := e.tunDevice.Start(); err != nil {
		return err
	}
	log := &device.Logger{
		Verbosef: func(format string, args ...any) {
			e.options.Logger.Debug(fmt.Sprintf(strings.ToLower(format), args...))
		},
		Errorf: func(format string, args ...any) {
			e.options.Logger.Error(fmt.Sprintf(strings.ToLower(format), args...))
		},
	}
	wgDevice := device.NewDevice(e.tunDevice, bind, log)
	e.tunDevice.SetDevice(wgDevice)
	if err := wgDevice.IpcSet(e.ipcConfig()); err != nil {
		wgDevice.Close()
		// The configuration holds keys: never in the error.
		return E.Cause(err, "set up AmneziaWG")
	}
	if err := wgDevice.Up(); err != nil {
		wgDevice.Close()
		return E.Cause(err, "start AmneziaWG")
	}
	e.device = wgDevice
	return nil
}

func (e *Endpoint) ipcConfig() string {
	key, _ := hexKey("private key", e.options.PrivateKey)
	var b strings.Builder
	b.WriteString("private_key=" + key)
	for _, line := range e.options.Obfuscation {
		b.WriteString("\n" + line)
	}
	for _, p := range e.peers {
		b.WriteString("\npublic_key=" + p.publicKeyHex)
		if p.endpoint.IsValid() {
			b.WriteString("\nendpoint=" + p.endpoint.String())
		}
		if p.preSharedKeyHex != "" {
			b.WriteString("\npreshared_key=" + p.preSharedKeyHex)
		}
		for _, ip := range p.allowedIPs {
			b.WriteString("\nallowed_ip=" + ip.String())
		}
		if p.keepalive > 0 {
			b.WriteString("\npersistent_keepalive_interval=" + strconv.Itoa(int(p.keepalive)))
		}
	}
	return b.String()
}

func (e *Endpoint) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	if !destination.Addr.IsValid() {
		return nil, E.Cause(os.ErrInvalid, "invalid non-IP destination")
	}
	return e.tunDevice.DialContext(ctx, network, destination)
}

func (e *Endpoint) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	if !destination.Addr.IsValid() {
		return nil, E.Cause(os.ErrInvalid, "invalid non-IP destination")
	}
	return e.tunDevice.ListenPacket(ctx, destination)
}

func (e *Endpoint) Close() error {
	e.stateAccess.Lock()
	defer e.stateAccess.Unlock()
	if e.device != nil {
		e.device.Close() // closes the tun device too
		e.device = nil
		return nil
	}
	return e.tunDevice.Close()
}

// BindUpdate reopens the UDP socket after a network change.
func (e *Endpoint) BindUpdate() error {
	e.stateAccess.Lock()
	defer e.stateAccess.Unlock()
	if e.device == nil {
		return nil
	}
	return e.device.BindUpdate()
}
