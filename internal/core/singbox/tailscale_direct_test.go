package singbox

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
)

func TestTailnetDirectRejectsNonTailnetTargets(t *testing.T) {
	for _, target := range []string{"1.1.1.1", "10.1.0.2", "127.0.0.1", "2001:db8::1"} {
		o := &tailscaleDirect{}
		dest := M.SocksaddrFrom(netip.MustParseAddr(target), 443)
		if c, err := o.DialContext(context.Background(), "tcp", dest); err == nil || c != nil {
			t.Fatalf("non-tailnet TCP destination accepted: %s", target)
		}
		if c, err := o.ListenPacket(context.Background(), dest); err == nil || c != nil {
			t.Fatalf("non-tailnet UDP destination accepted: %s", target)
		}
	}
	for _, target := range []string{"100.70.0.1", "fd7a:115c:a1e0::1", "::ffff:100.70.0.1"} {
		if !isTailnetAddress(netip.MustParseAddr(target)) {
			t.Fatalf("tailnet address not recognized: %s", target)
		}
	}
}

func TestTailnetUDPRestrictsPacketDestination(t *testing.T) {
	receiver, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	sender, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	conn := &tailnetPacketConn{PacketConn: sender, target: netip.MustParseAddr("127.0.0.1")}
	if _, err := conn.WriteTo([]byte("test"), receiver.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.WriteTo([]byte("test"), &net.UDPAddr{IP: net.ParseIP("1.1.1.1"), Port: 53}); err == nil {
		t.Fatal("a packet changed the validated destination")
	}
}

func TestTailnetUDPWriteRejectsNilDestination(t *testing.T) {
	var typedNil *net.UDPAddr
	for _, tc := range []struct {
		name string
		addr net.Addr
	}{
		{"nil", nil},
		{"typed-nil-UDP", typedNil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A nil underlying connection also catches accidental delegation.
			conn := &tailnetPacketConn{target: netip.MustParseAddr("100.70.0.1")}
			n, err := conn.WriteTo([]byte("test"), tc.addr)
			if n != 0 || err == nil {
				t.Fatalf("nil destination write = %d, %v; want 0 and an error", n, err)
			}
		})
	}
}

type tailnetReadPacket struct {
	data string
	addr net.Addr
	err  error
}

type tailnetScriptedPacketConn struct {
	net.PacketConn
	packets []tailnetReadPacket
}

func (c *tailnetScriptedPacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	if len(c.packets) == 0 {
		return 0, nil, errors.New("unexpected packet read")
	}
	packet := c.packets[0]
	c.packets = c.packets[1:]
	return copy(b, packet.data), packet.addr, packet.err
}

func TestTailnetUDPReadFiltersSource(t *testing.T) {
	for _, tc := range []struct {
		name    string
		target  string
		foreign string
		source  string
	}{
		{"ipv4", "100.70.0.1", "100.70.0.2", "100.70.0.1"},
		{"ipv6", "fd7a:115c:a1e0::1", "fd7a:115c:a1e0::2", "fd7a:115c:a1e0::1"},
		{"mapped-source", "100.70.0.1", "100.70.0.2", "::ffff:100.70.0.1"},
		{"mapped-target", "::ffff:100.70.0.1", "100.70.0.2", "100.70.0.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := &net.UDPAddr{IP: net.ParseIP(tc.source), Port: 53001}
			second := &net.UDPAddr{IP: net.ParseIP(tc.source), Port: 53002}
			underlying := &tailnetScriptedPacketConn{packets: []tailnetReadPacket{
				{data: "foreign", addr: &net.UDPAddr{IP: net.ParseIP(tc.foreign), Port: 53001}},
				{data: "first", addr: first},
				{data: "second", addr: second},
			}}
			conn := &tailnetPacketConn{PacketConn: underlying, target: netip.MustParseAddr(tc.target)}
			for _, want := range []tailnetReadPacket{{data: "first", addr: first}, {data: "second", addr: second}} {
				b := make([]byte, 64)
				n, addr, err := conn.ReadFrom(b)
				if err != nil || string(b[:n]) != want.data || addr != want.addr {
					t.Fatalf("read = %q, %v, %v; want %q, %v", b[:n], addr, err, want.data, want.addr)
				}
			}
			if len(underlying.packets) != 0 {
				t.Fatal("not all expected packets were read")
			}
		})
	}
}

func TestTailnetUDPReadRejectsInvalidSourcesAndPreservesErrors(t *testing.T) {
	var nilUDP *net.UDPAddr
	wantErr := errors.New("underlying read failed")
	wantAddr := &net.UDPAddr{IP: net.ParseIP("100.70.0.2"), Port: 53}
	underlying := &tailnetScriptedPacketConn{packets: []tailnetReadPacket{
		{data: "nil", addr: nil},
		{data: "typed nil", addr: nilUDP},
		{data: "non-UDP", addr: &net.TCPAddr{IP: net.ParseIP("100.70.0.1"), Port: 53}},
		{data: "invalid IP", addr: &net.UDPAddr{Port: 53}},
		{data: "partial", addr: wantAddr, err: wantErr},
	}}
	conn := &tailnetPacketConn{PacketConn: underlying, target: netip.MustParseAddr("100.70.0.1")}
	b := make([]byte, 64)
	n, addr, err := conn.ReadFrom(b)
	if n != len("partial") || addr != wantAddr || err != wantErr {
		t.Fatalf("underlying read result changed: %d, %v, %v", n, addr, err)
	}
}

// Replace only the observed source so loopback traffic exercises the real
// socket's deadline and close behavior without configuring another local IP.
type tailnetForeignPacketConn struct {
	net.PacketConn
	observed chan struct{}
	reads    int
}

func (c *tailnetForeignPacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	n, addr, err := c.PacketConn.ReadFrom(b)
	if err != nil {
		return n, addr, err
	}
	c.reads++
	if c.reads == 8 {
		close(c.observed)
	}
	return n, &net.UDPAddr{IP: net.ParseIP("127.0.0.2"), Port: 53001}, nil
}

func TestTailnetUDPReadForeignTrafficDeadlineAndClose(t *testing.T) {
	for _, action := range []string{"deadline", "close"} {
		t.Run(action, func(t *testing.T) {
			receiver, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer receiver.Close()
			sender, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			stop := make(chan struct{})
			senderDone := make(chan struct{})
			go func() {
				defer close(senderDone)
				for {
					select {
					case <-stop:
						return
					default:
					}
					if _, err := sender.WriteTo([]byte("foreign"), receiver.LocalAddr()); err != nil {
						return
					}
				}
			}()
			defer func() {
				close(stop)
				_ = sender.Close()
				<-senderDone
			}()

			underlying := &tailnetForeignPacketConn{PacketConn: receiver, observed: make(chan struct{})}
			conn := &tailnetPacketConn{PacketConn: underlying, target: netip.MustParseAddr("127.0.0.1")}
			done := make(chan error, 1)
			go func() {
				_, _, err := conn.ReadFrom(make([]byte, 64))
				done <- err
			}()
			select {
			case <-underlying.observed:
			case err := <-done:
				t.Fatalf("read returned before filtering repeated foreign packets: %v", err)
			case <-time.After(3 * time.Second):
				t.Fatal("foreign packets were not read")
			}

			wantErr := error(net.ErrClosed)
			if action == "deadline" {
				wantErr = os.ErrDeadlineExceeded
				err = conn.SetReadDeadline(time.Now().Add(-time.Second))
			} else {
				err = conn.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if !errors.Is(err, wantErr) {
					t.Fatalf("read error = %v, want %v", err, wantErr)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("%s did not stop the read under foreign traffic", action)
			}
		})
	}
}
