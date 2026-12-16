package quickaction

import (
	"encoding/json"
	"strings"
	"testing"
)

// The forms providers' one-click import buttons use (Clash Verge Rev
// accepts the same).
func TestParseInstall(t *testing.T) {
	const tok = "s3cr3tTOKEN"
	for _, c := range []struct {
		link, name, url, host string
		insecure              bool
	}{
		// Encoded address and a name.
		{"linker://install-config?url=https%3A%2F%2Fsub.example.com%2Fapi%3Ftoken%3D" + tok + "&name=Air%20Cloud",
			"Air Cloud", "https://sub.example.com/api?token=" + tok, "https://sub.example.com/…", false},
		// Name first.
		{"linker://install-config?name=Air&url=https%3A%2F%2Fsub.example.com%2Fs%2F" + tok,
			"Air", "https://sub.example.com/s/" + tok, "https://sub.example.com/…", false},
		// Unencoded address: its own parameters follow url, in order.
		{"linker://install-config?url=https://sub.example.com/api?token=" + tok + "&flag=clash&name=Air",
			"Air", "https://sub.example.com/api?token=" + tok + "&flag=clash", "https://sub.example.com/…", false},
		// No name: the address's #fragment (here the link's), then its name=, then its host.
		{"linker://install-config?url=https://sub.example.com/s/" + tok + "#My%20Plan",
			"My Plan", "https://sub.example.com/s/" + tok, "https://sub.example.com/…", false},
		{"linker://install-config?url=https%3A%2F%2Fsub.example.com%2Fs%3Fname%3DFromURL%26t%3D" + tok,
			"FromURL", "https://sub.example.com/s?name=FromURL&t=" + tok, "https://sub.example.com/…", false},
		{"linker://install-config?url=https%3A%2F%2Fwww.example.net%2Fs",
			"example.net", "https://www.example.net/s", "https://www.example.net/…", false},
		// http is allowed, and marked.
		{"linker://install-config?url=http%3A%2F%2Fsub.example.com%2Fs&name=Old",
			"Old", "http://sub.example.com/s", "http://sub.example.com/…", true},
		// The preview app's scheme, upper case host.
		{"linker://INSTALL-CONFIG?url=https%3A%2F%2Fa.example%2Fs&name=A", "A", "https://a.example/s", "https://a.example/…", false},
	} {
		a, err := Parse(c.link, "linker")
		if err != nil {
			t.Errorf("%s: %v", c.link, err)
			continue
		}
		if a.Kind != KindInstall || a.SubName != c.name || a.SubURL != c.url || a.SubHost != c.host || a.Insecure != c.insecure || !a.NeedsConfirm() {
			t.Errorf("%s: got %+v", c.link, a)
		}
		// The window gets the name and the host, never the address.
		b, _ := json.Marshal(Pending{ID: "x", Action: a})
		if strings.Contains(string(b), tok) || strings.Contains(string(b), "/api") {
			t.Errorf("%s: the pending action carries the address: %s", c.link, b)
		}
	}
}

func TestParseInstallRejects(t *testing.T) {
	long := "linker://install-config?url=https%3A%2F%2Fsub.example.com%2F" + strings.Repeat("a", MaxSubURL) + "&name=x"
	for _, link := range []string{
		"linker://install-config",
		"linker://install-config?url=",
		"linker://install-config?url=%20&name=x",
		"linker://install-config?name=x",
		"linker://install-config?flag=clash&url=https%3A%2F%2Fa.example%2Fs", // an unknown parameter before url
		"linker://install-config?url=ftp%3A%2F%2Fa.example%2Fs",
		"linker://install-config?url=file%3A%2F%2F%2Fetc%2Fpasswd",
		"linker://install-config?url=javascript%3Aalert(1)",
		"linker://install-config?url=https%3A%2F%2F%2Fpath",                 // no host
		"linker://install-config?url=https%3A%2F%2Fu%3Ap%40a.example%2Fs",   // a user name and password
		"linker://install-config?url=https%3A%2F%2Fa.example%2Fs%0A&name=x", // control character
		"linker://install-config?url=https%3A%2F%2Fa.example%2Fs&url=https%3A%2F%2Fb.example%2Fs",
		"linker://install-config?url=https%3A%2F%2Fa.example%2Fs&name=a&name=b",
		"linker://install-config?url=https%3A%2F%2Fa.example%2Fs&name=" + strings.Repeat("n", MaxSubName+1),
		"linker://install-config/x?url=https%3A%2F%2Fa.example%2Fs",
		"linker://install-config?url=%zz",
		long,
		"linker://install-config?url=https%3A%2F%2Fa.example%2Fs" + strings.Repeat("&p=1", MaxLen/4), // link too long
	} {
		a, outcome, err := Decide(link, "linker", func(string) bool { return true })
		if err == nil || outcome != ShowWindow {
			t.Errorf("%.120s: accepted as %+v", link, a)
			continue
		}
		if strings.Contains(err.Error(), "a.example") || strings.Contains(err.Error(), "sub.example.com") {
			t.Errorf("%.120s: the error quotes the address: %v", link, err)
		}
	}
}

// An install is never trusted: it asks every time, even when every kind
// is trusted, and remembering does nothing.
func TestInstallAlwaysAsks(t *testing.T) {
	link := "linker://install-config?url=https%3A%2F%2Fsub.example.com%2Fs&name=Air"
	_, outcome, err := Decide(link, "linker", func(string) bool { return true })
	if err != nil || outcome != AskFirst {
		t.Fatalf("outcome %v, %v", outcome, err)
	}
	a, _ := Parse(link, "linker")
	var b Broker
	p := b.Offer(a)
	f := &fakeRunner{}
	trusted := false
	if _, done, err := Answer(&b, p.ID, true, true, f, func(string) { trusted = true }); err != nil || !done {
		t.Fatalf("answer: %v %v", done, err)
	}
	if trusted {
		t.Fatal("remember trusted install-config")
	}
	if len(f.calls) != 1 || f.calls[0] != "install Air https://sub.example.com/s" {
		t.Fatalf("calls %v", f.calls)
	}
}

// Look-alike hosts show as punycode, so аpple.com (Cyrillic а) does not
// read as apple.com in the dialog.
func TestInstallHostPunycode(t *testing.T) {
	a, err := Parse("linker://install-config?url=https%3A%2F%2F%D0%B0pple.com%2Fs&name=x", "linker")
	if err != nil || a.SubHost != "https://xn--pple-43d.com/…" {
		t.Fatalf("host %q, %v", a.SubHost, err)
	}
	a, err = Parse("linker://install-config?url=https%3A%2F%2FSub.Example.com%3A8443%2Fs&name=x", "linker")
	if err != nil || a.SubHost != "https://sub.example.com:8443/…" {
		t.Fatalf("host with port %q, %v", a.SubHost, err)
	}
}

// Format characters (U+202E reverses the text after it, U+200B is
// invisible) and other unprintable ones are refused in names and addresses.
func TestInstallRejectsInvisible(t *testing.T) {
	for _, link := range []string{
		"linker://install-config?url=https%3A%2F%2Fa.example%2Fs&name=%E2%80%AEevil",
		"linker://install-config?url=https%3A%2F%2Fa.example%2Fs&name=a%E2%80%8Bb",
		"linker://install-config?url=https%3A%2F%2Fa.example%2Fs%E2%80%AE",
		"linker://install-config?url=https%3A%2F%2Fa.example%2Fs&name=a%E3%80%80b", // ideographic space: not printable per Go
	} {
		if a, err := Parse(link, "linker"); err == nil {
			t.Errorf("%s: accepted as %+v", link, a)
		}
	}
}

// clash:// links (the takeover in Settings) may only add a subscription.
func TestDecideClash(t *testing.T) {
	a, outcome, err := DecideClash("clash://install-config?url=https%3A%2F%2Fsub.example.com%2Fs&name=Air", "linker")
	if err != nil || outcome != AskFirst || a.Kind != KindInstall || a.SubName != "Air" || a.SubURL != "https://sub.example.com/s" {
		t.Fatalf("install: %+v %v %v", a, outcome, err)
	}
	if _, outcome, _ := DecideClash("CLASH://install-config?url=https%3A%2F%2Fa.example%2Fs", "linker-preview"); outcome != AskFirst {
		t.Fatal("upper-case scheme refused")
	}
	for _, link := range []string{"clash://mode/global", "clash://open?page=rules", "clash://select?group=A&member=B", "clash://install-config", "linker://install-config?url=https%3A%2F%2Fa.example%2Fs", "clash:"} {
		if a, outcome, err := DecideClash(link, "linker"); err == nil || outcome != ShowWindow {
			t.Errorf("%s: accepted as %+v", link, a)
		}
	}
}

// Two answers with the same id: only one runs.
func TestTakeOnce(t *testing.T) {
	var b Broker
	p := b.Offer(Action{Kind: KindMode, Mode: "global"})
	got := make(chan bool, 8)
	for i := 0; i < 8; i++ {
		go func() { _, ok := b.Take(p.ID); got <- ok }()
	}
	n := 0
	for i := 0; i < 8; i++ {
		if <-got {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("taken %d times", n)
	}
}
