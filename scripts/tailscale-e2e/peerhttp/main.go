// Command peerhttp is a test service in scripts/tailscale-e2e: it answers
// its first argument ("peer" by default) on :8000 (HTTP), and echoes UDP
// datagrams on :8001. The tailnet peer runs it, and so does the "outside"
// host only the peer can reach.
package main

import (
	"io"
	"log"
	"net"
	"net/http"
	"os"
)

func main() {
	body := "peer"
	if len(os.Args) > 1 {
		body = os.Args[1]
	}
	go func() {
		pc, err := net.ListenPacket("udp", ":8001")
		if err != nil {
			log.Fatal(err)
		}
		buf := make([]byte, 2048)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				continue
			}
			_, _ = pc.WriteTo(buf[:n], addr)
		}
	}()
	log.Fatal(http.ListenAndServe(":8000", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, body)
	})))
}
