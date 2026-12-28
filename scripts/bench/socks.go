//go:build linux

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

// A minimal SOCKS5 client (no authentication): what the measurements use
// to reach the origin through a core's mixed port.

var socksAddr = net.JoinHostPort("127.0.0.1", strconv.Itoa(mixedPort))

func socksAddrBytes(host string, port int) []byte {
	var b []byte
	if ip := net.ParseIP(host).To4(); ip != nil {
		b = append([]byte{1}, ip...)
	} else {
		b = append([]byte{3, byte(len(host))}, host...)
	}
	return binary.BigEndian.AppendUint16(b, uint16(port))
}

func socksHandshake(c net.Conn, cmd byte, host string, port int) (net.Addr, error) {
	if _, err := c.Write([]byte{5, 1, 0}); err != nil {
		return nil, err
	}
	var r [2]byte
	if _, err := io.ReadFull(c, r[:]); err != nil {
		return nil, err
	}
	if r[0] != 5 || r[1] != 0 {
		return nil, fmt.Errorf("socks: method %d refused", r[1])
	}
	req := append([]byte{5, cmd, 0}, socksAddrBytes(host, port)...)
	if _, err := c.Write(req); err != nil {
		return nil, err
	}
	var h [4]byte
	if _, err := io.ReadFull(c, h[:]); err != nil {
		return nil, err
	}
	if h[1] != 0 {
		return nil, fmt.Errorf("socks: reply %d", h[1])
	}
	var ip net.IP
	switch h[3] {
	case 1:
		ip = make(net.IP, 4)
	case 4:
		ip = make(net.IP, 16)
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return nil, err
		}
		name := make([]byte, l[0])
		if _, err := io.ReadFull(c, name); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("socks: address type %d", h[3])
	}
	if ip != nil {
		if _, err := io.ReadFull(c, ip); err != nil {
			return nil, err
		}
	}
	var p [2]byte
	if _, err := io.ReadFull(c, p[:]); err != nil {
		return nil, err
	}
	if ip == nil || ip.IsUnspecified() {
		ip = net.ParseIP("127.0.0.1")
	}
	return &net.UDPAddr{IP: ip, Port: int(binary.BigEndian.Uint16(p[:]))}, nil
}

// dialVia opens a TCP connection to host:port, through the core's SOCKS5
// port when proxied, else straight (direct reference, TUN mode).
func dialVia(proxied bool, host string, port int, timeout time.Duration) (net.Conn, error) {
	if !proxied {
		return net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	}
	c, err := net.DialTimeout("tcp", socksAddr, timeout)
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(timeout))
	if _, err := socksHandshake(c, 1, host, port); err != nil {
		c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

// forwarder lets iperf3, which speaks no SOCKS, through a core: TCP and UDP
// to 127.0.0.1:fwdPort go to the origin's iperf3 server by way of the
// core's SOCKS5 port (CONNECT and UDP ASSOCIATE). Every core gets the same
// forwarder, so its cost is the same in every column.
type forwarder struct {
	tcp  net.Listener
	udp  *net.UDPConn
	mu   sync.Mutex
	sess map[string]*udpSession
}

type udpSession struct {
	ctl   net.Conn
	relay *net.UDPConn
}

func startForwarder() (*forwarder, error) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(fwdPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	ua, _ := net.ResolveUDPAddr("udp", addr)
	uc, err := net.ListenUDP("udp", ua)
	if err != nil {
		ln.Close()
		return nil, err
	}
	_ = uc.SetReadBuffer(8 << 20)
	_ = uc.SetWriteBuffer(8 << 20)
	f := &forwarder{tcp: ln, udp: uc, sess: map[string]*udpSession{}}
	go f.serveTCP()
	go f.serveUDP()
	return f, nil
}

func (f *forwarder) close() {
	f.tcp.Close()
	f.udp.Close()
	f.mu.Lock()
	for _, s := range f.sess {
		s.ctl.Close()
		s.relay.Close()
	}
	f.sess = map[string]*udpSession{}
	f.mu.Unlock()
}

// reset drops UDP sessions between tests (each iperf3 run uses new ones).
func (f *forwarder) reset() {
	f.mu.Lock()
	for k, s := range f.sess {
		s.ctl.Close()
		s.relay.Close()
		delete(f.sess, k)
	}
	f.mu.Unlock()
}

func (f *forwarder) serveTCP() {
	for {
		c, err := f.tcp.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			up, err := dialVia(true, originIP, iperfPort, 10*time.Second)
			if err != nil {
				return
			}
			defer up.Close()
			pipe(c, up)
		}()
	}
}

func pipe(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if tc, ok := dst.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	<-done
}

func (f *forwarder) serveUDP() {
	buf := make([]byte, 65536)
	head := socksAddrBytes(originIP, iperfPort)
	for {
		n, src, err := f.udp.ReadFromUDP(buf)
		if err != nil {
			return
		}
		s, err := f.session(src)
		if err != nil {
			continue
		}
		pkt := make([]byte, 0, 3+len(head)+n)
		pkt = append(pkt, 0, 0, 0)
		pkt = append(pkt, head...)
		pkt = append(pkt, buf[:n]...)
		_, _ = s.relay.Write(pkt)
	}
}

func (f *forwarder) session(src *net.UDPAddr) (*udpSession, error) {
	key := src.String()
	f.mu.Lock()
	s := f.sess[key]
	f.mu.Unlock()
	if s != nil {
		return s, nil
	}
	ctl, err := net.DialTimeout("tcp", socksAddr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	_ = ctl.SetDeadline(time.Now().Add(5 * time.Second))
	bnd, err := socksHandshake(ctl, 3, "0.0.0.0", 0)
	if err != nil {
		ctl.Close()
		return nil, err
	}
	_ = ctl.SetDeadline(time.Time{})
	relay, err := net.DialUDP("udp", nil, bnd.(*net.UDPAddr))
	if err != nil {
		ctl.Close()
		return nil, err
	}
	_ = relay.SetReadBuffer(8 << 20)
	_ = relay.SetWriteBuffer(8 << 20)
	s = &udpSession{ctl: ctl, relay: relay}
	f.mu.Lock()
	f.sess[key] = s
	f.mu.Unlock()
	go func() {
		buf := make([]byte, 65536)
		for {
			n, err := relay.Read(buf)
			if err != nil {
				return
			}
			data, err := socksUDPPayload(buf[:n])
			if err != nil {
				continue
			}
			_, _ = f.udp.WriteToUDP(data, src)
		}
	}()
	return s, nil
}

func socksUDPPayload(b []byte) ([]byte, error) {
	if len(b) < 4 {
		return nil, errors.New("short")
	}
	switch b[3] {
	case 1:
		if len(b) < 10 {
			return nil, errors.New("short")
		}
		return b[10:], nil
	case 4:
		if len(b) < 22 {
			return nil, errors.New("short")
		}
		return b[22:], nil
	case 3:
		if len(b) < 5 || len(b) < 7+int(b[4]) {
			return nil, errors.New("short")
		}
		return b[7+int(b[4]):], nil
	}
	return nil, errors.New("address type")
}
