package secretstore

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dpapiStore encrypts each secret with Windows data protection for the
// current user (CryptProtectData) and keeps it in <dir>/<name>.dpapi.
// Another Windows user, or the file copied to another computer, cannot
// open it.
type dpapiStore struct{ dir string }

func (d *dpapiStore) Info() Info { return Info{Kind: KindDPAPI} }

func (d *dpapiStore) path(name string) string { return filepath.Join(d.dir, name+".dpapi") }

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

// take copies DPAPI's output and wipes and frees its buffer, so a
// decrypted secret doesn't linger in freed memory.
func take(out windows.DataBlob) []byte {
	buf := unsafe.Slice(out.Data, out.Size)
	b := append([]byte(nil), buf...)
	clear(buf)
	windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return b
}

func (d *dpapiStore) Set(name, value string) error {
	if err := check(name, value); err != nil {
		return err
	}
	if err := os.MkdirAll(d.dir, 0o700); err != nil {
		return err
	}
	var out windows.DataBlob
	// The name is the entropy: a file renamed to another secret's name
	// does not open.
	if err := windows.CryptProtectData(blob([]byte(value)), nil, blob([]byte(name)), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return err
	}
	return writeFile(d.path(name), take(out))
}

func (d *dpapiStore) Get(name string) (string, bool, error) {
	if err := check(name, ""); err != nil {
		return "", false, err
	}
	b, err := os.ReadFile(d.path(name))
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(b), nil, blob([]byte(name)), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return "", false, errors.New("secret store: cannot open a secret (another Windows user or computer?); set it again")
	}
	return string(take(out)), true, nil
}

func (d *dpapiStore) Delete(name string) error {
	if err := check(name, ""); err != nil {
		return err
	}
	if err := os.Remove(d.path(name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
