package core

import "testing"

func TestValidateProbeURL(t *testing.T) {
	for _, u := range []string{"https://www.netflix.com/title/1", "https://chatgpt.com:443/cdn-cgi/trace", "https://m.youtube.com/premium?x=1"} {
		if err := ValidateProbeURL(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{
		"http://www.netflix.com/", "ftp://a.com/", "https://a.com:8443/", "https://user:pw@a.com/",
		"https://127.0.0.1/", "https://[::1]/", "https://10.0.0.1/", "https://2130706433/", "https://0x7f000001/",
		"https://localhost/", "https://a.localhost/", "https://printer.local/", "https://router.lan/", "https://svc.internal/",
		"https://nas.home.arpa/", "https://intranet/", "https://a_b.com/", "https:///x", "://",
	} {
		if err := ValidateProbeURL(u); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
	if err := ValidateProbe(ProbeRequest{Method: "POST", URL: "https://a.com/"}); err == nil {
		t.Error("POST accepted")
	}
	if err := ValidateProbe(ProbeRequest{Method: "HEAD", URL: "https://a.com/", MaxBody: MaxProbeBody}); err != nil {
		t.Error(err)
	}
	if ProbeHeader("user-agent") != "User-Agent" || ProbeHeader("Cookie") != "" || ProbeHeader("Authorization") != "" {
		t.Error("header whitelist")
	}
}
