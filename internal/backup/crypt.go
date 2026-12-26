package backup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"golang.org/x/crypto/scrypt"
)

// EncryptedFormat is the format of an encrypted backup file: a backup
// (Encode's JSON) sealed with a key made from a passphrase.
const EncryptedFormat = "linker-backup-encrypted"

// Errors from Decrypt: a wrong passphrase (or a changed header) and a
// file that is not an intact encrypted backup are told apart.
var (
	ErrPassphrase = errors.New("wrong passphrase")
	ErrDamaged    = errors.New("the encrypted backup is damaged")
)

// header is what is sealed with the backup as additional data: changing
// any of it makes the file fail to open.
type header struct {
	Format  string `json:"format"`
	Version int    `json:"version"`
	KDF     string `json:"kdf"`
	N       int    `json:"n"`
	R       int    `json:"r"`
	P       int    `json:"p"`
	Salt    string `json:"salt"`
	// Check is a value made from the key: a wrong passphrase gives
	// another, so it is told apart from damage without trying to open.
	Check string `json:"check"`
}

type envelope struct {
	header
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

// scrypt parameters for new files, and the most a file may ask for: a
// file (from a WebDAV server, say) chooses how much memory and time
// opening it takes, so only parameters close to Linker's own are run
// (at most 128 MiB: 128·N·r bytes).
const (
	kdfN, kdfR, kdfP = 1 << 15, 8, 1
	maxN             = 1 << 17
)

// MinPassphrase is the shortest passphrase Encrypt accepts, in
// characters (not bytes): ShortPassphrase checks it.
const MinPassphrase = 8

// ShortPassphrase reports whether p has fewer than MinPassphrase
// characters.
func ShortPassphrase(p string) bool { return utf8.RuneCountInString(p) < MinPassphrase }

var b64 = base64.StdEncoding

func keys(passphrase string, salt []byte, n, r, p int) (enc []byte, check string, err error) {
	k, err := scrypt.Key([]byte(passphrase), salt, n, r, p, 64)
	if err != nil {
		return nil, "", err
	}
	m := hmac.New(sha256.New, k[32:])
	m.Write([]byte("linker-backup-check"))
	return k[:32], b64.EncodeToString(m.Sum(nil)[:16]), nil
}

func aad(h header) []byte { b, _ := json.Marshal(h); return b }

// Encrypt seals plain (a backup file's bytes) with passphrase: scrypt
// (N 32768, r 8, p 1) and AES-256-GCM, the header as additional data.
func Encrypt(plain []byte, passphrase string) ([]byte, error) {
	if ShortPassphrase(passphrase) {
		return nil, errors.New("the passphrase must have at least 8 characters")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	enc, check, err := keys(passphrase, salt, kdfN, kdfR, kdfP)
	if err != nil {
		return nil, err
	}
	h := header{Format: EncryptedFormat, Version: 1, KDF: "scrypt", N: kdfN, R: kdfR, P: kdfP, Salt: b64.EncodeToString(salt), Check: check}
	block, err := aes.NewCipher(enc)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nil, nonce, plain, aad(h))
	return json.MarshalIndent(envelope{header: h, Nonce: b64.EncodeToString(nonce), Ciphertext: b64.EncodeToString(sealed)}, "", "  ")
}

// IsEncrypted reports whether b looks like an encrypted backup.
func IsEncrypted(b []byte) bool {
	var h struct {
		Format string `json:"format"`
	}
	return json.Unmarshal(b, &h) == nil && h.Format == EncryptedFormat
}

// Decrypt opens an encrypted backup: ErrPassphrase when the passphrase
// does not fit (or the header was changed), ErrDamaged when the file is
// not an intact encrypted backup.
func Decrypt(b []byte, passphrase string) ([]byte, error) {
	if len(b) > 2*MaxSize {
		return nil, ErrDamaged
	}
	var e envelope
	if err := json.Unmarshal(b, &e); err != nil || e.Format != EncryptedFormat {
		return nil, ErrDamaged
	}
	if e.Version != 1 || e.KDF != "scrypt" || e.N < 2 || e.N > maxN || e.N&(e.N-1) != 0 || e.R != kdfR || e.P != kdfP {
		return nil, ErrDamaged
	}
	salt, err1 := b64.DecodeString(e.Salt)
	nonce, err2 := b64.DecodeString(e.Nonce)
	sealed, err3 := b64.DecodeString(e.Ciphertext)
	if err1 != nil || err2 != nil || err3 != nil || len(salt) < 8 {
		return nil, ErrDamaged
	}
	enc, check, err := keys(passphrase, salt, e.N, e.R, e.P)
	if err != nil {
		return nil, ErrDamaged
	}
	if !hmac.Equal([]byte(check), []byte(e.Check)) {
		return nil, ErrPassphrase
	}
	block, err := aes.NewCipher(enc)
	if err != nil {
		return nil, ErrDamaged
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(nonce) != gcm.NonceSize() {
		return nil, ErrDamaged
	}
	plain, err := gcm.Open(nil, nonce, sealed, aad(e.header))
	if err != nil {
		return nil, ErrDamaged
	}
	return plain, nil
}
