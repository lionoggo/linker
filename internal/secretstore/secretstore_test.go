package secretstore

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

const secret = "s3cret pass \"with\" quotes\nand a newline"

// The behaviour every store shares.
func roundTrip(t *testing.T, s Store) {
	t.Helper()
	if _, ok, err := s.Get("webdav-password"); ok || err != nil {
		t.Fatalf("unset: ok %v, %v", ok, err)
	}
	if err := s.Set("webdav-password", secret); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.Get("webdav-password"); !ok || err != nil || v != secret {
		t.Fatalf("get: %q %v %v", v, ok, err)
	}
	if err := s.Set("webdav-password", "second"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := s.Get("webdav-password"); v != "second" {
		t.Fatalf("replace: %q", v)
	}
	if err := s.Delete("webdav-password"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get("webdav-password"); ok {
		t.Fatal("still set after delete")
	}
	if err := s.Delete("webdav-password"); err != nil {
		t.Fatalf("delete twice: %v", err)
	}
	for _, bad := range []string{"", "Up", "a/b", "../key", strings.Repeat("a", 65)} {
		if err := s.Set(bad, "x"); err != ErrName {
			t.Errorf("name %q: %v", bad, err)
		}
	}
	if err := s.Set("long", strings.Repeat("x", MaxValue+1)); err != ErrTooLong {
		t.Errorf("long value: %v", err)
	}
}

func TestFileStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	s := NewFileStore(dir)
	roundTrip(t, s)
	if err := s.Set("webdav-password", secret); err != nil {
		t.Fatal(err)
	}
	// Nothing on disk holds the secret in the clear.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		if strings.Contains(string(b), "s3cret") {
			t.Fatalf("%s holds the secret in the clear", e.Name())
		}
		if fi, _ := e.Info(); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", e.Name(), fi.Mode().Perm())
		}
	}
	if fi, _ := os.Stat(dir); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", fi.Mode().Perm())
	}
	// A file renamed to another secret's name does not open.
	b, _ := os.ReadFile(filepath.Join(dir, "webdav-password.secret"))
	if err := os.WriteFile(filepath.Join(dir, "backup-passphrase.secret"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get("backup-passphrase"); err == nil {
		t.Fatal("a renamed secret opened")
	}
	// A damaged file, or a lost key, is an error, not an empty secret.
	b[len(b)-1] ^= 1
	if err := os.WriteFile(filepath.Join(dir, "webdav-password.secret"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get("webdav-password"); err == nil {
		t.Fatal("a damaged secret opened")
	}
	if err := s.Set("webdav-password", secret); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "key")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get("webdav-password"); err == nil {
		t.Fatal("opened without the key")
	}
	if s.Info().Kind != KindFile {
		t.Fatal(s.Info())
	}
}

// fakeSecurity is /usr/bin/security over a map: it records every argv,
// so a test can check the secret never is one.
type fakeSecurity struct {
	items map[string]string // account -> password
	argv  [][]string
	stdin []string
}

func (f *fakeSecurity) run(stdin string, args ...string) ([]byte, int, error) {
	f.argv = append(f.argv, args)
	f.stdin = append(f.stdin, stdin)
	if len(args) == 1 && args[0] == "-i" {
		// add-generic-password -U -s S -a A -l Linker -w HEX
		fields := strings.Fields(stdin)
		var acct, pw string
		for i := 0; i+1 < len(fields); i++ {
			switch fields[i] {
			case "-a":
				acct = fields[i+1]
			case "-w":
				pw = fields[i+1]
			}
		}
		if fields[0] != "add-generic-password" || acct == "" || pw == "" {
			return nil, 0, nil // security -i reports, but exits 0
		}
		f.items[acct] = pw
		return nil, 0, nil
	}
	acct := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-a" {
			acct = args[i+1]
		}
	}
	pw, ok := f.items[acct]
	switch args[0] {
	case "find-generic-password":
		if !ok {
			return nil, notFound, fmt.Errorf("security exited %d", notFound)
		}
		return []byte(pw + "\n"), 0, nil
	case "delete-generic-password":
		if !ok {
			return nil, notFound, fmt.Errorf("security exited %d", notFound)
		}
		delete(f.items, acct)
		return nil, 0, nil
	}
	return nil, 1, fmt.Errorf("unexpected %v", args)
}

// The keychain store passes the secret on stdin only, hex-encoded, and
// keeps one set of items per Linker home.
func TestKeychainNeverPutsTheSecretInArgv(t *testing.T) {
	f := &fakeSecurity{items: map[string]string{}}
	k := newKeychain("/Users/me/Library/Application Support/linker", f.run)
	roundTrip(t, k)
	if err := k.Set("webdav-password", secret); err != nil {
		t.Fatal(err)
	}
	enc := hex.EncodeToString([]byte(secret))
	for _, a := range f.argv {
		joined := strings.Join(a, " ")
		if strings.Contains(joined, "s3cret") || strings.Contains(joined, enc) {
			t.Fatalf("the secret is in argv: %v", a)
		}
	}
	var sawStdin bool
	for _, in := range f.stdin {
		if strings.Contains(in, "s3cret") {
			t.Fatalf("stdin holds the secret unencoded: %q", in)
		}
		sawStdin = sawStdin || strings.Contains(in, enc)
	}
	if !sawStdin {
		t.Fatal("the secret did not go through stdin")
	}
	other := newKeychain("/tmp/linker-preview", f.run)
	if _, ok, _ := other.Get("webdav-password"); ok {
		t.Fatal("another home sees this home's secret")
	}
	if k.Info().Kind != KindKeychain {
		t.Fatal(k.Info())
	}
}

// When security -i accepts the command but stores nothing (a locked
// keychain), Set says so instead of pretending.
func TestKeychainSetChecksItStored(t *testing.T) {
	k := newKeychain("/h", func(stdin string, args ...string) ([]byte, int, error) {
		if args[0] == "find-generic-password" {
			return nil, notFound, fmt.Errorf("security exited %d", notFound)
		}
		return nil, 0, nil
	})
	if err := k.Set("webdav-password", "x"); err == nil || !strings.Contains(err.Error(), "not stored") {
		t.Fatalf("err %v", err)
	}
}

// Open gives each platform's store; it is not written to here (tests do
// not touch a real keychain).
func TestOpenKind(t *testing.T) {
	info := Open(t.TempDir()).Info()
	want := map[string]string{"darwin": KindKeychain, "windows": KindDPAPI}[runtime.GOOS]
	if want == "" || (runtime.GOOS == "darwin" && os.Geteuid() == 0) {
		want = KindFile
	}
	if runtime.GOOS == "darwin" && info.Kind == KindFile && info.Note != "" {
		want = KindFile // a runner with no login keychain
	}
	if info.Kind != want {
		t.Fatalf("%s: kind %q, want %q", runtime.GOOS, info.Kind, want)
	}
	if runtime.GOOS == "darwin" && os.Geteuid() == 0 && info.Note == "" {
		t.Fatal("no note for the root fallback")
	}
}

// macOS falls back to the encrypted file, and says why, when there is
// no keychain to use.
func TestDarwinStoreFallbacks(t *testing.T) {
	home := t.TempDir()
	has := func(string, ...string) ([]byte, int, error) {
		return []byte(`    "/Users/me/Library/Keychains/login.keychain-db"`), 0, nil
	}
	none := func(string, ...string) ([]byte, int, error) {
		return []byte("security: SecKeychainCopyDefault: A default keychain could not be found."), 1, fmt.Errorf("security exited 1")
	}
	for _, c := range []struct {
		euid int
		run  runner
		kind string
	}{{501, has, KindKeychain}, {0, has, KindFile}, {501, nil, KindFile}, {501, none, KindFile}} {
		info := darwinStore(home, c.euid, c.run).Info()
		if info.Kind != c.kind || (c.kind == KindFile && (info.Note == "" || info.Code == "")) {
			t.Fatalf("euid %d: %+v", c.euid, info)
		}
	}
}

// A damaged key is reported as damaged, and the next Set moves it aside
// and starts over instead of failing for good.
func TestFileStoreRecoversFromDamagedKey(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	s := NewFileStore(dir)
	if err := s.Set("webdav-password", secret); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "key"), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get("webdav-password"); !errors.Is(err, ErrKeyDamaged) {
		t.Fatalf("damaged key: %v", err)
	}
	if err := s.Set("webdav-password", "new value"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.Get("webdav-password"); err != nil || !ok || v != "new value" {
		t.Fatalf("after a new key: %q %v %v", v, ok, err)
	}
	aside, _ := filepath.Glob(filepath.Join(dir, "key.damaged-*"))
	if len(aside) != 1 {
		t.Fatalf("damaged key not kept aside: %v", aside)
	}
	// Other secrets made under the old key now say so.
	if err := os.Remove(filepath.Join(dir, "key")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get("webdav-password"); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("missing key: %v", err)
	}
	if err := s.Set("backup-passphrase", "x"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get("webdav-password"); !errors.Is(err, ErrDamaged) {
		t.Fatalf("secret under the old key: %v", err)
	}
}

// Sets at the same time, from one store or several over the same folder,
// all end up readable: one key, no shared temporary file.
func TestFileStoreConcurrentSets(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := NewFileStore(dir)
			name := fmt.Sprintf("s-%d", i%16)
			if err := s.Set(name, name); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	s := NewFileStore(dir)
	for i := range 16 {
		name := fmt.Sprintf("s-%d", i)
		if v, ok, err := s.Get(name); err != nil || !ok || v != name {
			t.Fatalf("%s: %q %v %v", name, v, ok, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}
