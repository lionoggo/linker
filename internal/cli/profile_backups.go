package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/backup"
)

func exportProfileBackup(ctx context.Context, e *Env) (any, error) {
	if p := e.Str("file"); p != "" && p != "-" {
		if err := checkOutputPath(p); err != nil {
			return nil, err
		}
	}
	var out api.BackupExport
	if err := call(ctx, e, http.MethodPost, "/v1/profile/backup", api.BackupExportRequest{IncludeSecrets: e.Bool("include-secrets"), BackupID: e.Str("backup")}, &out); err != nil {
		return nil, err
	}
	path := e.Str("file")
	if path == "" {
		path = out.Filename
	}
	if path == "-" {
		return nil, &api.Error{Code: api.CodeBadRequest, Message: "backup exports require a file, not stdout", Suggestion: "use --file <path>"}
	}
	if err := checkOutputPath(path); err != nil {
		return nil, err
	}
	if !dry(e) {
		if err := backup.WriteFile(path, []byte(out.Data)); err != nil {
			return nil, &api.Error{Code: api.CodeInternal, Message: "cannot write backup file", Suggestion: "choose a new writable path; existing files are never overwritten"}
		}
	}
	result := map[string]any{"file": path, "includes_secrets": out.IncludesSecrets, "dry_run": dry(e)}
	if out.IncludesSecrets {
		result["warning"] = "This unencrypted file contains credentials and subscription URLs."
	}
	return result, nil
}
func restoreProfileBackup(ctx context.Context, e *Env) (any, error) {
	if e.Bool("apply") {
		if e.Str("preview") == "" || e.Str("file") != "" || e.Str("backup") != "" {
			return nil, &api.Error{Code: api.CodeBadRequest, Message: "apply requires only an existing --preview ID", Suggestion: "first run profile restore --file <path> or --backup <id>"}
		}
		return do[api.RestoreResult](ctx, e, http.MethodPost, "/v1/profile/restore", api.RestoreRequest{PreviewID: e.Str("preview"), DryRun: dry(e)})
	}
	if e.Str("preview") != "" {
		return nil, &api.Error{Code: api.CodeBadRequest, Message: "--preview is used with --apply"}
	}
	req := api.RestorePreviewRequest{BackupID: e.Str("backup"), ExpectRevision: e.Str("expect-revision"), ExpectBase: e.Str("expect-base")}
	if path := e.Str("file"); path != "" {
		if path == "-" {
			return nil, &api.Error{Code: api.CodeBadRequest, Message: "restore expects a file path", Suggestion: "use --file <path>"}
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, &api.Error{Code: api.CodeBadRequest, Message: "cannot open backup file"}
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, backup.MaxSize+1))
		if err != nil || len(b) > backup.MaxSize {
			return nil, &api.Error{Code: api.CodeBadRequest, Message: "cannot read backup within 8 MiB"}
		}
		req.Data = string(b)
	}
	return do[api.RestorePreview](ctx, e, http.MethodPost, "/v1/profile/restore/preview", req)
}
func humanRestoreBackup(w io.Writer, v any) {
	switch r := v.(type) {
	case api.RestorePreview:
		fmt.Fprintf(w, "%d changes; can_apply=%t\n", len(r.Changes), r.CanApply)
		for _, c := range r.Changes {
			fmt.Fprintf(w, "%s  %s  %s\n", c.Kind, c.Section, c.Name)
			if c.Before != "" {
				fmt.Fprintln(w, "  before:", c.Before)
			}
			if c.After != "" {
				fmt.Fprintln(w, "  after:", c.After)
			}
		}
		for _, s := range r.Issues {
			fmt.Fprintln(w, "missing or invalid:", s)
		}
		for _, s := range r.Warnings {
			fmt.Fprintln(w, "note:", s)
		}
		if r.CanApply {
			fmt.Fprintf(w, "Apply after reviewing: linker profile restore --apply --preview %s\n", r.PreviewID)
		}
	case api.RestoreResult:
		humanChange(w, r.Change)
		if r.BackupID != "" {
			fmt.Fprintln(w, "recovery point:", r.BackupID)
		}
	}
}
