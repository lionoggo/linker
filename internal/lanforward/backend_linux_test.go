package lanforward

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxSystem(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "sys/net/ipv4")
	os.MkdirAll(p, 0o755)
	os.WriteFile(filepath.Join(p, "ip_forward"), []byte("0\n"), 0o644)
	s := System{Proc: root}
	dir := t.TempDir()
	if err := Enable(dir, s, []string{"ipv4"}); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.Get("ipv4"); !on {
		t.Fatal("not on")
	}
	if err := Restore(dir, s); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.Get("ipv4"); on {
		t.Fatal("still on")
	}
	if _, err := s.Get("eth0"); err == nil {
		t.Fatal("unknown key")
	}
}
