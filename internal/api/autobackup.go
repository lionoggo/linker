package api

import (
	"time"

	"github.com/chenhg5/linker/internal/backup"
)

// AutoBackupIntervals are the intervals a scheduled backup takes.
var AutoBackupIntervals = []string{"6h", "12h", "24h", "7d"}

// Scheduled backup defaults and bounds.
const (
	AutoBackupDefaultInterval = "24h"
	AutoBackupDefaultKeep     = 7
	AutoBackupMaxKeep         = 100
)

// AutoBackup is GET /v1/backups/schedule: scheduled backups of the
// configuration on this computer (the same format as recovery points,
// kept apart in their own folder, the newest Keep). It is this
// computer's setting (state.json), not part of the profile.
type AutoBackup struct {
	// Supported is false where Linker does not make scheduled backups
	// (the phone apps); the other fields are then empty.
	Supported bool   `json:"supported"`
	Enabled   bool   `json:"enabled"`
	Interval  string `json:"interval"` // AutoBackupIntervals
	Keep      int    `json:"keep"`     // 1 to AutoBackupMaxKeep
	// OnlyWhenChanged skips a scheduled backup when the configuration is
	// the same as at the last one.
	OnlyWhenChanged bool `json:"only_when_changed"`
	// LastRun is when the last backup was saved; LastCheck when one was
	// last due (saved or skipped as unchanged); NextRun when the next is
	// due, while enabled.
	LastRun   *time.Time `json:"last_run,omitempty"`
	LastCheck *time.Time `json:"last_check,omitempty"`
	NextRun   *time.Time `json:"next_run,omitempty"`
	// LastError is why the last attempt failed, and Failures how many
	// attempts in a row did; both clear on success.
	LastError string `json:"last_error,omitempty"`
	Failures  int    `json:"failures,omitempty"`
	// Backups is how many scheduled backups are kept now.
	Backups int `json:"backups"`
}

// AutoBackupPatch is PATCH /v1/backups/schedule: only the fields given
// change. With DryRun the answer is the schedule as it would be.
type AutoBackupPatch struct {
	Enabled         *bool   `json:"enabled,omitempty"`
	Interval        *string `json:"interval,omitempty"`
	Keep            *int    `json:"keep,omitempty"`
	OnlyWhenChanged *bool   `json:"only_when_changed,omitempty"`
	DryRun          bool    `json:"dry_run,omitempty"`
}

// AutoBackupRun is POST /v1/backups/run: save a scheduled backup now,
// whether or not the configuration changed.
type AutoBackupRun struct {
	DryRun bool `json:"dry_run,omitempty"`
}

// AutoBackupResult is the answer to POST /v1/backups/run.
type AutoBackupResult struct {
	DryRun bool         `json:"dry_run"`
	Saved  bool         `json:"saved"`
	Backup *backup.Info `json:"backup,omitempty"`
	// Upload is the WebDAV upload that followed, when WebDAV is on;
	// UploadError why it failed (the backup is saved either way).
	Upload      *WebDAVUpload `json:"upload,omitempty"`
	UploadError string        `json:"upload_error,omitempty"`
}
