package linkerkit

import (
	"path/filepath"
	"runtime"

	"github.com/chenhg5/linker/internal/secretstore"
)

// hostSecrets keeps the daemon's secrets in the phone's own store, through
// the app (Host): the Keychain on iOS, the Android Keystore on Android.
// Secrets an earlier version kept in the encrypted file under Linker's
// home move there the first time they are read, and leave the file.
type hostSecrets struct {
	host Host
	old  secretstore.Store // the earlier file store
	kind string
}

var _ secretstore.Store = (*hostSecrets)(nil)

func newHostSecrets(host Host, home string) *hostSecrets {
	kind := secretstore.KindKeychain
	if runtime.GOOS == "android" {
		kind = secretstore.KindKeystore
	}
	return &hostSecrets{host: host, old: secretstore.NewFileStore(filepath.Join(home, "secrets")), kind: kind}
}

func (h *hostSecrets) Info() secretstore.Info { return secretstore.Info{Kind: h.kind} }

func (h *hostSecrets) Get(name string) (string, bool, error) {
	if err := secretstore.Check(name, ""); err != nil {
		return "", false, err
	}
	if v := h.host.SecretGet(name); v != "" {
		return v, true, nil
	}
	// Kept by an earlier version in the file: move it.
	old, ok, err := h.old.Get(name)
	if err != nil || !ok {
		return "", false, nil
	}
	if err := h.host.SecretSet(name, old); err != nil {
		return old, true, nil // still readable; moved next time
	}
	_ = h.old.Delete(name)
	return old, true, nil
}

func (h *hostSecrets) Set(name, value string) error {
	if err := secretstore.Check(name, value); err != nil {
		return err
	}
	if err := h.host.SecretSet(name, value); err != nil {
		return err
	}
	_ = h.old.Delete(name)
	return nil
}

func (h *hostSecrets) Delete(name string) error {
	if err := secretstore.Check(name, ""); err != nil {
		return err
	}
	_ = h.old.Delete(name)
	return h.host.SecretDelete(name)
}
