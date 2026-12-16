package daemon

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/migration"
	"github.com/chenhg5/linker/internal/profile"
)

type migrationPreview struct {
	source, fingerprint string
	until               time.Time
}
type migrationState struct {
	mu       sync.Mutex
	sources  *migration.Detector
	previews map[string]migrationPreview
}

func (s *Service) DetectProfiles() api.ProfileDetection {
	return api.ProfileDetection{Profiles: s.migration.sources.Detect()}
}

// MigrateProfile never accepts a path or returns source bytes. A preview binds
// the selected ID and its content/modification time, expires, and is single use.
// The existing importer owns validation, backup, persistence and core reload.
func (s *Service) MigrateProfile(req api.ProfileMigration) (api.ProfileMigrationResult, error) {
	if req.ID == "" {
		return api.ProfileMigrationResult{}, errorf(api.CodeBadRequest, "choose an ID from profile detect", "configuration ID is required")
	}
	c, body, err := s.migration.sources.Read(req.ID)
	if err != nil {
		code := api.CodeInvalid
		if errors.Is(err, migration.ErrUnknown) {
			code = api.CodeNotFound
		}
		return api.ProfileMigrationResult{}, errorf(code, "detect configurations again for their current status", "configuration is unavailable")
	}
	if err := profile.CheckLocalKeys(req.Override); err != nil {
		return api.ProfileMigrationResult{}, errorf(api.CodeBadRequest, "override takes "+strings.Join(profile.LocalKeys, ", "), "%v", err)
	}
	fingerprint := migration.Fingerprint(c, body)
	importSource := func(dry bool) (api.ClashImportResult, error) {
		if c.Format == "surge" {
			return s.ImportSurge(api.SurgeImport{Conf: string(body), DryRun: dry, Override: req.Override})
		}
		return s.ImportClash(api.ClashImport{YAML: string(body), DryRun: dry, Override: req.Override})
	}
	if req.DryRun {
		out, err := importSource(true)
		if err != nil {
			return api.ProfileMigrationResult{}, errorf(api.CodeInvalid, "check the source application's configuration and supported policies", "configuration cannot be migrated")
		}
		out = privateMigrationResult(out, c.Format)
		s.migration.mu.Lock()
		defer s.migration.mu.Unlock()
		if s.migration.previews == nil {
			s.migration.previews = map[string]migrationPreview{}
		}
		now := time.Now()
		for id, p := range s.migration.previews {
			if now.After(p.until) || p.source == req.ID {
				delete(s.migration.previews, id)
			}
		}
		if len(s.migration.previews) >= 16 {
			return api.ProfileMigrationResult{}, errorf(api.CodeConflict, "wait for an earlier preview to expire", "too many pending migration previews")
		}
		id, until := backup.ID(), now.Add(10*time.Minute)
		s.migration.previews[id] = migrationPreview{req.ID, fingerprint, until}
		return api.ProfileMigrationResult{ClashImportResult: out, Source: c, PreviewID: id, ExpiresAt: until}, nil
	}
	s.migration.mu.Lock()
	defer s.migration.mu.Unlock()
	p, ok := s.migration.previews[req.PreviewID]
	if !ok || p.source != req.ID || time.Now().After(p.until) {
		return api.ProfileMigrationResult{}, actFirst(errorf(api.CodeConflict, "preview this configuration before importing", "migration preview is missing or expired"))
	}
	delete(s.migration.previews, req.PreviewID)
	if p.fingerprint != fingerprint {
		return api.ProfileMigrationResult{}, actFirst(errorf(api.CodeConflict, "preview the updated source configuration again", "source configuration changed after preview"))
	}
	out, err := importSource(false)
	if err != nil {
		return api.ProfileMigrationResult{}, errorf(api.CodeInvalid, "check recovery points and the current configuration before retrying", "configuration migration failed")
	}
	out = privateMigrationResult(out, c.Format)
	return api.ProfileMigrationResult{ClashImportResult: out, Source: c}, nil
}

var migrationAddress = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s,()"'<>]+`)
var migrationQuoted = regexp.MustCompile(`"(?:\\.|[^"\\])*"|'[^']*'`)

// Foreign labels can themselves contain share links or credential values. Keep
// diagnostics useful without returning quoted source values or node labels.
func privateMigrationResult(result api.ClashImportResult, format string) api.ClashImportResult {
	result.Dropped = slices.Clone(result.Dropped)
	result.Warnings = slices.Clone(result.Warnings)
	clean := func(s string) string {
		return migrationQuoted.ReplaceAllString(migrationAddress.ReplaceAllString(s, "[address hidden]"), "[value hidden]")
	}
	for i := range result.Dropped {
		if format != "surge" || !strings.HasPrefix(result.Dropped[i].Item, "[") {
			result.Dropped[i].Item = fmt.Sprintf("entry %d", i+1)
		}
		result.Dropped[i].Reason = clean(result.Dropped[i].Reason)
	}
	for i := range result.Warnings {
		result.Warnings[i] = clean(result.Warnings[i])
	}
	return result
}
