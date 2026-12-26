//go:build with_xhttp

package singbox

// XHTTP through Xray (github.com/xtls/xray-core, MPL-2.0; see NOTICE).
//
// Each linker-xhttp line is one small Xray instance in this process: a
// dispatcher and one VLESS outbound over XHTTP, with TLS or REALITY. The
// line hands Xray each connection directly (xcore.Dial), so there is no
// local port: nothing listens, on loopback or elsewhere, and nothing needs
// a password. Xray reaches the server through the system dialer it is
// given (xhttpSystemDialer), which dials with the line's sing-box dialer:
// detour, interface binding and the domain resolver work as for any line,
// and enhanced mode does not loop the line's own connection back into the
// tunnel.

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/chenhg5/linker/internal/core"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/dialer"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"github.com/sagernet/sing/common/bufio"
	"github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/app/policy"
	"github.com/xtls/xray-core/app/proxyman"
	_ "github.com/xtls/xray-core/app/proxyman/outbound"
	xlog "github.com/xtls/xray-core/common/log"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	xcore "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/vless"
	vlessout "github.com/xtls/xray-core/proxy/vless/outbound"
	"github.com/xtls/xray-core/transport/internet"
	"github.com/xtls/xray-core/transport/internet/reality"
	"github.com/xtls/xray-core/transport/internet/splithttp"
	xtls "github.com/xtls/xray-core/transport/internet/tls"
	"google.golang.org/protobuf/proto"
)

func registerXHTTP(registry *outbound.Registry) {
	outbound.Register[xhttpOptions](registry, core.TypeXHTTP, newXHTTP)
}

// xhttpLine is one linker-xhttp outbound.
type xhttpLine struct {
	outbound.Adapter
	logger   log.ContextLogger
	dialer   N.Dialer
	server   M.Socksaddr
	instance *xcore.Instance

	// conns are the connections to the server Xray holds for the line
	// (its HTTP clients keep them for reuse); Close closes them, as Xray
	// keeps those clients in a map of its own after the instance closes.
	mu     sync.Mutex
	conns  map[*lineConn]struct{}
	closed bool
}

// lineConn is a connection to the line's server, closed with the line.
type lineConn struct {
	net.Conn
	line *xhttpLine
	once sync.Once
}

func (c *lineConn) Close() error {
	c.once.Do(func() {
		c.line.mu.Lock()
		delete(c.line.conns, c)
		c.line.mu.Unlock()
	})
	return c.Conn.Close()
}

// dialServer dials for Xray, through the line's sing-box dialer.
func (l *xhttpLine) dialServer(ctx context.Context, network string, addr M.Socksaddr) (net.Conn, error) {
	conn, err := l.dialer.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		conn.Close()
		return nil, net.ErrClosed
	}
	c := &lineConn{Conn: conn, line: l}
	l.conns[c] = struct{}{}
	return c, nil
}

func newXHTTP(ctx context.Context, _ adapter.Router, logger log.ContextLogger, tag string, opt xhttpOptions) (adapter.Outbound, error) {
	cfg, err := xrayConfig(opt)
	if err != nil {
		return nil, E.Cause(err, "xhttp")
	}
	d, err := dialer.New(ctx, opt.DialerOptions, opt.ServerIsDomain())
	if err != nil {
		return nil, err
	}
	inst, err := xcore.New(cfg)
	if err != nil {
		return nil, E.Cause(err, "xhttp: start xray")
	}
	return &xhttpLine{
		Adapter:  outbound.NewAdapterWithDialerOptions(core.TypeXHTTP, tag, []string{N.NetworkTCP, N.NetworkUDP}, opt.DialerOptions),
		logger:   logger,
		dialer:   d,
		server:   opt.ServerOptions.Build(),
		instance: inst,
		conns:    map[*lineConn]struct{}{},
	}, nil
}

func (l *xhttpLine) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage != adapter.StartStateStart {
		return nil
	}
	xhttpLines.add(l)
	if err := l.instance.Start(); err != nil {
		l.Close()
		return E.Cause(err, "xhttp: start xray")
	}
	// sing-box closes what a component adds to its scope.
	scope.Add(l.Close)
	return nil
}

// Close stops the line's Xray and closes its connections to the server.
func (l *xhttpLine) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	l.mu.Unlock()
	xhttpLines.remove(l)
	err := l.instance.Close()
	l.mu.Lock()
	conns := make([]*lineConn, 0, len(l.conns))
	for c := range l.conns {
		conns = append(conns, c)
	}
	l.mu.Unlock()
	for _, c := range conns {
		c.Close()
	}
	return err
}

// lineKey carries the line a connection belongs to down into Xray, to
// xhttpSystemDialer.
type lineKey struct{}

func (l *xhttpLine) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	ctx, metadata := adapter.ExtendContext(ctx)
	metadata.Outbound = l.Tag()
	metadata.Destination = destination
	var dest xnet.Destination
	switch N.NetworkName(network) {
	case N.NetworkTCP:
		l.logger.InfoContext(ctx, "outbound connection to ", destination)
		dest = xnet.TCPDestination(xrayAddress(destination), xnet.Port(destination.Port))
	case N.NetworkUDP:
		l.logger.InfoContext(ctx, "outbound packet connection to ", destination)
		dest = xnet.UDPDestination(xrayAddress(destination), xnet.Port(destination.Port))
	default:
		return nil, E.Extend(N.ErrUnknownNetwork, network)
	}
	return xcore.Dial(context.WithValue(ctx, lineKey{}, l), l.instance, dest)
}

func (l *xhttpLine) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	conn, err := l.DialContext(ctx, N.NetworkUDP, destination)
	if err != nil {
		return nil, err
	}
	// Packets go to the destination the connection was opened for, as
	// with sing-box's own VLESS outbound without XUDP.
	return bufio.NewUnbindPacketConnWithAddr(conn, destination), nil
}

func xrayAddress(a M.Socksaddr) xnet.Address {
	if a.IsFqdn() {
		return xnet.DomainAddress(a.Fqdn)
	}
	return xnet.IPAddress(a.Addr.AsSlice())
}

// xhttpLines are the running lines, for the system dialer.
var xhttpLines = &lineSet{}

type lineSet struct {
	mu    sync.Mutex
	lines []*xhttpLine
}

func (s *lineSet) add(l *xhttpLine) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, l)
}

func (s *lineSet) remove(l *xhttpLine) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, x := range s.lines {
		if x == l {
			s.lines = append(s.lines[:i], s.lines[i+1:]...)
			return
		}
	}
}

func (s *lineSet) newest() *xhttpLine {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.lines) == 0 {
		return nil
	}
	return s.lines[len(s.lines)-1]
}

// find is the line whose server is dest, newest first, for dials whose
// context lost the line (an HTTP client's own connection, say).
func (s *lineSet) find(dest M.Socksaddr) *xhttpLine {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.lines) - 1; i >= 0; i-- {
		if l := s.lines[i]; l.server == dest {
			return l
		}
	}
	return nil
}

var errNoLine = errors.New("xhttp: no line for this server connection")

// xhttpFallbackDial, when set (by tests only), dials what no line asked
// for. Linker itself never lets Xray dial on its own.
var xhttpFallbackDial func(ctx context.Context, network, addr string) (net.Conn, error)

// xhttpSystemDialer is the only way Xray reaches the network in this
// process: through the sing-box dialer of the line that asked.
type xhttpSystemDialer struct{}

func (xhttpSystemDialer) Dial(ctx context.Context, _ xnet.Address, dest xnet.Destination, _ *internet.SocketConfig) (net.Conn, error) {
	addr := M.ParseSocksaddrHostPort(dest.Address.String(), uint16(dest.Port))
	l, _ := ctx.Value(lineKey{}).(*xhttpLine)
	if l == nil {
		l = xhttpLines.find(addr)
	}
	if l == nil {
		if xhttpFallbackDial != nil {
			return xhttpFallbackDial(ctx, dest.Network.SystemString(), dest.NetAddr())
		}
		return nil, errNoLine
	}
	network := N.NetworkTCP
	if dest.Network == xnet.Network_UDP {
		network = N.NetworkUDP
	}
	return l.dialServer(ctx, network, addr)
}

func (xhttpSystemDialer) DestIpAddress() net.IP { return nil }

func init() {
	internet.UseAlternativeSystemDialer(xhttpSystemDialer{})
	// Xray logs to stdout unless told otherwise: its warnings and errors
	// go to the core's log at debug level instead (a failing connection
	// also fails in sing-box, which logs it as for any line), the rest
	// nowhere.
	xlog.RegisterHandler(xhttpLogHandler{})
}

type xhttpLogHandler struct{}

func (xhttpLogHandler) Handle(msg xlog.Message) {
	m, ok := msg.(*xlog.GeneralMessage)
	if !ok || m.Severity > xlog.Severity_Warning {
		return
	}
	if l := xhttpLines.newest(); l != nil {
		l.logger.Debug("xray: ", m.Content)
	}
}

// xrayConfig is the Xray instance of one line.
func xrayConfig(opt xhttpOptions) (*xcore.Config, error) {
	if opt.Transport.Type != "" && opt.Transport.Type != "xhttp" {
		return nil, fmt.Errorf("transport %q, want xhttp", opt.Transport.Type)
	}
	if opt.Server == "" || opt.ServerPort == 0 {
		return nil, errors.New("missing server")
	}
	if opt.UUID == "" {
		return nil, errors.New("missing uuid")
	}
	transport, err := xhttpTransport(opt.Transport)
	if err != nil {
		return nil, err
	}
	stream := &internet.StreamConfig{
		ProtocolName: "splithttp",
		TransportSettings: []*internet.TransportConfig{{
			ProtocolName: "splithttp",
			Settings:     serial.ToTypedMessage(transport),
		}},
	}
	if t := opt.TLS; t != nil && t.Enabled {
		sec, err := xraySecurity(t)
		if err != nil {
			return nil, err
		}
		stream.SecurityType = serial.GetMessageType(sec)
		stream.SecuritySettings = []*serial.TypedMessage{serial.ToTypedMessage(sec)}
	}
	var addr *xnet.IPOrDomain
	if ip := net.ParseIP(opt.Server); ip != nil {
		addr = xnet.NewIPOrDomain(xnet.IPAddress(ip))
	} else {
		addr = xnet.NewIPOrDomain(xnet.DomainAddress(opt.Server))
	}
	vlessCfg := &vlessout.Config{Vnext: &protocol.ServerEndpoint{
		Address: addr,
		Port:    uint32(opt.ServerPort),
		User: &protocol.User{Account: serial.ToTypedMessage(&vless.Account{
			Id:         opt.UUID,
			Encryption: "none",
		})},
	}}
	apps := []*serial.TypedMessage{
		serial.ToTypedMessage(&dispatcher.Config{}),
		serial.ToTypedMessage(&proxyman.OutboundConfig{}),
	}
	if xhttpLowMemory {
		apps = append(apps, serial.ToTypedMessage(&policy.Config{Level: map[uint32]*policy.Policy{
			0: {Buffer: &policy.Policy_Buffer{Connection: xhttpLowMemoryBuffer}},
		}}))
	}
	return &xcore.Config{
		App: apps,
		Outbound: []*xcore.OutboundHandlerConfig{{
			Tag:            "xhttp",
			SenderSettings: serial.ToTypedMessage(&proxyman.SenderConfig{StreamSettings: stream}),
			ProxySettings:  serial.ToTypedMessage(vlessCfg),
		}},
	}, nil
}

// xraySecurity is the line's TLS or REALITY as Xray takes it.
func xraySecurity(t *option.OutboundTLSOptions) (proto.Message, error) {
	fp := "chrome" // Xray's default; REALITY needs one
	if t.UTLS != nil && t.UTLS.Enabled && t.UTLS.Fingerprint != "" {
		fp = strings.ToLower(t.UTLS.Fingerprint)
	}
	if xtls.GetFingerprint(fp) == nil {
		fp = "chrome"
	}
	if r := t.Reality; r != nil && r.Enabled {
		pub, err := base64.RawURLEncoding.DecodeString(r.PublicKey)
		if err != nil || len(pub) != 32 {
			return nil, errors.New("reality: invalid public key")
		}
		if len(r.ShortID) > 16 {
			return nil, errors.New("reality: short id too long")
		}
		sid := make([]byte, 8)
		if _, err := hex.Decode(sid, []byte(r.ShortID)); err != nil {
			return nil, errors.New("reality: invalid short id")
		}
		return &reality.Config{
			Fingerprint: fp,
			ServerName:  t.ServerName,
			PublicKey:   pub,
			ShortId:     sid,
			SpiderX:     "/",
			SpiderY:     make([]int64, 10),
		}, nil
	}
	c := &xtls.Config{
		ServerName:    t.ServerName,
		AllowInsecure: t.Insecure,
		NextProtocol:  t.ALPN,
		Fingerprint:   fp,
	}
	if e := t.ECH; e != nil && e.Enabled && len(e.Config) > 0 {
		var lines []string
		for _, s := range e.Config {
			if !strings.HasPrefix(strings.TrimSpace(s), "-----") {
				lines = append(lines, strings.TrimSpace(s))
			}
		}
		c.EchConfigList = strings.Join(lines, "")
	}
	return c, nil
}

// xrayRange is Xray's Int32Range: 5 or "5" or "1-10".
type xrayRange struct{ From, To int32 }

func (r *xrayRange) UnmarshalJSON(b []byte) error {
	var n int32
	if err := json.Unmarshal(b, &n); err == nil {
		r.From, r.To = n, n
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return errors.New("want a number or a range such as \"1-10\"")
	}
	s = strings.TrimSpace(s)
	lo, hi := s, s
	// The dash between the bounds, not a leading minus.
	if i := strings.Index(s[min(1, len(s)):], "-"); i >= 0 {
		lo, hi = s[:i+1], s[i+2:]
	}
	a, err1 := strconv.ParseInt(strings.TrimSpace(lo), 10, 32)
	b2, err2 := strconv.ParseInt(strings.TrimSpace(hi), 10, 32)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("bad range %q", s)
	}
	r.From, r.To = int32(min(a, b2)), int32(max(a, b2))
	return nil
}

func (r xrayRange) build() *splithttp.RangeConfig {
	return &splithttp.RangeConfig{From: r.From, To: r.To}
}

// xhttpExtra are the settings of Xray's xhttp "extra", with its names.
type xhttpExtra struct {
	Headers              map[string]string `json:"headers"`
	XPaddingBytes        xrayRange         `json:"xPaddingBytes"`
	XPaddingObfsMode     bool              `json:"xPaddingObfsMode"`
	XPaddingKey          string            `json:"xPaddingKey"`
	XPaddingHeader       string            `json:"xPaddingHeader"`
	XPaddingPlacement    string            `json:"xPaddingPlacement"`
	XPaddingMethod       string            `json:"xPaddingMethod"`
	UplinkHTTPMethod     string            `json:"uplinkHTTPMethod"`
	SessionPlacement     string            `json:"sessionPlacement"`
	SessionKey           string            `json:"sessionKey"`
	SeqPlacement         string            `json:"seqPlacement"`
	SeqKey               string            `json:"seqKey"`
	UplinkDataPlacement  string            `json:"uplinkDataPlacement"`
	UplinkDataKey        string            `json:"uplinkDataKey"`
	UplinkChunkSize      xrayRange         `json:"uplinkChunkSize"`
	NoGRPCHeader         bool              `json:"noGRPCHeader"`
	NoSSEHeader          bool              `json:"noSSEHeader"`
	ScMaxEachPostBytes   xrayRange         `json:"scMaxEachPostBytes"`
	ScMinPostsIntervalMs xrayRange         `json:"scMinPostsIntervalMs"`
	ScMaxBufferedPosts   int64             `json:"scMaxBufferedPosts"`
	ScStreamUpServerSecs xrayRange         `json:"scStreamUpServerSecs"`
	Xmux                 xmuxExtra         `json:"xmux"`
}

// xmuxExtra are XHTTP's connection reuse settings.
type xmuxExtra struct {
	MaxConcurrency   xrayRange `json:"maxConcurrency"`
	MaxConnections   xrayRange `json:"maxConnections"`
	CMaxReuseTimes   xrayRange `json:"cMaxReuseTimes"`
	HMaxRequestTimes xrayRange `json:"hMaxRequestTimes"`
	HMaxReusableSecs xrayRange `json:"hMaxReusableSecs"`
	HKeepAlivePeriod int64     `json:"hKeepAlivePeriod"`
}

// xhttpTransport builds the transport as Xray's own config loader would
// (infra/conf SplitHTTPConfig.Build), which Linker does not link: it
// would pull in every Xray protocol.
func xhttpTransport(t xhttpTransportOptions) (*splithttp.Config, error) {
	var c xhttpExtra
	if len(t.Extra) > 0 {
		b, err := json.Marshal(t.Extra)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("xhttp extra: %w", err)
		}
	}
	for k, v := range t.Headers {
		if c.Headers == nil {
			c.Headers = map[string]string{}
		}
		c.Headers[k] = v
	}
	for k := range c.Headers {
		if strings.EqualFold(k, "host") {
			delete(c.Headers, k) // the transport's host wins, as in Xray
		}
	}
	mode := t.Mode
	switch mode {
	case "":
		mode = "auto"
	case "auto", "packet-up", "stream-up", "stream-one":
	default:
		return nil, fmt.Errorf("xhttp: unsupported mode %q", mode)
	}
	if c.XPaddingBytes != (xrayRange{}) && (c.XPaddingBytes.From <= 0 || c.XPaddingBytes.To <= 0) {
		return nil, errors.New("xhttp: xPaddingBytes cannot be disabled")
	}
	def := func(s *string, v string) {
		if *s == "" {
			*s = v
		}
	}
	def(&c.XPaddingKey, "x_padding")
	def(&c.XPaddingHeader, "X-Padding")
	def(&c.XPaddingPlacement, "queryInHeader")
	def(&c.XPaddingMethod, "repeat-x")
	def(&c.UplinkDataPlacement, splithttp.PlacementAuto)
	def(&c.UplinkHTTPMethod, "POST")
	c.UplinkHTTPMethod = strings.ToUpper(c.UplinkHTTPMethod)
	if c.UplinkHTTPMethod == "GET" && mode != "packet-up" {
		return nil, errors.New("xhttp: uplinkHTTPMethod can be GET only in packet-up mode")
	}
	switch c.UplinkDataPlacement {
	case splithttp.PlacementAuto, splithttp.PlacementBody:
	case splithttp.PlacementCookie, splithttp.PlacementHeader:
		if mode != "packet-up" {
			return nil, fmt.Errorf("xhttp: uplinkDataPlacement %s works only in packet-up mode", c.UplinkDataPlacement)
		}
	default:
		return nil, fmt.Errorf("xhttp: unsupported uplinkDataPlacement %q", c.UplinkDataPlacement)
	}
	def(&c.SessionPlacement, "path")
	def(&c.SeqPlacement, "path")
	placementKey := func(placement string, key *string, cookieOrQuery, header string) {
		if placement == "path" || *key != "" {
			return
		}
		switch placement {
		case "cookie", "query":
			*key = cookieOrQuery
		case "header":
			*key = header
		}
	}
	placementKey(c.SessionPlacement, &c.SessionKey, "x_session", "X-Session")
	placementKey(c.SeqPlacement, &c.SeqKey, "x_seq", "X-Seq")
	if c.UplinkDataPlacement != splithttp.PlacementBody && c.UplinkDataKey == "" {
		if c.UplinkDataPlacement == splithttp.PlacementCookie {
			c.UplinkDataKey = "x_data"
		} else {
			c.UplinkDataKey = "X-Data"
		}
	}
	x := c.Xmux
	if x.MaxConnections.To > 0 && x.MaxConcurrency.To > 0 {
		return nil, errors.New("xhttp: xmux maxConnections and maxConcurrency cannot both be set")
	}
	if x == (xmuxExtra{}) {
		// Xray's defaults.
		x.MaxConcurrency = xrayRange{1, 1}
		x.HMaxRequestTimes = xrayRange{600, 900}
		x.HMaxReusableSecs = xrayRange{1800, 3000}
	}
	if xhttpLowMemory && c.ScMaxEachPostBytes == (xrayRange{}) {
		c.ScMaxEachPostBytes = xrayRange{xhttpLowMemoryPost, xhttpLowMemoryPost}
	}
	if _, err := url.Parse(t.Path); err != nil {
		return nil, fmt.Errorf("xhttp: bad path: %w", err)
	}
	return &splithttp.Config{
		Host:                 t.Host,
		Path:                 t.Path,
		Mode:                 mode,
		Headers:              c.Headers,
		XPaddingBytes:        c.XPaddingBytes.build(),
		XPaddingObfsMode:     c.XPaddingObfsMode,
		XPaddingKey:          c.XPaddingKey,
		XPaddingHeader:       c.XPaddingHeader,
		XPaddingPlacement:    c.XPaddingPlacement,
		XPaddingMethod:       c.XPaddingMethod,
		UplinkHTTPMethod:     c.UplinkHTTPMethod,
		SessionPlacement:     c.SessionPlacement,
		SessionKey:           c.SessionKey,
		SeqPlacement:         c.SeqPlacement,
		SeqKey:               c.SeqKey,
		UplinkDataPlacement:  c.UplinkDataPlacement,
		UplinkDataKey:        c.UplinkDataKey,
		UplinkChunkSize:      c.UplinkChunkSize.build(),
		NoGRPCHeader:         c.NoGRPCHeader,
		NoSSEHeader:          c.NoSSEHeader,
		ScMaxEachPostBytes:   c.ScMaxEachPostBytes.build(),
		ScMinPostsIntervalMs: c.ScMinPostsIntervalMs.build(),
		ScMaxBufferedPosts:   c.ScMaxBufferedPosts,
		ScStreamUpServerSecs: c.ScStreamUpServerSecs.build(),
		Xmux: &splithttp.XmuxConfig{
			MaxConcurrency:   x.MaxConcurrency.build(),
			MaxConnections:   x.MaxConnections.build(),
			CMaxReuseTimes:   x.CMaxReuseTimes.build(),
			HMaxRequestTimes: x.HMaxRequestTimes.build(),
			HMaxReusableSecs: x.HMaxReusableSecs.build(),
			HKeepAlivePeriod: x.HKeepAlivePeriod,
		},
	}, nil
}
