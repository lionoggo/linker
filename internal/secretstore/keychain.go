package secretstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// keychainService names Linker's items in the macOS keychain.
const keychainService = "dev.linker.secrets"

// runner runs the security tool with stdin and returns its standard
// output; exit is its exit code (0 when it ran fine).
type runner func(stdin string, args ...string) (out []byte, exit int, err error)

// keychain keeps secrets as generic passwords in the login keychain,
// through /usr/bin/security. The value never goes to argv: it is written
// to security -i on stdin (hex-encoded, so no quoting or newline can
// break the command), so it is not in ps output or any shell history.
type keychain struct {
	account string // suffix: the home's hash, so Linker Preview and tests keep their own
	run     runner
}

func newKeychain(home string, run runner) *keychain {
	h := sha256.Sum256([]byte(home))
	return &keychain{account: hex.EncodeToString(h[:4]), run: run}
}

func (k *keychain) Info() Info { return Info{Kind: KindKeychain} }

func (k *keychain) acct(name string) string { return name + "." + k.account }

// notFound is security's exit code for an item that is not there.
const notFound = 44

func (k *keychain) Get(name string) (string, bool, error) {
	if err := check(name, ""); err != nil {
		return "", false, err
	}
	out, exit, err := k.run("", "find-generic-password", "-s", keychainService, "-a", k.acct(name), "-w")
	if exit == notFound {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("keychain: cannot read the secret (%w)", err)
	}
	v, err := hex.DecodeString(strings.TrimSpace(string(out)))
	if err != nil {
		return "", false, errors.New("keychain: the stored secret is not Linker's; set it again")
	}
	return string(v), true, nil
}

func (k *keychain) Set(name, value string) error {
	if err := check(name, value); err != nil {
		return err
	}
	cmd := fmt.Sprintf("add-generic-password -U -s %s -a %s -l Linker -w %s\n", keychainService, k.acct(name), hex.EncodeToString([]byte(value)))
	if _, _, err := k.run(cmd, "-i"); err != nil {
		return fmt.Errorf("keychain: cannot store the secret (%w)", err)
	}
	// security -i does not fail on a failed command: read it back.
	got, ok, err := k.Get(name)
	if err != nil || !ok || got != value {
		return errors.New("keychain: the secret was not stored (is the login keychain locked?)")
	}
	return nil
}

func (k *keychain) Delete(name string) error {
	if err := check(name, ""); err != nil {
		return err
	}
	_, exit, err := k.run("", "delete-generic-password", "-s", keychainService, "-a", k.acct(name))
	if err != nil && exit != notFound {
		return fmt.Errorf("keychain: cannot remove the secret (%w)", err)
	}
	return nil
}

// runSecurity runs /usr/bin/security.
func runSecurity(stdin string, args ...string) ([]byte, int, error) {
	cmd := exec.Command("/usr/bin/security", args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.Bytes(), ee.ExitCode(), fmt.Errorf("security exited %d", ee.ExitCode())
	}
	return out.Bytes(), 0, err
}

// darwinStore picks the macOS store: the login keychain when this user
// has one, else the encrypted file with a note saying why. run is nil
// when the security tool is missing.
func darwinStore(home string, euid int, run runner) Store {
	dir := filepath.Join(home, "secrets")
	switch {
	case euid == 0:
		// A system service has no login keychain to write to.
		return &fileStore{dir: dir, code: "root", note: "Linker runs as a system service (root) and cannot use the login keychain: secrets are kept in an encrypted file in its folder"}
	case run == nil:
		return &fileStore{dir: dir, code: "no_tool", note: "the keychain tool is missing: secrets are kept in an encrypted file in Linker's folder"}
	}
	// A daemon started outside a login session (a LaunchDaemon with
	// UserName, an SSH session) may have no keychain to use.
	if out, _, err := run("", "default-keychain", "-d", "user"); err != nil || strings.TrimSpace(string(out)) == "" {
		return &fileStore{dir: dir, code: "no_keychain", note: "this session has no login keychain: secrets are kept in an encrypted file in Linker's folder"}
	}
	return newKeychain(home, run)
}
