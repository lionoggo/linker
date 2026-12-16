package singbox

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
)

type fixedDNS []netip.AddrPort

func (f fixedDNS) AnswersLocalDNS() bool             { return true }
func (f fixedDNS) LocalDNSServers() []netip.AddrPort { return f }

// serveDNS answers every A query with 192.0.2.1, over UDP on 127.0.0.1.
func serveDNS(t *testing.T) netip.AddrPort {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Answer = append(m.Answer, &dns.A{Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.IPv4(192, 0, 2, 1)})
		_ = w.WriteMsg(m)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return netip.MustParseAddrPort(pc.LocalAddr().String())
}

func TestLocalDNSAsksTheNetworksServers(t *testing.T) {
	good := serveDNS(t)
	// A server that does not answer first: the next one does.
	dead := netip.MustParseAddrPort("127.0.0.1:1")
	tr, err := newLocalDNS(context.Background(), log.NewNOPFactory().NewLogger("dns"), "local", option.LocalDNSServerOptions{}, fixedDNS{dead, good})
	if err != nil {
		t.Fatal(err)
	}
	q := new(dns.Msg)
	q.SetQuestion("example.com.", dns.TypeA)
	r, err := tr.Exchange(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Answer) != 1 || r.Answer[0].(*dns.A).A.String() != "192.0.2.1" {
		t.Fatalf("answer %v", r.Answer)
	}
}

func TestLocalDNSWithoutServers(t *testing.T) {
	defer func(d time.Duration) { localDNSWait = d }(localDNSWait)
	localDNSWait = 200 * time.Millisecond
	tr, _ := newLocalDNS(context.Background(), log.NewNOPFactory().NewLogger("dns"), "local", option.LocalDNSServerOptions{}, fixedDNS{})
	q := new(dns.Msg)
	q.SetQuestion("example.com.", dns.TypeA)
	if _, err := tr.Exchange(context.Background(), q); err != errNoLocalDNS {
		t.Fatalf("err = %v", err)
	}
}

// lateDNS knows its servers only after a while, as when the app reports
// the network after the core started.
type lateDNS struct {
	at     time.Time
	server netip.AddrPort
}

func (l lateDNS) AnswersLocalDNS() bool { return true }
func (l lateDNS) LocalDNSServers() []netip.AddrPort {
	if time.Now().Before(l.at) {
		return nil
	}
	return []netip.AddrPort{l.server}
}

func TestLocalDNSWaitsForTheServers(t *testing.T) {
	tr, _ := newLocalDNS(context.Background(), log.NewNOPFactory().NewLogger("dns"), "local", option.LocalDNSServerOptions{},
		lateDNS{at: time.Now().Add(300 * time.Millisecond), server: serveDNS(t)})
	q := new(dns.Msg)
	q.SetQuestion("example.com.", dns.TypeA)
	if _, err := tr.Exchange(context.Background(), q); err != nil {
		t.Fatal(err)
	}
}

// A platform that answers "local" DNS replaces sing-box's: a config with a
// local server builds with it.
func TestLocalDNSReplacesTheLocalServer(t *testing.T) {
	ctx := boxContext(context.Background(), fixedDNS{serveDNS(t)})
	cfg := []byte(`{"dns":{"servers":[{"type":"local","tag":"dns-direct"}]},"outbounds":[{"type":"direct","tag":"DIRECT"}]}`)
	opts, err := parse(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(opts.DNS.Servers) != 1 || opts.DNS.Servers[0].Type != "local" {
		t.Fatalf("servers %+v", opts.DNS.Servers)
	}
}
