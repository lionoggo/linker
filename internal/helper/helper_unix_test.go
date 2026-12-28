//go:build unix

package helper

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/chenhg5/linker/internal/core/remote"
)

// Other users are refused even when the socket file lets them connect:
// the kernel's peer credentials decide.
func TestServeRefusesOtherUsers(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getuid() != 0 {
		t.Skip("needs root on Linux to connect as another user")
	}
	sock, _ := serve(t, 4242)
	if err := os.Chmod(sock, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	py := `import socket,sys
s=socket.socket(socket.AF_UNIX,socket.SOCK_STREAM); s.connect(sys.argv[1])
s.sendall(b"POST "+sys.argv[2].encode()+b" HTTP/1.1\r\nHost: h\r\nContent-Length: 2\r\n\r\n{}")
s.settimeout(3)
try:
    d=s.recv(100)
except Exception:
    d=b""
sys.exit(0 if d.startswith(b"HTTP/1.1") else 3)`
	for _, path := range []string{"/info", "/ruleset/update?tag=a&format=binary"} {
		cmd := exec.Command("python3", "-c", py, sock, path)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
		if err := cmd.Run(); err == nil {
			t.Fatalf("%s: uid 65534 got an answer from a helper owned by uid 4242", path)
		}
	}
	// Root (the test itself) is allowed.
	if !remote.Dial(sock).Running() && remote.Dial(sock).Ping(context.Background()) != nil {
		t.Fatal("root refused")
	}
}

// A home reached through a symlink still counts as home.
func TestSanitizeSymlinkedHome(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	f := filepath.Join(link, "a.json")
	if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := `{"route": {"rule_set": [{"type": "local", "tag": "a", "format": "source", "path": "` + f + `"}]}}`
	if _, err := Sanitize([]byte(cfg), link, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

// /logs answers the owner (and root) only, like every other helper call:
// the core's lines can name sites and lines.
func TestLogsRefuseOtherUsers(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getuid() != 0 {
		t.Skip("needs root on Linux to connect as another user")
	}
	sock, _ := serve(t, 4242)
	if err := os.Chmod(sock, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	// Exit 0: answered; 3: refused (closed, reset or no answer).
	py := `import socket,sys
try:
    s=socket.socket(socket.AF_UNIX,socket.SOCK_STREAM); s.settimeout(3); s.connect(sys.argv[1])
    s.sendall(b"POST /logs HTTP/1.1\r\nHost: h\r\nContent-Length: 2\r\n\r\n{}")
    d=s.recv(100)
except OSError:
    d=b""
sys.exit(0 if d.startswith(b"HTTP/1.1 200") else 3)`
	cmd := exec.Command("python3", "-c", py, sock)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	var exit *exec.ExitError
	if err := cmd.Run(); err == nil {
		t.Fatal("uid 65534 read the logs of a helper owned by uid 4242")
	} else if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("uid 65534: %v, want refused (exit 3)", err)
	}
	// The owner's side (root here) reads them.
	if _, _, _, err := remote.Dial(sock).Logs(context.Background(), 0, ""); err != nil {
		t.Fatalf("root: %v", err)
	}
}

// Any Helper hands its owner the ends of its logs over its socket, and
// nobody else.
func TestHelperLogsOverSocket(t *testing.T) {
	sock, _ := serve(t, os.Getuid())
	dir := filepath.Join(filepath.Dir(sock), "d")
	if err := os.WriteFile(filepath.Join(dir, "crash.log"), []byte("fatal error: unexpected signal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "helper.log"), []byte("linker helper: starting pid 7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := remote.Dial(sock).HelperLogs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if l.Crash != "fatal error: unexpected signal\n" || l.Log != "linker helper: starting pid 7\n" || l.Dir != dir || l.CrashModified == nil {
		t.Fatalf("got %+v", l)
	}
	if runtime.GOOS != "linux" || os.Getuid() != 0 {
		return // the refusal below needs root to connect as another user
	}
	if err := os.Chmod(sock, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	py := `import socket,sys
try:
    s=socket.socket(socket.AF_UNIX,socket.SOCK_STREAM); s.settimeout(3); s.connect(sys.argv[1])
    s.sendall(b"POST /helper-logs HTTP/1.1\r\nHost: h\r\nContent-Length: 2\r\n\r\n{}")
    d=s.recv(100)
except OSError:
    d=b""
sys.exit(0 if d.startswith(b"HTTP/1.1 200") else 3)`
	owned, err := remote.Dial(sock).HelperLogs(context.Background())
	if err != nil || owned.Crash == "" {
		t.Fatalf("owner: %+v, %v", owned, err)
	}
	cmd := exec.Command("python3", "-c", py, sock)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	var exit *exec.ExitError
	if err := cmd.Run(); err == nil {
		t.Fatal("uid 65534 read the logs of a helper it does not own")
	} else if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("uid 65534: %v, want refused (exit 3)", err)
	}
}
