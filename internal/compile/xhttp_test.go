package compile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

const xhttpProfile = `
proxies:
  - {name: RU, type: vless, server: ru.example.com, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, flow: xtls-rprx-vision,
     tls: {enabled: true, sni: www.apple.com, fingerprint: firefox, reality: {public_key: 0WOx43KCPMbdN4RKzO7dRrfqT0Q3ZCnZ3vOv3fGyO0A, short_id: 6ba85179}},
     transport: {type: xhttp, path: /xh, host: cdn.example.com, mode: packet-up, headers: {User-Agent: ua},
       extra: {xPaddingBytes: "100-1000", noGRPCHeader: true, downloadSettings: {address: 5.6.7.8}, xmux: {maxConcurrency: "16-32", future: 1}}}}
  - uri: "trojan://pw@hk.example.com:443#HK"
groups:
  - {name: Auto, type: url-test, proxies: [RU, HK]}
via:
  RU: HK
`

func compileXHTTP(t *testing.T, opt Options) (map[string]any, []string) {
	t.Helper()
	p, err := profile.Parse([]byte(xhttpProfile))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := SingBox(r, opt)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range res.Config["outbounds"].([]any) {
		if o.(obj)["tag"] == "RU" {
			return o.(obj), res.Warnings
		}
	}
	t.Fatal("no RU outbound")
	return nil, nil
}

func TestXHTTPOutbound(t *testing.T) {
	o, warns := compileXHTTP(t, Options{})
	if o["type"] != core.TypeXHTTP || o["uuid"] != "b831381d-6324-4d53-ad4f-8cda48b30811" || o["server"] != "ru.example.com" || o["server_port"] != 443 {
		t.Fatalf("outbound %v", o)
	}
	if _, ok := o["flow"]; ok {
		t.Error("flow kept: Vision does not work over XHTTP")
	}
	if _, ok := o["packet_encoding"]; ok {
		t.Error("packet_encoding is sing-box's VLESS option")
	}
	if o["detour"] != "HK" {
		t.Errorf("detour %v, want the chain's HK", o["detour"])
	}
	tls := o["tls"].(obj)
	if tls["server_name"] != "www.apple.com" || tls["reality"].(obj)["public_key"] != "0WOx43KCPMbdN4RKzO7dRrfqT0Q3ZCnZ3vOv3fGyO0A" || tls["utls"].(obj)["fingerprint"] != "firefox" {
		t.Errorf("tls %v", tls)
	}
	want := obj{"type": "xhttp", "host": "cdn.example.com", "path": "/xh", "mode": "packet-up", "headers": map[string]string{"User-Agent": "ua"},
		"extra": obj{"xPaddingBytes": "100-1000", "noGRPCHeader": true, "xmux": obj{"maxConcurrency": "16-32"}}}
	if !reflect.DeepEqual(o["transport"], want) {
		t.Errorf("transport\n got %#v\nwant %#v", o["transport"], want)
	}
	all := strings.Join(warns, "\n")
	for _, w := range []string{`flow "xtls-rprx-vision" does not work over xhttp`, "left out: downloadSettings, xmux.future"} {
		if !strings.Contains(all, w) {
			t.Errorf("warnings %q, want %q", warns, w)
		}
	}
}

// A Helper without XHTTP gets a line that refuses connections, not a
// config it would reject whole.
func TestXHTTPNoXHTTP(t *testing.T) {
	o, warns := compileXHTTP(t, Options{NoXHTTP: true})
	if o["type"] != "block" || o["detour"] != nil {
		t.Fatalf("outbound %v", o)
	}
	if !strings.Contains(strings.Join(warns, "\n"), "Helper does not run XHTTP") {
		t.Errorf("warnings %q", warns)
	}
}

func TestXHTTPExtraKeysAreScalarsOnly(t *testing.T) {
	out, dropped := xhttpExtra(map[string]any{"xPaddingBytes": map[string]any{"from": 1}, "noSSEHeader": true, "xmux": "x"})
	if !reflect.DeepEqual(out, obj{"noSSEHeader": true}) || !reflect.DeepEqual(dropped, []string{"xPaddingBytes", "xmux"}) {
		t.Errorf("%v %v", out, dropped)
	}
	for _, k := range append(append([]string{}, node.XHTTPExtraKeys...), node.XHTTPXMUXKeys...) {
		if k == "" || strings.ContainsAny(k, " ./") {
			t.Errorf("odd key %q", k)
		}
	}
}
