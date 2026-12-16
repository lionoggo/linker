package api

import "time"

// WebDAV is GET /v1/backups/webdav: where backups are uploaded. The
// password and the passphrase are never returned, only whether they are
// set. This computer's setting (state.json), not part of the profile.
type WebDAV struct {
	Enabled bool `json:"enabled"` // upload after each scheduled backup
	// URL is the folder's address: https, or http on this computer or the
	// local network only. No user or password in it.
	URL      string `json:"url,omitempty"`
	Username string `json:"username,omitempty"`
	// PlainHTTP is set for an http address: the password goes in the
	// clear (Basic authentication) over the local network.
	PlainHTTP   bool `json:"plain_http,omitempty"`
	PasswordSet bool `json:"password_set"`
	// IncludeSecrets uploads node credentials and subscription and module
	// addresses too, encrypted with the passphrase. Off: they are left
	// out (the public export).
	IncludeSecrets bool `json:"include_secrets"`
	PassphraseSet  bool `json:"passphrase_set"`
	// Keep is how many of this device's backups stay on the server (1 to
	// 100); older ones of this device are removed, nothing else.
	Keep int `json:"keep"`
	// ViaProxy uploads through Linker's own proxy port (Linker must be
	// on); off: directly.
	ViaProxy bool `json:"via_proxy"`
	// Device names this computer's files: linker-<device>-<time>.….
	Device string `json:"device"`
	// SecretStore is where the password and passphrase are kept: kind
	// keychain, dpapi or file, with a note when it is a fallback.
	SecretStore SecretStoreInfo `json:"secret_store"`
	LastUpload  *time.Time      `json:"last_upload,omitempty"`
	LastFile    string          `json:"last_file,omitempty"`
	LastError   string          `json:"last_error,omitempty"`
	Failures    int             `json:"failures,omitempty"`
	// Supported is false where Linker does not sync backups (the phones).
	Supported bool `json:"supported"`
}

// SecretStoreInfo says where secrets are kept.
type SecretStoreInfo struct {
	Kind string `json:"kind"`
	Note string `json:"note,omitempty"`
	// NoteCode says why the encrypted file is used where a system store
	// was expected (root, no_tool, no_keychain), for a translated text.
	NoteCode string `json:"note_code,omitempty"`
}

// WebDAVPatch is PATCH /v1/backups/webdav: only the fields given change.
// Password and Passphrase are write-only; Clear… remove them. Changing
// the server (scheme, host or port) forgets the saved password unless a
// new one comes with it: a password goes only to the server it was
// given for.
type WebDAVPatch struct {
	Enabled         *bool   `json:"enabled,omitempty"`
	URL             *string `json:"url,omitempty"`
	Username        *string `json:"username,omitempty"`
	Password        *string `json:"password,omitempty"`
	ClearPassword   bool    `json:"clear_password,omitempty"`
	IncludeSecrets  *bool   `json:"include_secrets,omitempty"`
	Passphrase      *string `json:"passphrase,omitempty"`
	ClearPassphrase bool    `json:"clear_passphrase,omitempty"`
	Keep            *int    `json:"keep,omitempty"`
	ViaProxy        *bool   `json:"via_proxy,omitempty"`
	Device          *string `json:"device,omitempty"`
	DryRun          bool    `json:"dry_run,omitempty"`
}

// WebDAVTest is POST /v1/backups/webdav/test: the folder was made (or
// found), a probe file written, listed and removed.
type WebDAVTest struct {
	DryRun bool `json:"dry_run,omitempty"`
	OK     bool `json:"ok"`
	Files  int  `json:"files"` // files in the folder
}

// WebDAVTestRequest is POST /v1/backups/webdav/test. With DryRun the
// setting and password are checked and the server is not contacted.
type WebDAVTestRequest struct {
	DryRun bool `json:"dry_run,omitempty"`
}

// WebDAVUploadRequest is POST /v1/backups/webdav/upload.
type WebDAVUploadRequest struct {
	DryRun bool `json:"dry_run,omitempty"`
}

// WebDAVUpload is what an upload did: the file written, whether it is
// encrypted (with credentials) or public, and this device's older files
// removed to keep Keep.
type WebDAVUpload struct {
	DryRun    bool     `json:"dry_run"`
	File      string   `json:"file"`
	Size      int      `json:"size"`
	Encrypted bool     `json:"encrypted"`
	Removed   []string `json:"removed"`
}

// WebDAV defaults and bounds.
const (
	WebDAVDefaultKeep = 30
	WebDAVMaxKeep     = 100
)

// WebDAVFiles is GET /v1/backups/webdav/files: the Linker backups in the
// folder, newest first, from every device.
type WebDAVFiles struct {
	Files []WebDAVFile `json:"files"`
}

// WebDAVFile is one backup in the folder.
type WebDAVFile struct {
	Name       string    `json:"name"`
	Device     string    `json:"device"`
	CreatedAt  time.Time `json:"created_at"` // from the name
	Size       int64     `json:"size"`
	Encrypted  bool      `json:"encrypted"` // with credentials, needs the passphrase
	ThisDevice bool      `json:"this_device"`
}
