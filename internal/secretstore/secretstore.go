// Package secretstore keeps small secrets Linker needs later without a
// person typing them again (a WebDAV password, a backup passphrase):
// in the system keychain where there is one Linker can use, otherwise in
// an encrypted file under Linker's home. Values never go to argv, logs or
// state.json; callers keep only whether one is set.
package secretstore

import (
	"errors"
	"regexp"
)

// Kinds of store.
const (
	KindKeychain = "keychain" // macOS login keychain; on iPhone, the app's Keychain
	KindDPAPI    = "dpapi"    // Windows data protection, this user only
	KindFile     = "file"     // AES-256-GCM file, key in a 0600 file next to it
	KindKeystore = "keystore" // Android Keystore (the phone app keeps them)
)

// Store keeps named secrets.
type Store interface {
	// Get returns the secret and whether it is set.
	Get(name string) (string, bool, error)
	// Set stores the secret, replacing an earlier one.
	Set(name, value string) error
	// Delete removes it; removing one that is not set is no error.
	Delete(name string) error
	// Info says which kind of store this is and, when it is not the one
	// the platform would normally use, why.
	Info() Info
}

// Info describes a store.
type Info struct {
	Kind string `json:"kind"`
	// Note explains a fallback, e.g. the daemon runs as root and cannot
	// reach the login keychain. Empty otherwise.
	Note string `json:"note,omitempty"`
	// Code names the fallback for a translated text: root, no_tool or
	// no_keychain.
	Code string `json:"code,omitempty"`
}

// MaxValue is the longest secret kept, in bytes. It is kept small so the
// macOS keychain command line (the value in hex) stays short: a password
// or passphrase never needs more.
const MaxValue = 1024

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ErrName is returned for a name outside [a-z0-9-] (1 to 64 characters).
var ErrName = errors.New("secret name must be 1 to 64 of a-z, 0-9 and -")

// ErrTooLong is returned for a value longer than MaxValue.
var ErrTooLong = errors.New("secret is too long")

// Check says whether name and value can be kept: for stores outside this
// package (the phone app's).
func Check(name, value string) error { return check(name, value) }

func check(name, value string) error {
	if !validName.MatchString(name) {
		return ErrName
	}
	if len(value) > MaxValue {
		return ErrTooLong
	}
	return nil
}

// Open returns the store for Linker's home: the platform's own where
// Linker can use it (macOS keychain for a logged-in user, Windows DPAPI),
// else the encrypted file store in <home>/secrets.
func Open(home string) Store { return open(home) }
