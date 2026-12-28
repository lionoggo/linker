//go:build linux

package main

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func newSecrets() (secrets, error) {
	var s secrets
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return s, err
	}
	s.SSKey = base64.StdEncoding.EncodeToString(key)
	u := make([]byte, 16)
	if _, err := rand.Read(u); err != nil {
		return s, err
	}
	u[6] = u[6]&0x0f | 0x40
	u[8] = u[8]&0x3f | 0x80
	h := hex.EncodeToString(u)
	s.UUID = h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
	pri, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return s, err
	}
	s.RealityPri = base64.RawURLEncoding.EncodeToString(pri.Bytes())
	s.RealityPub = base64.RawURLEncoding.EncodeToString(pri.PublicKey().Bytes())
	sid := make([]byte, 4)
	if _, err := rand.Read(sid); err != nil {
		return s, err
	}
	s.ShortID = hex.EncodeToString(sid)
	return s, nil
}

// serverConfig is the official sing-box's config for the proxy server:
// Shadowsocks 2022 and VLESS with REALITY (Vision), names resolved from a
// fixed hosts table.
func serverConfig(s secrets) ([]byte, error) {
	type obj = map[string]any
	cfg := obj{
		"log": obj{"level": "warn"},
		"dns": obj{"servers": []any{obj{"type": "hosts", "tag": "hosts", "predefined": obj{
			originHost: originIP, "reload.bench.test": originIP,
		}}}},
		"inbounds": []any{
			obj{"type": "shadowsocks", "tag": "ss", "listen": serverIP, "listen_port": ssPort,
				"method": "2022-blake3-aes-128-gcm", "password": s.SSKey},
			obj{"type": "vless", "tag": "vless", "listen": serverIP, "listen_port": vlessPort,
				"users": []any{obj{"uuid": s.UUID, "flow": "xtls-rprx-vision"}},
				"tls": obj{"enabled": true, "server_name": originHost, "reality": obj{
					"enabled":     true,
					"handshake":   obj{"server": originIP, "server_port": tlsPort},
					"private_key": s.RealityPri,
					"short_id":    []string{s.ShortID},
				}}},
		},
		"outbounds": []any{obj{"type": "direct", "tag": "direct"}},
		"route":     obj{"default_domain_resolver": "hosts", "final": "direct"},
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// upstream is the far side: the proxy server, the origin servers and the
// iperf3 server, in the upstream namespace on the server CPUs.
type upstream struct {
	procs []*proc
}

func startUpstream(n *netns, dir, singbox string, s secrets, cpus string) (*upstream, error) {
	u := &upstream{}
	cfg, err := serverConfig(s)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "server.json")
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	start := func(log string, name string, args ...string) error {
		p, err := spawn(spawnOpts{ns: n, cpus: cpus, log: filepath.Join(dir, log), dir: dir}, name, args...)
		if err != nil {
			return err
		}
		u.procs = append(u.procs, p)
		return nil
	}
	if err := start("origin.log", self, "origin", "--dir", dir); err != nil {
		return nil, err
	}
	if err := start("server.log", singbox, "run", "-c", path, "-D", dir); err != nil {
		u.stop()
		return nil, err
	}
	if err := start("iperf3.log", "iperf3", "-s", "-B", originIP, "-p", strconv.Itoa(iperfPort)); err != nil {
		u.stop()
		return nil, err
	}
	for _, a := range []string{
		net.JoinHostPort(originIP, strconv.Itoa(httpPort)),
		net.JoinHostPort(originIP, strconv.Itoa(echoPort)),
		net.JoinHostPort(originIP, strconv.Itoa(bannerPort)),
		net.JoinHostPort(originIP, strconv.Itoa(tlsPort)),
		net.JoinHostPort(originIP, strconv.Itoa(iperfPort)),
		net.JoinHostPort(serverIP, strconv.Itoa(ssPort)),
		net.JoinHostPort(serverIP, strconv.Itoa(vlessPort)),
	} {
		if err := waitTCP(a, 10*time.Second); err != nil {
			u.stop()
			return nil, fmt.Errorf("upstream %s: %v (logs in %s)", a, err, dir)
		}
	}
	return u, nil
}

func (u *upstream) stop() {
	for _, p := range u.procs {
		p.stop(3 * time.Second)
	}
}

func (u *upstream) alive() error {
	for _, p := range u.procs {
		if p.exited() {
			return fmt.Errorf("upstream %s exited: %v", filepath.Base(p.name), p.err)
		}
	}
	return nil
}

func waitTCP(addr string, d time.Duration) error {
	end := time.Now().Add(d)
	for {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
			return nil
		}
		if time.Now().After(end) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// cmdOrigin runs the origin servers: HTTP (/1k, /ip), a TCP echo, a
// server that speaks first (an SSH-like banner), and a TLS 1.3 server the
// REALITY inbound hands unknown clients to.
func cmdOrigin(args []string) error {
	fs := flag.NewFlagSet("origin", flag.ContinueOnError)
	_ = fs.String("dir", "", "work folder")
	if err := fs.Parse(args); err != nil {
		return err
	}
	kb := []byte(strings.Repeat("x", 1024))
	mux := http.NewServeMux()
	mux.HandleFunc("/1k", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(kb) })
	mux.HandleFunc("/ip", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		_, _ = io.WriteString(w, host)
	})
	errs := make(chan error, 4)
	go func() {
		srv := &http.Server{Addr: net.JoinHostPort(originIP, strconv.Itoa(httpPort)), Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		errs <- srv.ListenAndServe()
	}()
	go func() {
		ln, err := net.Listen("tcp", net.JoinHostPort(originIP, strconv.Itoa(echoPort)))
		if err != nil {
			errs <- err
			return
		}
		for {
			c, err := ln.Accept()
			if err != nil {
				errs <- err
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }()
		}
	}()
	go func() {
		ln, err := net.Listen("tcp", net.JoinHostPort(originIP, strconv.Itoa(bannerPort)))
		if err != nil {
			errs <- err
			return
		}
		for {
			c, err := ln.Accept()
			if err != nil {
				errs <- err
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.WriteString(c, "SSH-2.0-bench\r\n")
				_, _ = io.Copy(io.Discard, c)
			}()
		}
	}()
	cert, err := selfSigned(originHost)
	if err != nil {
		return err
	}
	go func() {
		srv := &http.Server{Addr: net.JoinHostPort(originIP, strconv.Itoa(tlsPort)), Handler: mux, ReadHeaderTimeout: 10 * time.Second,
			TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}}
		errs <- srv.ListenAndServeTLS("", "")
	}()
	return <-errs
}

func selfSigned(host string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
