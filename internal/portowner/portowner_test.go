package portowner

import (
	"net"
	"os"
	"testing"
)

// This test process listens on a port: Listening finds it.
func TestListeningFindsThisProcess(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	o, ok := Listening(ln.Addr().(*net.TCPAddr).Port)
	if !ok {
		t.Skip("this system does not say who listens (no lsof, no /proc)")
	}
	if o.PID != os.Getpid() || o.Name() == "" {
		t.Fatalf("owner %+v (%s), want pid %d", o, o.Name(), os.Getpid())
	}
}

func TestName(t *testing.T) {
	for exe, want := range map[string]string{
		"/Applications/Linker.app/Contents/MacOS/linker-app": "Linker",
		`C:\Program Files\Clash\clash.exe`:                   "clash",
		"/usr/bin/python3":                                   "python3",
		"nginx":                                              "nginx",
		"":                                                   "",
	} {
		if got := (Owner{Exe: exe}).Name(); got != want {
			t.Errorf("%q: %q, want %q", exe, got, want)
		}
	}
}
