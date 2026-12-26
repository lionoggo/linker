package linkerkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/secretstore"
)

// Secrets go to the phone's own store, never to a file under Linker's home;
// one an earlier version kept in the file moves there when first read.
func TestHostSecrets(t *testing.T) {
	home := t.TempDir()
	host := &fakeHost{t: t}
	old := secretstore.NewFileStore(filepath.Join(home, "secrets"))
	if err := old.Set("webdav-password", "hunter2-old"); err != nil {
		t.Fatal(err)
	}
	s := newHostSecrets(host, home)
	if k := s.Info().Kind; k != secretstore.KindKeychain && k != secretstore.KindKeystore {
		t.Fatalf("kind = %q", k)
	}
	if err := s.Set("assistant-anthropic", "sk-ant-test-0123456789"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.Get("assistant-anthropic"); err != nil || !ok || v != "sk-ant-test-0123456789" {
		t.Fatalf("get = %q %v %v", v, ok, err)
	}
	if host.secrets["assistant-anthropic"] != "sk-ant-test-0123456789" {
		t.Fatal("not in the phone's store")
	}
	if _, err := os.Stat(filepath.Join(home, "secrets", "assistant-anthropic.secret")); !os.IsNotExist(err) {
		t.Fatalf("written to a file: %v", err)
	}
	// Moved from the file on first read.
	if v, ok, _ := s.Get("webdav-password"); !ok || v != "hunter2-old" {
		t.Fatalf("old secret = %q %v", v, ok)
	}
	if host.secrets["webdav-password"] != "hunter2-old" {
		t.Fatal("the old secret did not move")
	}
	if _, ok, _ := old.Get("webdav-password"); ok {
		t.Fatal("the old secret is still in the file")
	}
	if err := s.Delete("assistant-anthropic"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get("assistant-anthropic"); ok {
		t.Fatal("still set after Delete")
	}
	if err := s.Delete("never-set"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("Bad Name", "x"); err == nil {
		t.Fatal("a bad name was kept")
	}
	if err := s.Set("long", strings.Repeat("x", secretstore.MaxValue+1)); err == nil {
		t.Fatal("a value over the limit was kept")
	}
}

// The daemon in the app keeps the assistant's key in the phone's store.
func TestManagerKeepsKeyInHost(t *testing.T) {
	dir := t.TempDir()
	host := &fakeHost{t: t, dir: dir}
	m, err := NewManager(dir, host)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	res, err := m.Call("POST", "/v1/assistant/key", []byte(`{"provider":"openai","key":"sk-test-0123456789abcdef"}`))
	if err != nil || res.Status != 200 {
		t.Fatalf("set key: %v %d %s", err, res.Status, res.Body)
	}
	found := false
	for _, v := range host.secrets {
		found = found || v == "sk-test-0123456789abcdef"
	}
	if !found {
		t.Fatalf("the key is not in the phone's store: %v", host.secrets)
	}
	res, _ = m.Call("GET", "/v1/assistant", nil)
	if !strings.Contains(string(res.Body), `"store":"`+newHostSecrets(host, "").Info().Kind+`"`) || strings.Contains(string(res.Body), "sk-test") {
		t.Fatalf("status: %s", res.Body)
	}
}
