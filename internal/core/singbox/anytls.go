package singbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"strings"

	anytls "github.com/anytls/sing-anytls"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/dialer"
	"github.com/sagernet/sing-box/common/tls"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/common/uot"

	"github.com/chenhg5/linker/internal/core"
)

// anyTLSOptions is sing-box's AnyTLS outbound plus the SHA-256 of the
// server's certificate (hex, as Clash's "fingerprint" gives it). sing-box
// 1.14 pins only a public key; 1.15 has tls.certificate_sha256, which
// replaces this outbound when Linker moves to it.
type anyTLSOptions struct {
	option.AnyTLSOutboundOptions
	CertificateSHA256 []string `json:"certificate_sha256"`
}

func registerAnyTLS(registry *outbound.Registry) {
	outbound.Register[anyTLSOptions](registry, core.TypeAnyTLS, newAnyTLS)
}

// pinnedAnyTLS is sing-box's AnyTLS client with the server's certificate
// checked against its pin in place of the usual verification (the chain
// and the server name): a line whose server has its own certificate, and
// a cover SNI (such as addons.mozilla.org), connects the way mihomo
// connects it. The handshake still proves the server holds that
// certificate's key.
type pinnedAnyTLS struct {
	outbound.Adapter
	ctx     context.Context
	logger  log.ContextLogger
	server  M.Socksaddr
	dialer  tls.Dialer
	pins    [][]byte
	options anytls.ClientConfig
	client  *anytls.Client
	uot     *uot.Client
}

func newAnyTLS(ctx context.Context, _ adapter.Router, logger log.ContextLogger, tag string, options anyTLSOptions) (adapter.Outbound, error) {
	if options.TLS == nil || !options.TLS.Enabled {
		return nil, C.ErrTLSRequired
	}
	if options.DialerOptions.TCPFastOpen {
		return nil, E.New("tcp_fast_open is not supported with anytls outbound")
	}
	if len(options.CertificateSHA256) == 0 {
		return nil, E.New("certificate_sha256 is required")
	}
	if len(options.TLS.Certificate) > 0 || options.TLS.CertificatePath != "" || len(options.TLS.CertificatePublicKeySHA256) > 0 || options.TLS.Reality != nil && options.TLS.Reality.Enabled {
		return nil, E.New("certificate_sha256 cannot be used with another certificate check")
	}
	pins := make([][]byte, 0, len(options.CertificateSHA256))
	for _, s := range options.CertificateSHA256 {
		pin, err := ParseCertificateSHA256(s)
		if err != nil {
			return nil, err
		}
		pins = append(pins, pin)
	}
	// The pin replaces the chain and name check: the TLS client skips
	// them, and dialOut checks the pin before the connection is used.
	tlsOptions := *options.TLS
	tlsOptions.Insecure = true
	tlsConfig, err := tls.NewClientWithOptions(tls.ClientOptions{
		Context:        ctx,
		Logger:         logger,
		ServerAddress:  options.Server,
		Options:        tlsOptions,
		DomainResolver: options.DomainResolver,
	})
	if err != nil {
		return nil, err
	}
	d, err := dialer.NewWithOptions(dialer.Options{
		Context:        ctx,
		Options:        options.DialerOptions,
		RemoteIsDomain: options.ServerIsDomain(),
	})
	if err != nil {
		return nil, err
	}
	a := &pinnedAnyTLS{
		Adapter: outbound.NewAdapterWithDialerOptions(C.TypeAnyTLS, tag, []string{N.NetworkTCP, N.NetworkUDP}, options.DialerOptions),
		ctx:     ctx,
		logger:  logger,
		server:  options.ServerOptions.Build(),
		dialer:  tls.NewDialer(d, tlsConfig),
		pins:    pins,
	}
	a.options = anytls.ClientConfig{
		Password:                 options.Password,
		IdleSessionCheckInterval: options.IdleSessionCheckInterval.Build(),
		IdleSessionTimeout:       options.IdleSessionTimeout.Build(),
		MinIdleSession:           options.MinIdleSession,
		DialOut:                  a.dialOut,
		Logger:                   logger,
	}
	return a, nil
}

// ParseCertificateSHA256 reads a certificate's SHA-256 written in hex, with
// or without colons (openssl x509 -fingerprint -sha256), in either case.
func ParseCertificateSHA256(s string) ([]byte, error) {
	b, err := hex.DecodeString(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
	if err != nil || len(b) != sha256.Size {
		return nil, E.New("certificate_sha256: ", s, " is not a SHA-256 in hex")
	}
	return b, nil
}

func (a *pinnedAnyTLS) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage != adapter.StartStateInitialize {
		return nil
	}
	client, err := anytls.NewClient(a.ctx, a.options)
	if err != nil {
		return err
	}
	scope.Add(client.Close)
	a.client = client
	a.uot = &uot.Client{Dialer: anyTLSStreams(a.client.CreateProxy), Version: uot.Version}
	return nil
}

func (a *pinnedAnyTLS) dialOut(ctx context.Context) (net.Conn, error) {
	conn, err := a.dialer.DialTLSContext(adapter.ContextForMultiplexSession(ctx), a.server)
	if err != nil {
		return nil, err
	}
	if err := verifyPin(a.pins, conn.ConnectionState()); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// verifyPin accepts the connection when the server's (leaf) certificate
// is one of pins, as mihomo's fingerprint and sing-box 1.15's
// certificate_sha256 do.
func verifyPin(pins [][]byte, state tls.ConnectionState) error {
	if len(state.PeerCertificates) == 0 {
		return E.New("the server sent no certificate")
	}
	sum := sha256.Sum256(state.PeerCertificates[0].Raw)
	for _, pin := range pins {
		if bytes.Equal(pin, sum[:]) {
			return nil
		}
	}
	return E.New("the server's certificate does not match the line's fingerprint (its SHA-256 is ", hex.EncodeToString(sum[:]), ")")
}

func (a *pinnedAnyTLS) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	ctx, metadata := adapter.ExtendContext(ctx)
	metadata.Outbound = a.Tag()
	metadata.Destination = destination
	switch N.NetworkName(network) {
	case N.NetworkTCP:
		a.logger.InfoContext(ctx, "outbound connection to ", destination)
		return a.client.CreateProxy(ctx, destination)
	case N.NetworkUDP:
		a.logger.InfoContext(ctx, "outbound UoT packet connection to ", destination)
		return a.uot.DialContext(ctx, network, destination)
	}
	return nil, os.ErrInvalid
}

func (a *pinnedAnyTLS) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	ctx, metadata := adapter.ExtendContext(ctx)
	metadata.Outbound = a.Tag()
	metadata.Destination = destination
	a.logger.InfoContext(ctx, "outbound UoT packet connection to ", destination)
	return a.uot.ListenPacket(ctx, destination)
}

// anyTLSStreams dials TCP through AnyTLS streams, for UDP over TCP.
type anyTLSStreams func(ctx context.Context, destination M.Socksaddr) (net.Conn, error)

func (d anyTLSStreams) DialContext(ctx context.Context, _ string, destination M.Socksaddr) (net.Conn, error) {
	return d(ctx, destination)
}

func (d anyTLSStreams) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, os.ErrInvalid
}
