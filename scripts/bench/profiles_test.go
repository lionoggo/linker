package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testSecrets() secrets {
	return secrets{SSKey: "AAECAwQFBgcICQoLDA0ODw==", UUID: "b831381d-6324-4d53-ad4f-8cda48b30811", RealityPub: "pubkeypubkeypubkey", ShortID: "0123abcd"}
}

// The desktop profile is the one `bench run` measures with, pointed at
// another server: given the same server and secrets, the same bytes.
func TestProfileCommandMatchesBench(t *testing.T) {
	s := testSecrets()
	t.Setenv("BENCH_SS_KEY", s.SSKey)
	t.Setenv("BENCH_VLESS_UUID", s.UUID)
	t.Setenv("BENCH_REALITY_PUBLIC_KEY", s.RealityPub)
	t.Setenv("BENCH_REALITY_SHORT_ID", s.ShortID)
	for _, size := range []string{"small", "large"} {
		out := filepath.Join(t.TempDir(), size+".yaml")
		err := cmdProfile([]string{"--size", size, "--server", serverIP + ":8388", "--vless-server", serverIP + ":8443",
			"--reality-sni", originHost, "--out", out})
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		want := clashYAML(profileSpec{large: size == "large", proto: "ss"}, benchNodes(s), false, "")
		if string(got) != want {
			t.Fatalf("%s: bench profile differs from the profile bench run uses", size)
		}
		if fi, _ := os.Stat(out); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: mode %v, want 0600", size, fi.Mode().Perm())
		}
	}
}

func TestProfileCommandSecretsFromFile(t *testing.T) {
	for _, k := range []string{"BENCH_SS_KEY", "BENCH_VLESS_UUID", "BENCH_REALITY_PUBLIC_KEY", "BENCH_REALITY_SHORT_ID"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	sec := filepath.Join(dir, "secrets.env")
	if err := os.WriteFile(sec, []byte("# test\nexport BENCH_SS_KEY=\"AAECAwQFBgcICQoLDA0ODw==\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "p.yaml")
	if err := cmdProfile([]string{"--size", "large", "--server", "bench.example:8388", "--secrets", sec, "--out", out}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	// Without a VLESS server every node is Shadowsocks.
	if n := strings.Count(string(got), "type: ss,"); n != largeNodes {
		t.Fatalf("%d Shadowsocks nodes, want %d", n, largeNodes)
	}
	if strings.Contains(string(got), "type: vless") {
		t.Fatal("VLESS node without --vless-server")
	}
	// A bad key is refused without echoing it.
	t.Setenv("BENCH_SS_KEY", "not-a-key-secretvalue")
	err := cmdProfile([]string{"--server", "bench.example:8388", "--out", out})
	if err == nil || strings.Contains(err.Error(), "secretvalue") {
		t.Fatalf("bad key: %v", err)
	}
}

// The large rule list is the same every run and its size is as documented.
func TestLargeRulesStable(t *testing.T) {
	a, b := largeRules(), largeRules()
	if len(a) != largeRuleCount+1 || a[len(a)-1] != "MATCH,Proxy" {
		t.Fatalf("%d rules, last %q", len(a), a[len(a)-1])
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("rule %d differs between calls", i)
		}
		if strings.Contains(a[i], "203.0.113.") || strings.Contains(a[i], "bench.test") {
			t.Fatalf("rule %q would match the benchmark's own traffic", a[i])
		}
	}
}
