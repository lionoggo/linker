package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

// legacyDNSFragmentWarning is a fixed text: it names no address, path or
// suffix of the backup.
const legacyDNSFragmentWarning = "Some DNS policies of this backup name a server address with an ignored #outbound suffix; it is removed, and they still resolve directly. Use a named resolver to choose an outbound."

type restorePreview struct {
	Profile *profile.Profile
	// Modules: the backup's modules; nil leaves the current ones.
	Modules  []backup.Module
	Selected map[string]string
	Base     string
	Until    time.Time
	Source   string
	Fetched  map[string]*subCache
}

func (s *Service) backupStore() backup.Store {
	return backup.Store{Dir: filepath.Join(s.home, "backups")}
}

// personalSelectionsLocked excludes the currently active network overlay.
// Reading live groups does not save or mutate state during export/preview.
// selectOnly drops saved choices for groups of p that are not select
// groups: a smart or url-test group (such as Linker's Auto, which was a
// speed-picked select group before) picks by itself, and a choice saved
// for it earlier means nothing. Choices for groups p does not have are
// kept, for the caller to judge.
func selectOnly(p *profile.Profile, selected map[string]string) map[string]string {
	out := make(map[string]string, len(selected))
	for g, m := range selected {
		if i := slices.IndexFunc(p.Groups, func(x profile.Group) bool { return x.Name == g }); i >= 0 && p.Groups[i].Type != profile.GroupSelect {
			continue
		}
		out[g] = m
	}
	return out
}

func (s *Service) personalSelectionsLocked() map[string]string {
	selected := selectOnly(s.prof, s.st.Selected)
	if selected == nil {
		selected = map[string]string{}
	}
	if s.core.Running() {
		if groups, err := s.core.Groups(); err == nil {
			for _, g := range groups {
				if _, overlaid := s.netOv.sel[g.Name]; !overlaid && g.Type == profile.GroupSelect && g.Selected != "" {
					selected[g.Name] = g.Selected
				}
			}
		}
	}
	return selected
}
func (s *Service) backupBaseLocked() string {
	b, _ := json.Marshal(struct {
		Revision string
		Selected map[string]string
		Modules  []backup.Module
	}{s.rev, s.personalSelectionsLocked(), s.backupModulesLocked()})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func (s *Service) saveBackupLocked(reason string) (backup.Info, error) {
	return s.saveBackupBeforeLocked(reason, backup.Change{})
}

func (s *Service) saveBackupBeforeLocked(reason string, change backup.Change) (backup.Info, error) {
	d, err := backup.Export(s.prof, s.personalSelectionsLocked(), s.backupModulesLocked(), true)
	if err != nil {
		return backup.Info{}, errorf(api.CodeInvalid, "check the current profile", "cannot snapshot current configuration")
	}
	info, err := s.backupStore().SaveBefore(d, reason, change)
	if errors.Is(err, backup.ErrNotPruned) {
		// Saved: the change may go ahead; the folder just grows.
		s.event("backup", "%v", err)
		return info, nil
	}
	if err != nil {
		return info, errorf(api.CodeInternal, "check free disk space and backup directory permissions; configuration was not replaced", "%v", err)
	}
	return info, nil
}

// Checkpoint saves a recovery point of the current configuration now, so a
// change made next (by hand or by an agent) can be undone with a restore.
func (s *Service) Checkpoint(req api.Checkpoint) (backup.Info, error) {
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "saved on request"
	}
	reason = cutText(reason, 200)
	change := nextChange(req.ChangeCode, req.ChangeArgs)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveBackupBeforeLocked(reason, change)
}

// nextChange is the change a recovery point is saved before: only a code
// the apps know, with the values it has.
func nextChange(code string, args map[string]string) backup.Change {
	names, ok := api.Summaries[code]
	if !ok {
		return backup.Change{}
	}
	change := backup.Change{ChangeCode: code}
	for _, n := range slices.Concat(names, []string{api.SumArgNewGroup, api.SumArgUntil}) {
		if v, ok := args[n]; ok {
			if change.ChangeArgs == nil {
				change.ChangeArgs = map[string]string{}
			}
			change.ChangeArgs[n] = cutText(v, 200)
		}
	}
	return change
}

// cutText is at most n bytes of s, never half a character.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// ChangeProfileWithBackup is the common transaction boundary for bulk editors
// such as the rules page. The callback modifies only its supplied clone and
// must not call other Service methods: the service lock is held throughout.
// No snapshot is written for dry-run, invalid, or unchanged configuration.
func (s *Service) ChangeProfileWithBackup(sm summary, dryRun bool, change func(*profile.Profile) error) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	if err := change(p); err != nil {
		return api.Change{}, err
	}
	return s.applyConfig(p, dryRun, sm, sm.text)
}
func bulkRulesChanged(before, after []string) bool {
	return backup.BulkRuleEdit(before, after)
}
func (s *Service) ExportBackup(req api.BackupExportRequest) (api.BackupExport, error) {
	// The passphrase first, outside s.mu: the saved one comes from the
	// secret store, and encrypting (scrypt) takes a moment.
	pass, err := s.exportPassphrase(req)
	if err != nil {
		return api.BackupExport{}, err
	}
	out, err := s.exportBackup(req)
	if err != nil || pass == "" {
		return out, err
	}
	enc, err := backup.Encrypt([]byte(out.Data), pass)
	if err != nil {
		return api.BackupExport{}, errorf(api.CodeInternal, "try again", "cannot encrypt the backup")
	}
	out.Data, out.Encrypted = string(enc), true
	out.Filename = strings.TrimSuffix(out.Filename, ".json") + ".enc"
	return out, nil
}

// exportPassphrase is the passphrase an export is encrypted with: the one
// given, the saved one, or none.
func (s *Service) exportPassphrase(req api.BackupExportRequest) (string, error) {
	switch {
	case req.Passphrase != "" && req.UseSavedPassphrase:
		return "", errorf(api.CodeBadRequest, "give a passphrase or use the saved one, not both", "two passphrases")
	case req.Passphrase != "":
		s.rememberSecret(req.Passphrase)
		if backup.ShortPassphrase(req.Passphrase) {
			return "", reason(errorf(api.CodeBadRequest, "use at least 8 characters", "the passphrase is too short"), api.ReasonBackupPassphraseShort, "min", backup.MinPassphrase)
		}
		return req.Passphrase, nil
	case req.UseSavedPassphrase:
		s.mu.Lock()
		set := s.st.WebDAV.PassphraseSet
		s.mu.Unlock()
		if !set {
			return "", reason(errorf(api.CodeBadRequest, "linker webdav set --passphrase-file …, or give a passphrase", "no backup passphrase is saved"), api.ReasonBackupNoPassphrase)
		}
		pass, err := s.readSecret(secretPassphrase, "passphrase")
		if err != nil {
			return "", err
		}
		return pass, nil
	}
	return "", nil
}

func (s *Service) exportBackup(req api.BackupExportRequest) (api.BackupExport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, selected, mods := s.prof, s.personalSelectionsLocked(), s.backupModulesLocked()
	if req.BackupID != "" {
		d, err := s.readBackupDoc(req.BackupID)
		if err != nil {
			return api.BackupExport{}, errorf(api.CodeNotFound, "choose an ID from profile list-backups", "cannot read recovery point")
		}
		p, selected, mods = d.Profile, selectOnly(d.Profile, d.Selected), d.Modules
	}
	d, err := backup.Export(p, selected, mods, req.IncludeSecrets)
	if err != nil {
		return api.BackupExport{}, errorf(api.CodeInvalid, "check the profile", "cannot export configuration")
	}
	b, err := backup.Encode(d)
	if err != nil || len(b) > backup.MaxSize {
		return api.BackupExport{}, errorf(api.CodeInvalid, "reduce configuration size", "backup cannot be encoded within 8 MiB")
	}
	return api.BackupExport{Data: string(b), Filename: "linker-" + d.CreatedAt.Format("20060102-150405") + ".linker-backup.json", IncludesSecrets: req.IncludeSecrets}, nil
}

// openBackup returns a backup file's document bytes: a plain backup as
// it is, an encrypted one opened with passphrase or, when none is given,
// the saved one. Errors: no passphrase (unauthorized, backup.encrypted),
// a wrong one (unauthorized, backup.passphrase), a damaged file
// (invalid, backup.damaged). Callers do not hold s.mu.
func (s *Service) openBackup(b []byte, passphrase string) ([]byte, error) {
	if !backup.IsEncrypted(b) {
		return b, nil
	}
	const hint = "give the passphrase the backup was encrypted with"
	if passphrase != "" {
		s.rememberSecret(passphrase)
	} else {
		s.mu.Lock()
		set := s.st.WebDAV.PassphraseSet
		s.mu.Unlock()
		if set {
			// The saved one; when it can't be read, ask for it.
			passphrase, _ = s.readSecret(secretPassphrase, "passphrase")
		}
	}
	if passphrase == "" {
		return nil, reason(errorf(api.CodeUnauthorized, hint, "this backup is encrypted"), api.ReasonBackupEncrypted)
	}
	plain, err := backup.Decrypt(b, passphrase)
	switch {
	case errors.Is(err, backup.ErrPassphrase):
		return nil, reason(errorf(api.CodeUnauthorized, hint, "wrong backup passphrase"), api.ReasonBackupPassphrase)
	case err != nil:
		return nil, damagedBackup()
	}
	return plain, nil
}

// damagedBackup: a file that says it is an encrypted backup but is not
// an intact one.
func damagedBackup() error {
	return reason(errorf(api.CodeInvalid, "choose another backup", "the encrypted backup is damaged"), api.ReasonBackupDamaged)
}
func (s *Service) ListBackups() (api.BackupList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, unreadable, err := s.allBackupsLocked()
	if err != nil {
		return api.BackupList{}, errorf(api.CodeInternal, "check the backup directory", "cannot list recovery points")
	}
	return api.BackupList{Backups: list, Unreadable: unreadable}, nil
}

// checkRestoreLocked validates against current resources without changing
// selections, network overlays, modules, or the core's desired selections.
// It drops from selected the choices of groups that no longer exist.
func (s *Service) checkRestoreLocked(p *profile.Profile, selected map[string]string, mods []backup.Module) error {
	prevSel, prevOv, prevWant, prevFiles := s.st.Selected, s.netOv, s.wantSel, s.compiledFiles
	if mods != nil {
		prevMetas, prevMods := s.swapModules(s.restoredModules(mods))
		defer func() { s.swapModules(prevMetas, prevMods); s.layerFixup() }()
	}
	s.geoMu.Lock()
	prevGeo := s.geoUsed
	s.geoMu.Unlock()
	defer func() {
		s.st.Selected = prevSel
		s.netOv = prevOv
		s.wantSel = prevWant
		s.compiledFiles = prevFiles
		s.geoMu.Lock()
		s.geoUsed = prevGeo
		s.geoMu.Unlock()
	}()
	s.st.Selected = maps.Clone(selected)
	n, known := s.Network()
	s.netOv = overlayFor(p, n, known, prevOv)
	r, err := s.resolve(p)
	if err != nil {
		return errorf(api.CodeInvalid, "check node, group, subscription and rule references", "backup profile validation failed")
	}
	for name, member := range selected {
		g, ok := r.Group(name)
		if !ok {
			// A choice left behind by a group deleted before the backup
			// was made: nothing to restore, and no reason to refuse.
			delete(selected, name)
			continue
		}
		if g.Type != profile.GroupSelect || !slices.Contains(g.Members, member) {
			return errorf(api.CodeInvalid, "refresh the required subscriptions before previewing again", "unavailable saved selection in group %q", name)
		}
	}
	if _, _, _, err := s.build(p); err != nil {
		return errorf(api.CodeInvalid, "check node, group, rule and resource settings", "backup core validation failed")
	}
	// The restore would refuse it too (applyConfig): say so in the preview.
	_, err = s.checkULAChange(p)
	return err
}
func (s *Service) PreviewRestore(req api.RestorePreviewRequest) (api.RestorePreview, error) {
	return s.PreviewRestoreContext(context.Background(), req)
}

func (s *Service) PreviewRestoreContext(ctx context.Context, req api.RestorePreviewRequest) (out api.RestorePreview, retErr error) {
	if req.WebDAVFile != "" {
		if req.Data != "" || req.BackupID != "" {
			return api.RestorePreview{}, errorf(api.CodeBadRequest, "provide data, backup_id or webdav_file, one of them", "one backup source is required")
		}
		data, err := s.webdavBackupData(ctx, req.WebDAVFile, req.Passphrase)
		if err != nil {
			return api.RestorePreview{}, err
		}
		req = api.RestorePreviewRequest{Data: data, ExpectRevision: req.ExpectRevision, ExpectBase: req.ExpectBase}
	}
	defer func() {
		out.IssueDetails = backupMessages(out.Issues)
		out.WarningDetails = backupMessages(out.Warnings)
	}()
	if req.Data != "" && backup.IsEncrypted([]byte(req.Data)) {
		data, err := s.openBackup([]byte(req.Data), req.Passphrase)
		if err != nil {
			return api.RestorePreview{}, err
		}
		req.Data = string(data)
	}
	if (req.Data == "") == (req.BackupID == "") {
		return api.RestorePreview{}, errorf(api.CodeBadRequest, "provide data or backup_id, not both", "one backup source is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.ExpectRevision != "" && req.ExpectRevision != s.rev {
		return api.RestorePreview{}, reason(actFirst(errorf(api.CodeConflict, "open Backup & restore to see what restoring that point would undo", "the profile changed after that change (revision is %s, expected %s); undoing it now would also undo the later changes", s.rev, req.ExpectRevision)), api.ReasonProfileConflict)
	}
	if req.ExpectBase != "" && req.ExpectBase != s.backupBaseLocked() {
		return api.RestorePreview{}, errorf(api.CodeConflict, "preview the current configuration again", "configuration, group choices or modules changed after the rule edit")
	}
	var d *backup.Document
	var err error
	source := "before backup import"
	if req.BackupID != "" {
		d, err = s.readBackupDoc(req.BackupID)
		source = "before rollback"
	} else {
		d, err = backup.Decode([]byte(req.Data))
	}
	if err != nil {
		return api.RestorePreview{}, errorf(api.CodeBadRequest, "use a supported Linker backup file or a listed recovery point", "invalid or unavailable backup")
	}
	prep, err := backup.Prepare(d, s.prof, s.backupModulesLocked())
	if err != nil {
		return api.RestorePreview{}, errorf(api.CodeInvalid, "re-export using Include credentials, or choose another recovery point", "backup contains inconsistent or invalid omission metadata")
	}
	p, issues := prep.Profile, prep.Issues
	if issues == nil {
		issues = []string{}
	}
	out = api.RestorePreview{IncludesSecrets: d.IncludesSecrets, Changes: []backup.Difference{}, Issues: issues, Warnings: []string{"The system proxy, enhanced-mode state and helper handoff state will remain unchanged."}, ExpiresAt: time.Now().Add(10 * time.Minute), BaseRevision: s.backupBaseLocked()}
	// Restore configuration, not activation state. Preserve enhanced mode even
	// when the file originated on a machine with a different mode.
	if p.TUN != s.prof.TUN {
		out.Warnings = append(out.Warnings, "The backup's enhanced-mode switch is not restored.")
	}
	p.TUN = s.prof.TUN
	// The automatic groups of an older Linker's backup become smart groups,
	// as on start (migrateAutoGroups), and choices saved for groups that
	// pick by themselves are dropped, not refused.
	migrateAutoGroups(p)
	// An older Linker's DNS policy server may carry mihomo's ignored
	// "#outbound" suffix (Prepare has matched omitted URLs with it already).
	// Remove it as on start, so such a backup still restores with the
	// direct behavior it always had. Say so without the address itself.
	if fixed := p.StripLegacyDNSFragments(); len(fixed) > 0 {
		out.Warnings = append(out.Warnings, legacyDNSFragmentWarning)
	}
	selected := selectOnly(p, d.Selected)
	out.Changes = append(backup.Diff(s.prof, p, s.personalSelectionsLocked(), selected), backup.ModuleDiff(s.backupModulesLocked(), prep.Modules)...)
	for _, name := range prep.MissingCredentials {
		out.Warnings = append(out.Warnings, nodeNoCredentials+name)
	}
	for _, name := range prep.ModulesNoAddr {
		out.Warnings = append(out.Warnings, moduleNoAddress+name)
	}
	if len(issues) > 0 {
		out.Warnings = append(out.Warnings, "Missing credentials or URLs: re-export the source with Include credentials enabled.")
		return out, nil
	}
	fetched, fetchIssues, fetchErr := s.fetchPreviewSubscriptionsLocked(ctx, p)
	if fetchErr != nil {
		return api.RestorePreview{}, fetchErr
	}
	if len(fetchIssues) > 0 {
		out.Issues = append(out.Issues, fetchIssues...)
		out.Warnings = append(out.Warnings, "Required subscriptions could not be read. Check their availability and preview again.")
		return out, nil
	}
	err = s.withStagedSubsLocked(fetched, func() error { return s.checkRestoreLocked(p, selected, prep.Modules) })
	if len(fetched) > 0 {
		out.Warnings = append(out.Warnings, "Required subscriptions were read for validation; no cache files are saved until you apply.")
	}
	if err != nil {
		// This error is deliberately constructed without imported values.
		issue := err.Error()
		var e *api.Error
		if errors.As(err, &e) && e.Code == api.CodeUnavailable && e.Suggestion != "" {
			issue = helperIssue + issue + "; " + e.Suggestion
		}
		out.Issues = append(out.Issues, issue)
		return out, nil
	}
	if s.restorePreviews == nil {
		s.restorePreviews = map[string]restorePreview{}
	}
	now := time.Now()
	for id, v := range s.restorePreviews {
		if now.After(v.Until) {
			delete(s.restorePreviews, id)
		}
	}
	if len(s.restorePreviews) >= 10 {
		return api.RestorePreview{}, errorf(api.CodeConflict, "wait for an earlier preview to expire", "too many pending previews")
	}
	id := backup.ID()
	s.restorePreviews[id] = restorePreview{Profile: p, Modules: prep.Modules, Selected: selected, Base: out.BaseRevision, Until: out.ExpiresAt, Source: source, Fetched: fetched}
	out.PreviewID = id
	out.CanApply = true
	return out, nil
}

// writeStateLocked persists only the existing state with the desired personal
// selections. No fields from state.json are ever read from a backup document.
// It is the durable write (synced to disk) for recovery and quit records.
func (s *Service) writeStateLocked() error { return s.writeState(true) }

// writeState replaces state.json atomically (a temporary file renamed over
// it), so a later save never truncates a recovery record. Durable writes
// also sync the file to disk first; routine ones (selections, reloads) skip
// the sync, and skip writing when nothing changed since the last write.
// This process is the file's only writer. Callers hold s.mu.
func (s *Service) writeState(durable bool) error {
	if s.home == "" {
		return nil // in memory only; see saveState
	}
	b, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return err
	}
	if !durable && s.stateWritten != nil && bytes.Equal(b, s.stateWritten) {
		return nil
	}
	path := s.statePath()
	temp := filepath.Join(s.home, ".restore-state-"+backup.ID())
	defer os.Remove(temp)
	if durable {
		err = backup.WriteFile(temp, b)
	} else {
		err = writeNewFile(temp, b)
	}
	if err != nil {
		return err
	}
	if err = os.Rename(temp, path); err != nil {
		os.Remove(temp)
		return err
	}
	s.stateWritten = b
	return nil
}

// writeNewFile creates path (mode 0600) and writes b without syncing it.
func writeNewFile(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
func (s *Service) RestoreBackup(req api.RestoreRequest) (result api.RestoreResult, retErr error) {
	defer func() { result.WarningDetails = backupMessages(result.Warnings) }()
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.restorePreviews[req.PreviewID]
	if !ok || time.Now().After(v.Until) {
		delete(s.restorePreviews, req.PreviewID)
		return api.RestoreResult{}, actFirst(errorf(api.CodeConflict, "preview the backup again", "restore preview is missing or expired"))
	}
	if v.Base != s.backupBaseLocked() {
		delete(s.restorePreviews, req.PreviewID)
		return api.RestoreResult{}, actFirst(errorf(api.CodeConflict, "preview the current configuration again", "configuration or group choices changed after preview"))
	}
	originalSubs := s.subs
	s.subs = maps.Clone(s.subs)
	for name, c := range v.Fetched {
		s.subs[name] = c
	}
	keepSubs := false
	defer func() {
		if !keepSubs {
			s.subs = originalSubs
		}
	}()
	if err := s.checkRestoreLocked(v.Profile, v.Selected, v.Modules); err != nil {
		return api.RestoreResult{}, err
	}
	if req.DryRun {
		return api.RestoreResult{Change: sum(api.SumRestoreValid, "restore preview is valid").change(api.Change{DryRun: true, Revision: s.rev})}, nil
	}
	if len(backup.Diff(s.prof, v.Profile, s.personalSelectionsLocked(), v.Selected))+len(backup.ModuleDiff(s.backupModulesLocked(), v.Modules)) == 0 {
		delete(s.restorePreviews, req.PreviewID)
		return api.RestoreResult{Change: unchanged(sum(api.SumRestoreUnchanged, "configuration unchanged").change(api.Change{Revision: s.rev}))}, nil
	}
	stagedSubs := s.subs
	s.subs = originalSubs
	point, err := s.saveBackupLocked(v.Source)
	s.subs = stagedSubs
	if err != nil {
		return api.RestoreResult{}, err
	}
	oldListen := s.prof.Listen
	oldSelected := s.st.Selected
	s.st.Selected = maps.Clone(v.Selected)
	if err = s.writeStateLocked(); err != nil {
		s.st.Selected = oldSelected
		return api.RestoreResult{}, errorf(api.CodeInternal, "check state file permissions; recovery point was retained", "could not save restored group choices")
	}
	var oldMetas []moduleMeta
	var oldMods map[string]*profile.Module
	if v.Modules != nil {
		oldMetas, oldMods = s.swapModules(s.restoredModules(v.Modules))
	}
	s.restoring = true
	ch, applyErr := s.apply(v.Profile, false, sum(api.SumRestored, "configuration restored"))
	s.restoring = false
	if !ch.Applied && v.Modules != nil {
		s.swapModules(oldMetas, oldMods)
		s.layerFixup()
	}
	if ch.Applied && v.Modules != nil {
		if err := s.saveRestoredModules(oldMetas); err != nil {
			result.Warnings = append(result.Warnings, "Module files could not be saved; check the data folder's permissions.")
		}
		_ = s.writeStateLocked()
	}
	if !ch.Applied {
		s.st.Selected = oldSelected
		if err = s.writeStateLocked(); err != nil {
			return api.RestoreResult{}, errorf(api.CodeInternal, "use the retained recovery point after fixing file permissions", "restore failed and group choices could not be restored")
		}
		if isHelperStateUnknown(applyErr) {
			return api.RestoreResult{}, applyErr // names no imported value
		}
		if applyErr != nil {
			return api.RestoreResult{}, errorf(api.CodeUnavailable, "configuration was not replaced; recovery point is available", "restore did not apply")
		}
	}
	delete(s.restorePreviews, req.PreviewID)
	result = api.RestoreResult{Change: ch, BackupID: point.ID}
	if ch.Applied {
		keepSubs = true
		for name, c := range v.Fetched {
			if err := s.saveSub(name, c); err != nil {
				result.Warnings = append(result.Warnings, "Subscription cache could not be saved; refresh subscriptions before restarting.")
			}
		}
	}
	if ch.Applied && s.st.SystemProxy && s.prof.Listen != oldListen {
		s.mu.Unlock()
		err := s.enableSystemProxy()
		s.mu.Lock()
		if err != nil {
			result.Warnings = append(result.Warnings, "The enabled system proxy could not be updated to the restored listener.")
			result.SystemProxyReason = proxyReason(err)
		}
	}
	if applyErr != nil {
		result.ReloadError = "Configuration was saved, but the core could not reload. The recovery point is available."
		result.Warnings = append(result.Warnings, result.ReloadError)
	}
	return result, nil
}

// Called with mu held; it releases the lock for bounded read-only network IO.
// Configuration and group choices are checked again before a preview is kept.
func (s *Service) fetchPreviewSubscriptionsLocked(ctx context.Context, p *profile.Profile) (map[string]*subCache, []string, error) {
	todo := []profile.Subscription{}
	for _, sub := range p.Subscriptions {
		old := slices.IndexFunc(s.prof.Subscriptions, func(v profile.Subscription) bool { return v.Name == sub.Name && v.URL == sub.URL })
		if old < 0 || len(s.subNodes(sub.Name)) == 0 {
			todo = append(todo, sub)
		}
	}
	fetched := map[string]*subCache{}
	issues := []string{}
	if len(todo) == 0 {
		return fetched, issues, nil
	}
	base := s.backupBaseLocked()
	client := s.http
	s.mu.Unlock()
	func() {
		defer s.mu.Lock()
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		for _, sub := range todo {
			// downloadHeader reads only its explicit arguments.
			body, _, err := s.downloadHeader(ctx, sub.URL, subUA(sub), client)
			if err != nil {
				issues = append(issues, "subscription unavailable: "+sub.Name)
				continue
			}
			parsed, err := node.ParseSubscription(body)
			if err != nil || len(parsed.Nodes) == 0 {
				issues = append(issues, "subscription has no usable nodes: "+sub.Name)
				continue
			}
			fetched[sub.Name] = &subCache{Nodes: node.Dedupe(parsed.Nodes, nil), Format: parsed.Format, UpdatedAt: time.Now().UTC()}
		}
	}()
	if base != s.backupBaseLocked() {
		return nil, nil, actFirst(errorf(api.CodeConflict, "preview again", "configuration changed while subscriptions were being checked"))
	}
	return fetched, issues, nil
}
