package secretstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// fileStore encrypts each secret with AES-256-GCM under a random key kept
// in <dir>/key (0600; the folder 0700). It keeps a secret out of backups,
// diagnostics and casual reading of the profile folder; it does not
// protect against someone who can read files as the same user.
type fileStore struct {
	dir  string
	note string
	code string
}

// NewFileStore is the encrypted file store in dir.
func NewFileStore(dir string) Store { return &fileStore{dir: dir} }

func (f *fileStore) Info() Info { return Info{Kind: KindFile, Note: f.note, Code: f.code} }

func (f *fileStore) path(name string) string { return filepath.Join(f.dir, name+".secret") }

func (f *fileStore) ready() error {
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(f.dir, 0o700)
}

// Errors Get reports about the key, so a caller can tell "set it again"
// apart from a disk that can't be read.
var (
	ErrKeyMissing = errors.New("secret store: the key is missing; set the secret again")
	ErrKeyDamaged = errors.New("secret store: the key file is damaged; set the secret again")
	ErrDamaged    = errors.New("secret store: a secret file is damaged; set it again")
)

// fileMu serialises writes to every file store in the process: two Sets
// must not each make a key, or one secret ends up under a key that lost.
var fileMu sync.Mutex

// key reads the store's key. With create set, a missing key is made and a
// damaged one is moved aside (key.damaged-<time>) and replaced, so a bad
// file never blocks setting secrets again. The caller holds fileMu when
// create is set.
func (f *fileStore) key(create bool) ([]byte, error) {
	p := filepath.Join(f.dir, "key")
	b, err := os.ReadFile(p)
	switch {
	case err == nil && len(b) == 32:
		return b, nil
	case err == nil && !create:
		return nil, ErrKeyDamaged
	case err == nil:
		aside := fmt.Sprintf("%s.damaged-%d", p, time.Now().UnixNano())
		if err := os.Rename(p, aside); err != nil {
			return nil, err
		}
	case !os.IsNotExist(err):
		return nil, err
	case !create:
		return nil, ErrKeyMissing
	}
	if err := f.ready(); err != nil {
		return nil, err
	}
	b = make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	// Written whole to a temporary file, then linked into place: another
	// process never reads half a key, and if it made one meanwhile, the
	// link fails and that key is used.
	tmp, err := os.CreateTemp(f.dir, "key.*.tmp")
	if err != nil {
		return nil, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if err := os.Link(name, p); err != nil {
		if os.IsExist(err) {
			return f.key(false)
		}
		// No hard links here (some file systems): create it exclusively.
		return f.createKeyExcl(p, b)
	}
	return b, syncDir(f.dir)
}

func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (f *fileStore) Set(name, value string) error {
	if err := check(name, value); err != nil {
		return err
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	key, err := f.key(true)
	if err != nil {
		return fmt.Errorf("secret store: %w", err)
	}
	aead, err := gcm(key)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	// The name is bound to the ciphertext: a file renamed to another
	// secret's name does not open.
	out := aead.Seal(nonce, nonce, []byte(value), []byte(name))
	return writeFile(f.path(name), out)
}

func (f *fileStore) Get(name string) (string, bool, error) {
	if err := check(name, ""); err != nil {
		return "", false, err
	}
	b, err := os.ReadFile(f.path(name))
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	key, err := f.key(false)
	if err != nil {
		if errors.Is(err, ErrKeyMissing) || errors.Is(err, ErrKeyDamaged) {
			return "", false, err
		}
		return "", false, fmt.Errorf("secret store: can't read the key: %w", err)
	}
	aead, err := gcm(key)
	if err != nil {
		return "", false, err
	}
	if len(b) < aead.NonceSize() {
		return "", false, ErrDamaged
	}
	plain, err := aead.Open(nil, b[:aead.NonceSize()], b[aead.NonceSize():], []byte(name))
	if err != nil {
		return "", false, ErrDamaged
	}
	return string(plain), true, nil
}

func (f *fileStore) Delete(name string) error {
	if err := check(name, ""); err != nil {
		return err
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	if err := os.Remove(f.path(name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// writeFile writes b with mode 0600 through a temporary file of its own
// and syncs file and folder around the rename, so a crash or a write at
// the same time never leaves half a secret.
func writeFile(path string, b []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	err = tmp.Chmod(0o600)
	if err == nil {
		_, err = tmp.Write(b)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
		return err
	}
	return syncDir(dir)
}

// createKeyExcl writes the key with O_EXCL where it can't be linked into
// place; if another process made one meanwhile, that one is used.
func (f *fileStore) createKeyExcl(p string, b []byte) ([]byte, error) {
	out, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if os.IsExist(err) {
		return f.key(false)
	}
	if err != nil {
		return nil, err
	}
	_, err = out.Write(b)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
		return nil, err
	}
	return b, syncDir(f.dir)
}
