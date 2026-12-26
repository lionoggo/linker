//go:build with_xhttp

package node

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const tRealityPub = "Zl7Q4sZ6xY4mHn7y0JvXo1n0p2wqk3sH8u7rT9bC1zE"

func TestXHTTPShareLinkWithReality(t *testing.T) {
	extra := `{"xPaddingBytes":"100-1000","noGRPCHeader":true,"headers":{"User-Agent":"ua","Host":"ignored.example.com"},` +
		`"xmux":{"maxConcurrency":"16-32","hMaxRequestTimes":"600-900"},"mode":"stream-one"}`
	link := "vless://" + tUUID + "@1.2.3.4:443?type=xhttp&security=reality&pbk=" + tRealityPub +
		"&sid=6ba85179e30d4fc2&sni=www.example.com&fp=chrome&path=%2Fxh&host=cdn.example.com&mode=packet-up&extra=" +
		url.QueryEscape(extra) + "#RU-XHTTP"
	n, err := ParseURI(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Validate(); err != nil {
		t.Fatal(err)
	}
	tr := n.Transport
	if tr == nil || tr.Type != "xhttp" || tr.Path != "/xh" || tr.Host != "cdn.example.com" || tr.Mode != "packet-up" {
		t.Fatalf("transport %+v", tr)
	}
	if tr.Headers["User-Agent"] != "ua" || len(tr.Headers) != 1 {
		t.Errorf("headers %v (Host stays the link's)", tr.Headers)
	}
	wantExtra := map[string]any{"xPaddingBytes": "100-1000", "noGRPCHeader": true,
		"xmux": map[string]any{"maxConcurrency": "16-32", "hMaxRequestTimes": "600-900"}}
	if !reflect.DeepEqual(tr.Extra, wantExtra) {
		t.Errorf("extra %v, want %v (the link's mode wins)", tr.Extra, wantExtra)
	}
	if n.TLS == nil || n.TLS.Reality == nil || n.TLS.Reality.PublicKey != tRealityPub || n.TLS.Reality.ShortID != "6ba85179e30d4fc2" ||
		n.TLS.SNI != "www.example.com" || n.TLS.Fingerprint != "chrome" {
		t.Errorf("tls %+v", n.TLS)
	}

	// The link written back reads the same.
	out, warns, err := ShareURI(*n)
	if err != nil || len(warns) > 0 {
		t.Fatalf("ShareURI: %v %v", err, warns)
	}
	back, err := ParseURI(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Transport, n.Transport) || !reflect.DeepEqual(back.TLS, n.TLS) {
		t.Errorf("round trip:\n got %+v %+v\nwant %+v %+v", back.Transport, back.TLS, n.Transport, n.TLS)
	}
}

func TestXHTTPShareLinkVariants(t *testing.T) {
	for link, check := range map[string]func(*Node) bool{
		// splithttp is the transport's older name; TLS instead of REALITY.
		"vless://" + tUUID + "@x.example.com:443?type=splithttp&security=tls&sni=x.example.com&alpn=h2#A": func(n *Node) bool {
			return n.Transport.Type == "xhttp" && n.Transport.Mode == "" && n.TLS.Reality == nil && n.TLS.SNI == "x.example.com"
		},
		// No security: plain HTTP (behind a CDN that terminates TLS, say).
		"vless://" + tUUID + "@x.example.com:80?type=xhttp&mode=stream-up&path=/#B": func(n *Node) bool {
			return n.Transport.Mode == "stream-up" && n.TLS == nil
		},
	} {
		n, err := ParseURI(link)
		if err != nil {
			t.Errorf("%s: %v", link, err)
			continue
		}
		if err := n.Validate(); err != nil {
			t.Errorf("%s: %v", link, err)
		}
		if !check(n) {
			t.Errorf("%s: %+v %+v", link, n.Transport, n.TLS)
		}
	}
	for link, reason := range map[string]string{
		"vless://" + tUUID + "@x.example.com:443?type=xhttp&extra=nope#E":   "extra",
		"vmess://" + tUUID + "@x.example.com:443?type=xhttp#E":              "VLESS only",
		"vless://" + tUUID + "@x.example.com:443?type=xhttp&mode=fast#Mode": "mode",
	} {
		n, err := ParseURI(link)
		if err == nil {
			err = n.Validate()
		}
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: err %v, want %q", link, err, reason)
		}
	}
}

func TestXHTTPClash(t *testing.T) {
	src := `
proxies:
  - name: RU
    type: vless
    server: 1.2.3.4
    port: 443
    uuid: ` + tUUID + `
    network: xhttp
    tls: true
    servername: www.example.com
    client-fingerprint: firefox
    reality-opts: {public-key: ` + tRealityPub + `, short-id: 6ba85179}
    xhttp-opts:
      path: /xh
      host: cdn.example.com
      mode: stream-one
      headers: {X-Forwarded-For: 1.1.1.1}
      no-grpc-header: true
      x-padding-bytes: "100-1000"
      sc-max-each-post-bytes: 500000
      reuse-settings: {max-concurrency: "16-32", h-max-reusable-secs: "1800-3000"}
  - name: SPLIT
    type: vless
    server: 1.2.3.4
    port: 443
    uuid: ` + tUUID + `
    network: xhttp
    xhttp-opts: {download-settings: {server: 5.6.7.8}}
`
	res, err := ParseSubscription([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Nodes) != 1 || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Reason, "download-settings") {
		t.Fatalf("nodes %d, skipped %+v", len(res.Nodes), res.Skipped)
	}
	n := res.Nodes[0]
	if err := n.Validate(); err != nil {
		t.Fatal(err)
	}
	tr := n.Transport
	if tr.Type != "xhttp" || tr.Path != "/xh" || tr.Host != "cdn.example.com" || tr.Mode != "stream-one" || tr.Headers["X-Forwarded-For"] != "1.1.1.1" {
		t.Fatalf("transport %+v", tr)
	}
	if tr.Extra["noGRPCHeader"] != true || tr.Extra["xPaddingBytes"] != "100-1000" || tr.Extra["scMaxEachPostBytes"] != 500000 {
		t.Errorf("extra %v", tr.Extra)
	}
	if x, _ := tr.Extra["xmux"].(map[string]any); x["maxConcurrency"] != "16-32" || x["hMaxReusableSecs"] != "1800-3000" {
		t.Errorf("xmux %v", tr.Extra["xmux"])
	}
	if n.TLS == nil || n.TLS.Reality == nil || n.TLS.Reality.ShortID != "6ba85179" || n.TLS.Fingerprint != "firefox" {
		t.Errorf("tls %+v", n.TLS)
	}

	// Exported to Clash and read again: the same line.
	p, err := ToClash(n)
	if err != nil {
		t.Fatal(err)
	}
	b, err := yaml.Marshal(map[string]any{"proxies": []any{p}})
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseSubscription(b)
	if err != nil || len(again.Nodes) != 1 {
		t.Fatalf("%v %+v\n%s", err, again, b)
	}
	if !reflect.DeepEqual(again.Nodes[0].Transport, n.Transport) {
		t.Errorf("clash round trip:\n got %+v\nwant %+v", again.Nodes[0].Transport, n.Transport)
	}
}

// A profile keeps the transport's extra settings as they are.
func TestXHTTPProfileYAML(t *testing.T) {
	n := Node{Name: "X", Type: TypeVLESS, Server: "1.2.3.4", Port: 443, UUID: tUUID,
		Transport: &Transport{Type: "xhttp", Path: "/", Mode: "auto", Extra: map[string]any{"xmux": map[string]any{"maxConnections": "4"}}}}
	b, err := yaml.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	var back Node
	if err := yaml.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Transport, n.Transport) {
		t.Errorf("yaml round trip:\n got %+v\nwant %+v\n%s", back.Transport, n.Transport, b)
	}
	if err := (&Node{Name: "T", Type: TypeTrojan, Server: "a", Port: 1, Password: "p", Transport: &Transport{Type: "xhttp"}}).Validate(); err == nil {
		t.Error("trojan over xhttp validated")
	}
}
