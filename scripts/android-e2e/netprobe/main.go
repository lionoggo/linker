//go:build linux

// Command netprobe makes one connection for scripts/android-e2e, as the
// app (uid) it runs as, and prints what came back:
//
//	netprobe tcp [-iface NAME] HOST:PORT   GET /ok; prints the body
//	netprobe udp HOST:PORT                 an unconnected UDP socket sends
//	                                       "linker-udp"; prints the reply
//	netprobe dns HOST:PORT                 an unconnected UDP socket sends a
//	                                       DNS query; prints dns-ok on a reply
//
// -iface binds the socket to that interface (SO_BINDTODEVICE). When the
// system refuses that, it prints "bind-refused: <error>" and exits 3. Nothing printed
// and exit 1: no answer.
package main

import (
	"bufio"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: netprobe tcp|udp|dns [-iface NAME] HOST:PORT")
		os.Exit(2)
	}
	mode := os.Args[1]
	fs := flag.NewFlagSet(mode, flag.ExitOnError)
	iface := fs.String("iface", "", "bind to this interface")
	_ = fs.Parse(os.Args[2:])
	addr := fs.Arg(0)
	var err error
	switch mode {
	case "tcp":
		err = tcpGet(addr, *iface)
	case "udp":
		err = udpExchange(addr, []byte("linker-udp"), func(b []byte) string { return string(b) })
	case "dns":
		err = udpExchange(addr, dnsQuery(0x4c4b), func(b []byte) string {
			if len(b) >= 2 && binary.BigEndian.Uint16(b) == 0x4c4b {
				return "dns-ok"
			}
			return ""
		})
	default:
		err = fmt.Errorf("unknown mode %q", mode)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "netprobe:", err)
		if e, ok := err.(bindError); ok {
			fmt.Println("bind-refused:", e.err)
			os.Exit(3)
		}
		os.Exit(1)
	}
}

// bindError: the system would not bind the socket to the interface.
type bindError struct{ err error }

func (e bindError) Error() string { return "bind: " + e.err.Error() }

func tcpGet(addr, iface string) error {
	d := net.Dialer{Timeout: 6 * time.Second}
	if iface != "" {
		d.Control = func(_, _ string, c syscall.RawConn) error {
			var serr error
			if err := c.Control(func(fd uintptr) {
				serr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface)
			}); err != nil {
				return err
			}
			if serr != nil {
				return bindError{serr}
			}
			return nil
		}
	}
	c, err := d.Dial("tcp4", addr)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(8 * time.Second))
	if _, err := fmt.Fprintf(c, "GET /ok HTTP/1.0\r\nHost: %s\r\n\r\n", addr); err != nil {
		return err
	}
	r := bufio.NewReader(c)
	for { // headers
		line, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		if strings.TrimSpace(line) == "" {
			break
		}
	}
	body, err := io.ReadAll(r)
	if err != nil && len(body) == 0 {
		return err
	}
	fmt.Print(string(body))
	return nil
}

// udpExchange sends b from an unconnected socket (sendto, as most DNS
// and QUIC code does) and prints what show makes of the first reply.
func udpExchange(addr string, b []byte, show func([]byte) string) error {
	to, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return err
	}
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return err
	}
	defer c.Close()
	buf := make([]byte, 1500)
	for try := 0; try < 3; try++ {
		if _, err := c.WriteToUDP(b, to); err != nil {
			return err
		}
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, _, err := c.ReadFromUDP(buf)
		if err != nil {
			continue
		}
		if s := show(buf[:n]); s != "" {
			fmt.Println(s)
			return nil
		}
	}
	return fmt.Errorf("no reply from %s", addr)
}

// dnsQuery is an A query for example.com with the given id.
func dnsQuery(id uint16) []byte {
	q := []byte{byte(id >> 8), byte(id), 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, label := range []string{"example", "com"} {
		q = append(q, byte(len(label)))
		q = append(q, label...)
	}
	return append(q, 0, 0, 1, 0, 1)
}
