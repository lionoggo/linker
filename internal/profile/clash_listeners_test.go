package profile

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func mihomoListeners(t *testing.T) (*Profile, []ImportWarning) {
	t.Helper()
	body, err := os.ReadFile("testdata/mihomo-listeners.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p, warns, err := ClashForImport(body)
	if err != nil {
		t.Fatal(err)
	}
	return p, warns
}

func TestClashListenersImport(t *testing.T) {
	p, warns := mihomoListeners(t)
	var got []string
	for _, l := range p.Listeners {
		got = append(got, l.Name+" "+l.Type+" "+l.Listen+" rules="+l.Rules+" policy="+l.Policy)
	}
	want := []string{
		"work-in mixed 0.0.0.0:7900 rules=work policy=",
		"media-in socks 127.0.0.1:7901 rules= policy=Media",
		"http-in http 0.0.0.0:7902 rules= policy=",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("listeners:\n%s", strings.Join(got, "\n"))
	}
	if u := p.Listeners[1].Users; len(u) != 1 || u[0].Username != "me" || u[0].Password != "s3cret" {
		t.Fatalf("users %+v", u)
	}
	if !slices.Equal(p.SubRules["work"], []string{"DOMAIN-SUFFIX,corp.example.com,DIRECT", "SUB-RULE,(NETWORK,udp),udp-only", "MATCH,Proxy"}) || len(p.SubRules["udp-only"]) != 2 {
		t.Fatalf("sub rules %v", p.SubRules)
	}
	if _, ok := p.SubRules["broken"]; ok {
		t.Fatal("a table whose every line was dropped is imported")
	}
	if !slices.Equal(p.Rules, []string{"SUB-RULE,(DOMAIN-SUFFIX,example.io),work", "IN-NAME,media-in,Media", "DOMAIN-SUFFIX,google.com,Proxy", "MATCH,DIRECT"}) {
		t.Fatalf("rules %v", p.Rules)
	}
	var w []string
	for _, x := range warns {
		w = append(w, x.Item+": "+x.Reason)
		if strings.Contains(x.Item+x.Reason, "s3cret") {
			t.Fatal("a warning shows a password")
		}
	}
	all := strings.Join(w, "\n")
	for _, s := range []string{
		`listener tun-in: type "tun" is not supported`,
		`listener redir-in: type "redir" is not supported`,
		`listener ss-in: type "shadowsocks" is not supported`,
		"listener browser: port 7891 is Linker's browser_listen",
		`listener http-in: sub-rule "missing" not imported`,
		`sub-rule broken: DOMAIN,x.example.com,Nowhere: policy "Nowhere" not imported`,
		`rule IN-NAME,tun-in,DIRECT: listener "tun-in" not imported`,
	} {
		if !strings.Contains(all, s) {
			t.Errorf("warnings lack %q:\n%s", s, all)
		}
	}
	// It builds as a profile of its own (FromClash).
	full, _, err := FromClash(must(os.ReadFile("testdata/mihomo-listeners.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := full.Resolve(nil); err != nil {
		t.Fatal(err)
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func TestImportLocalListeners(t *testing.T) {
	imported, _ := mihomoListeners(t)
	current := listenerProfile()
	current.Listeners[0].Name = "mine"
	current.Rules = []string{"IN-NAME,game,Proxy", "MATCH,DIRECT"}
	current.SubRules["deep"] = []string{"MATCH,DIRECT"}
	current.SubRules["work"] = []string{"SUB-RULE,(NETWORK,udp),deep", "MATCH,Proxy"}

	// Default: this computer's listeners stay; the table they use comes
	// along; the Proxy group is gone from the import, so game's policy
	// falls back; IN-NAME rules for the config's listeners are dropped.
	p, settings := ImportLocal(current, imported, nil)
	if len(p.Listeners) != 2 || p.Listeners[0].Name != "mine" || p.Listeners[0].Rules != "work" {
		t.Fatalf("listeners %+v", p.Listeners)
	}
	if p.SubRules["work"][0] != "DOMAIN-SUFFIX,corp.example.com,DIRECT" {
		t.Fatalf("the imported work table should win: %v", p.SubRules["work"])
	}
	i := slices.IndexFunc(settings, func(s LocalSetting) bool { return s.Key == LocalListeners })
	if i < 0 || settings[i].Overridden || !strings.Contains(settings[i].Current, "mine (127.0.0.1:7900)") || !strings.Contains(settings[i].Imported, "work-in (0.0.0.0:7900)") {
		t.Fatalf("settings %+v", settings)
	}
	notes := strings.Join(settings[i].Notes, "\n")
	if !strings.Contains(notes, "main rule IN-NAME,media-in,Media dropped: no listener media-in") {
		t.Fatalf("notes %s", notes)
	}
	if strings.Contains(strings.Join(p.Rules, "\n"), "media-in") {
		t.Fatalf("rules %v", p.Rules)
	}
	if _, err := p.Resolve(nil); err == nil || !strings.Contains(err.Error(), "Proxy") {
		// The current profile's game listener names Proxy, which the
		// import also has: it must resolve.
		if err != nil {
			t.Fatal(err)
		}
	}

	// A table only this computer has is carried over, with its SUB-RULE
	// tables; a gone group falls back to the main rules.
	current.Listeners[0].Rules = "mine-only"
	current.SubRules["mine-only"] = []string{"SUB-RULE,(NETWORK,udp),deep"}
	current.Groups = append(current.Groups, Group{Name: "Gone", Type: "select", Proxies: []string{"Tokyo"}})
	current.Listeners[1].Policy = "Gone"
	p, settings = ImportLocal(current, imported, nil)
	i = slices.IndexFunc(settings, func(s LocalSetting) bool { return s.Key == LocalListeners })
	notes = strings.Join(settings[i].Notes, "\n")
	for _, s := range []string{"sub-rule table mine-only kept from this computer", "sub-rule table deep kept from this computer", "listener game: Gone is not in the imported config; it uses the main rules"} {
		if !strings.Contains(notes, s) {
			t.Errorf("notes lack %q:\n%s", s, notes)
		}
	}
	if p.Listeners[1].Policy != "" || p.SubRules["deep"] == nil {
		t.Fatalf("%+v %v", p.Listeners, p.SubRules)
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatal(err)
	}

	// Override: the config's listeners, but none on this computer's ports.
	current = listenerProfile()
	current.Listen = "127.0.0.1:7902"
	p, settings = ImportLocal(current, imported, []string{LocalListeners})
	if len(p.Listeners) != 2 || p.Listeners[0].Name != "work-in" || p.Listeners[1].Name != "media-in" {
		t.Fatalf("listeners %+v", p.Listeners)
	}
	i = slices.IndexFunc(settings, func(s LocalSetting) bool { return s.Key == LocalListeners })
	if !settings[i].Overridden || !strings.Contains(strings.Join(settings[i].Notes, "\n"), "listener http-in left out: port 7902 is this computer's listen") {
		t.Fatalf("settings %+v", settings[i])
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatal(err)
	}
}
