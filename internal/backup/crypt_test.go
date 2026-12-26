package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestEncryptDecrypt(t *testing.T) {
	plain := []byte(`{"format":"linker-backup","profile":{"secret":"node-password-123"}}`)
	sealed, err := Encrypt(plain, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("node-password-123")) || !IsEncrypted(sealed) || IsEncrypted(plain) {
		t.Fatalf("sealed: %s", sealed)
	}
	if got, err := Decrypt(sealed, "correct horse"); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := Decrypt(sealed, "wrong horse!"); !errors.Is(err, ErrPassphrase) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if _, err := Encrypt(plain, "short"); err == nil {
		t.Fatal("a short passphrase")
	}
	var e map[string]any
	_ = json.Unmarshal(sealed, &e)
	change := func(k string, v any) []byte {
		m := map[string]any{}
		for a, b := range e {
			m[a] = b
		}
		m[k] = v
		b, _ := json.Marshal(m)
		return b
	}
	// The ciphertext or nonce changed: damaged, not a wrong passphrase.
	ct := []byte(e["ciphertext"].(string))
	ct[10] ^= 1
	for name, b := range map[string][]byte{
		"ciphertext": change("ciphertext", string(ct)),
		"nonce":      change("nonce", "AAAAAAAAAAAAAAAA"),
		"truncated":  sealed[:len(sealed)/2],
		"not base64": change("salt", "%%%"),
		"huge N":     change("n", 1<<30),
		"version":    change("version", 2),
		// Parameters past Linker's own: refused before scrypt runs (these
		// would take gigabytes of memory).
		"N 2^18":   change("n", 1<<18),
		"N 2^20":   change("n", 1<<20),
		"r 32":     change("r", 32),
		"p 16":     change("p", 16),
		"r 0":      change("r", 0),
		"N not 2^": change("n", 3000),
	} {
		start := time.Now()
		if _, err := Decrypt(b, "correct horse"); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(start); d > 50*time.Millisecond && name != "ciphertext" && name != "nonce" {
			t.Errorf("%s: took %v (scrypt ran?)", name, d)
		}
	}
	// The header is sealed with it: a changed parameter does not open.
	if _, err := Decrypt(change("r", 4), "correct horse"); err == nil {
		t.Fatal("a changed header opened")
	}
	if _, err := Decrypt(change("check", "AAAAAAAAAAAAAAAAAAAAAA=="), "correct horse"); err == nil {
		t.Fatal("a changed check opened")
	}
}

// The minimum counts characters, not bytes: eight Chinese characters are
// enough, seven (21 bytes) are not.
func TestPassphraseLengthInCharacters(t *testing.T) {
	if ShortPassphrase("口令口令口令口令") || !ShortPassphrase("口令口令口令口") || !ShortPassphrase("1234567") {
		t.Fatal("length is not counted in characters")
	}
	if _, err := Encrypt([]byte("{}"), "口令口令口令口"); err == nil {
		t.Fatal("seven characters were accepted")
	}
}
