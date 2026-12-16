package singbox

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	C "github.com/sagernet/sing-box/constant"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
)

func TestTailnetNotesUseOutboundType(t *testing.T) {
	for _, tc := range []struct{ typ, tag, want string }{
		{compile.TypeTailscaleDirect, "tailscale-direct-2", "DIRECT"},
		{C.TypeTrojan, compile.TagTailscaleDirect, compile.TagTailscaleDirect},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			// Embedding the adapter supplies identity without dialing any network.
			ob := &tailscaleDirect{outbound.NewAdapter(tc.typ, tc.tag, nil, nil)}
			md := adapter.InboundContext{OutboundChain: []adapter.Outbound{ob}}
			notes := newConnNotes()
			id := uuid.Must(uuid.NewV4())
			for i := 0; i <= notesLimit; i++ {
				notes.update(uuid.Must(uuid.NewV4()), func(v *connNote) { v.reason = "fixture" })
			}
			original := []string{tc.tag, "Group"} // tracker order is reversed
			c := trackerConnection(&trafficcontrol.TrackerMetadata{
				ID: id, Metadata: md, OutboundType: tc.typ, Chain: original,
			}, false)
			notes.apply(&c, id)
			if c.Chain[1] != tc.want || original[0] != tc.tag {
				t.Fatalf("chain %v, original %v", c.Chain, original)
			}
			if isDirect(md) != (tc.typ == compile.TypeTailscaleDirect) {
				t.Fatal("direct detection trusted the tag")
			}
		})
	}
}

type selectedUDPFixture struct {
	net.PacketConn
	ip netip.Addr
}

func (c selectedUDPFixture) DestinationAddr() netip.Addr { return c.ip }

func TestUDPNotesUseSuccessfulSelectedAddress(t *testing.T) {
	notes := newConnNotes()
	id := uuid.Must(uuid.NewV4())
	conn := &notePacketConn{notes: notes, id: id, direct: true}
	// The successful socket selects the second DNS candidate. No initial
	// candidate is recorded as if it had already been reached.
	if err := conn.PacketConnHandshakeSuccess(selectedUDPFixture{ip: netip.MustParseAddr("100.80.0.2")}); err != nil {
		t.Fatal(err)
	}
	c := core.Connection{}
	notes.apply(&c, id)
	if c.DestIP != "100.80.0.2" {
		t.Fatalf("selected UDP destination = %q", c.DestIP)
	}
}

func TestPlainDirectUDPDomainHistory(t *testing.T) {
	for _, preserve := range []bool{false, true} {
		t.Run(fmt.Sprintf("preserve=%t", preserve), func(t *testing.T) {
			echo, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer echo.Close()
			served := make(chan error, 1)
			go func() {
				packet := make([]byte, 1024)
				count, peer, err := echo.ReadFrom(packet)
				if err == nil {
					_, err = echo.WriteTo(packet[:count], peer)
				}
				served <- err
			}()
			proxyPort := freePort(t)
			const host = "udp-note.test"
			cfg := compileProfile(t, fmt.Sprintf(`
listen: 127.0.0.1:%d
tun_preserve_tailscale: %t
dns:
  hosts: {udp-note.test: 127.0.0.1}
rules: ['MATCH,DIRECT']
`, proxyPort, preserve), compile.Options{Platform: compile.PlatformDarwin})
			c := New()
			if err := c.Start(cfg); err != nil {
				t.Fatal(err)
			}
			defer c.Stop()
			socksUDPRoundTrip(t, proxyPort, host, uint16(echo.LocalAddr().(*net.UDPAddr).Port))
			if err := <-served; err != nil {
				t.Fatal(err)
			}
			connection := waitConn(t, c, host, func(conn core.Connection) bool { return conn.DestIP != "" })
			if connection.DestIP != "127.0.0.1" || connection.Network != "udp" ||
				len(connection.Chain) != 1 || connection.Chain[0] != "DIRECT" {
				t.Fatalf("plain DIRECT UDP history changed: %+v", connection)
			}
		})
	}
}

func socksUDPRoundTrip(t *testing.T, proxyPort int, host string, targetPort uint16) {
	t.Helper()
	control, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", proxyPort), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	_ = control.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := control.Write([]byte{5, 1, 0}); err != nil {
		t.Fatal(err)
	}
	greeting := make([]byte, 2)
	if _, err := io.ReadFull(control, greeting); err != nil || greeting[0] != 5 || greeting[1] != 0 {
		t.Fatalf("SOCKS greeting: %v, %v", greeting, err)
	}
	if _, err := control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 10)
	if _, err := io.ReadFull(control, reply); err != nil || reply[0] != 5 || reply[1] != 0 || reply[3] != 1 {
		t.Fatalf("UDP associate: %v, %v", reply, err)
	}
	proxy := &net.UDPAddr{IP: net.IP(reply[4:8]), Port: int(binary.BigEndian.Uint16(reply[8:]))}
	sender, err := net.DialUDP("udp4", nil, proxy)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	_ = sender.SetDeadline(time.Now().Add(3 * time.Second))
	packet := append([]byte{0, 0, 0, 3, byte(len(host))}, []byte(host)...)
	packet = binary.BigEndian.AppendUint16(packet, targetPort)
	packet = append(packet, []byte("udp-history")...)
	if _, err := sender.Write(packet); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, 1024)
	if n, err := sender.Read(response); err != nil || n < len("udp-history") || string(response[n-len("udp-history"):n]) != "udp-history" {
		t.Fatalf("SOCKS UDP echo: bytes=%d, err=%v", n, err)
	}
}
