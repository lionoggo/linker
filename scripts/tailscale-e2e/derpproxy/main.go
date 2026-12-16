// Command derpproxy is a test helper in scripts/tailscale-e2e: it puts TLS
// in front of Headscale's embedded DERP relay. The relay shares the
// coordination server's plain-HTTP port, and a Tailscale client always
// speaks TLS to a DERP node, so the relay is unreachable without this.
//
// It listens on the first argument's port with a throwaway self-signed
// certificate (the DERP map sets insecure_for_tests, so clients do not
// verify it) and forwards every connection to HOST PORT (arguments two
// and three) as plain TCP, upgrades included.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log"
	"math/big"
	"net"
	"os"
	"time"
)

func certificate() tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	template := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "derp"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"hs", "derp", "localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		log.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func forward(client net.Conn, target string) {
	defer client.Close()
	upstream, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		return
	}
	defer upstream.Close()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(upstream, client)
		close(done)
	}()
	_, _ = io.Copy(client, upstream)
	<-done
}

func main() {
	if len(os.Args) != 4 {
		log.Fatalf("usage: %s LISTEN_PORT HOST PORT", os.Args[0])
	}
	target := net.JoinHostPort(os.Args[2], os.Args[3])
	listener, err := tls.Listen("tcp", ":"+os.Args[1], &tls.Config{Certificates: []tls.Certificate{certificate()}})
	if err != nil {
		log.Fatal(err)
	}
	for {
		client, err := listener.Accept()
		if err != nil {
			log.Print(err)
			continue
		}
		go forward(client, target)
	}
}
