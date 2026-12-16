package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/chenhg5/linker/internal/api"
)

// secretInput reads a secret for flag (and flag-file): "-" reads the
// first line of stdin, flag-file a file's first line. A secret given on
// the command line itself is refused: ps and shell history would keep it.
func secretInput(e *Env, flag string, stdinUsed *bool) (*string, error) {
	v, f := e.Str(flag), strings.TrimSpace(e.Str(flag+"-file"))
	if v != "" && v != "-" {
		return nil, &api.Error{Code: api.CodeBadRequest, Message: "--" + flag + " takes - (read it from stdin), not the secret itself",
			Suggestion: "echo it in: … --" + flag + " -, or use --" + flag + "-file <file>; a secret on the command line stays in ps and shell history"}
	}
	if v == "-" {
		f = "-"
	}
	if f == "" {
		return nil, nil
	}
	var b []byte
	var err error
	if f == "-" {
		if *stdinUsed {
			return nil, &api.Error{Code: api.CodeBadRequest, Message: "only one secret can come from stdin", Suggestion: "use --password-file or --passphrase-file for the other"}
		}
		*stdinUsed = true
		b, err = io.ReadAll(io.LimitReader(e.Stdin, 8<<10))
	} else {
		b, err = os.ReadFile(f)
	}
	if err != nil {
		return nil, &api.Error{Code: api.CodeNotFound, Message: err.Error()}
	}
	line, _, _ := strings.Cut(string(b), "\n")
	line = strings.TrimRight(line, "\r")
	if line == "" {
		return nil, &api.Error{Code: api.CodeBadRequest, Message: "no " + flag + " given", Suggestion: "put it on the first line"}
	}
	return &line, nil
}

func setWebDAV(ctx context.Context, e *Env) (any, error) {
	req := api.WebDAVPatch{DryRun: dry(e), ClearPassword: e.Bool("clear-password"), ClearPassphrase: e.Bool("clear-passphrase")}
	onOff := func(name string, dst **bool) error {
		switch v := e.Str(name); v {
		case "":
		case "true", "false":
			b := v == "true"
			*dst = &b
		default:
			return &api.Error{Code: api.CodeBadRequest, Message: "--" + name + " must be true or false"}
		}
		return nil
	}
	for name, dst := range map[string]**bool{"enabled": &req.Enabled, "include-secrets": &req.IncludeSecrets, "via-proxy": &req.ViaProxy} {
		if err := onOff(name, dst); err != nil {
			return nil, err
		}
	}
	for name, dst := range map[string]**string{"url": &req.URL, "username": &req.Username, "device": &req.Device} {
		if e.Has(name) {
			v := e.Str(name)
			*dst = &v
		}
	}
	if e.Has("keep") {
		v := e.Int("keep")
		req.Keep = &v
	}
	var stdinUsed bool
	var err error
	if req.Password, err = secretInput(e, "password", &stdinUsed); err != nil {
		return nil, err
	}
	if req.Passphrase, err = secretInput(e, "passphrase", &stdinUsed); err != nil {
		return nil, err
	}
	return do[api.WebDAV](ctx, e, http.MethodPatch, "/v1/backups/webdav", req)
}

func humanWebDAV(w io.Writer, v any) {
	d := v.(api.WebDAV)
	if !d.Supported {
		fmt.Fprintln(w, "backups are not synced here")
		return
	}
	if d.URL == "" {
		fmt.Fprintln(w, "WebDAV: not set up (linker webdav set --url https://… --username … --password -)")
		return
	}
	state := "off"
	if d.Enabled {
		state = "on: uploads after each scheduled backup"
	}
	fmt.Fprintf(w, "WebDAV: %s\nfolder: %s (user %q, password %s)\n", state, d.URL, d.Username, setOrNot(d.PasswordSet))
	if d.PlainHTTP {
		fmt.Fprintln(w, "warning: plain http: the password goes in the clear on the local network")
	}
	what := "without credentials (public)"
	if d.IncludeSecrets {
		what = "with credentials, encrypted with the passphrase (" + setOrNot(d.PassphraseSet) + ")"
	}
	via := "directly"
	if d.ViaProxy {
		via = "through Linker"
	}
	fmt.Fprintf(w, "uploads %s, %s, as linker-%s-…, keeping %d\n", what, via, d.Device, d.Keep)
	fmt.Fprintf(w, "secrets kept in: %s", d.SecretStore.Kind)
	if d.SecretStore.Note != "" {
		fmt.Fprintf(w, " (%s)", d.SecretStore.Note)
	}
	fmt.Fprintln(w)
	if d.LastUpload != nil {
		fmt.Fprintf(w, "last upload: %s %s\n", d.LastUpload.Local().Format("2006-01-02 15:04"), d.LastFile)
	}
	if d.LastError != "" {
		fmt.Fprintf(w, "last upload failed (%d in a row): %s\n", d.Failures, d.LastError)
	}
}

func setOrNot(b bool) string {
	if b {
		return "set"
	}
	return "not set"
}

func webdavCommands() []*Command {
	return []*Command{
		{
			Noun: "webdav", Verb: "show", Summary: "where backups are uploaded (WebDAV) and what the last upload did; passwords are never shown",
			Run: get[api.WebDAV]("/v1/backups/webdav"), Human: humanWebDAV,
		},
		{
			Noun: "webdav", Verb: "set", DryRun: true,
			Summary: "set up uploading backups to a WebDAV folder (unset flags keep their value)",
			Flags: []FlagSpec{
				{Name: "url", Kind: KindString, Usage: "the folder: https, or http only on this computer or the local network (the password then goes in the clear)"},
				{Name: "username", Kind: KindString, Usage: "the WebDAV user"},
				{Name: "password", Kind: KindString, Usage: "- reads the password from stdin (never on the command line)"},
				{Name: "password-file", Kind: KindString, Usage: "read the password from this file's first line"},
				{Name: "clear-password", Kind: KindBool, Usage: "forget the saved password"},
				{Name: "enabled", Kind: KindOnOff, Usage: "upload after each scheduled backup"},
				{Name: "include-secrets", Kind: KindOnOff, Usage: "upload node credentials and subscription addresses too, encrypted with the passphrase"},
				{Name: "passphrase", Kind: KindString, Usage: "- reads the encryption passphrase from stdin (at least 8 characters)"},
				{Name: "passphrase-file", Kind: KindString, Usage: "read the passphrase from this file's first line"},
				{Name: "clear-passphrase", Kind: KindBool, Usage: "forget the saved passphrase"},
				{Name: "keep", Kind: KindInt, Usage: "how many of this device's backups stay on the server, 1 to 100"},
				{Name: "via-proxy", Kind: KindOnOff, Usage: "upload through Linker's own proxy (Linker must be on)"},
				{Name: "device", Kind: KindString, Usage: "this computer's name in the file names (a-z, 0-9, -)"},
			},
			Example: "echo \"$DAV_PASSWORD\" | linker webdav set --url https://dav.example.com/linker --username me --password - --enabled",
			Examples: []string{
				"linker webdav set --include-secrets --passphrase-file ~/.linker-pass",
				"linker webdav set --keep 60 --via-proxy --dry-run",
			},
			Run: setWebDAV, Human: humanWebDAV,
		},
		{
			Noun: "webdav", Verb: "list", Summary: "the Linker backups in the WebDAV folder, from every device, newest first",
			Run: get[api.WebDAVFiles]("/v1/backups/webdav/files"),
			Human: func(w io.Writer, v any) {
				files := v.(api.WebDAVFiles).Files
				if len(files) == 0 {
					fmt.Fprintln(w, "no Linker backups in the folder")
				}
				for _, f := range files {
					kind := "public"
					if f.Encrypted {
						kind = "encrypted, with credentials"
					}
					mine := ""
					if f.ThisDevice {
						mine = " (this computer)"
					}
					fmt.Fprintf(w, "%s  %s%s  %s, %d bytes\n  %s\n", f.CreatedAt.Local().Format("2006-01-02 15:04"), f.Device, mine, kind, f.Size, f.Name)
				}
			},
		},
		{
			Noun: "webdav", Verb: "restore",
			Summary: "preview restoring a backup from the WebDAV folder; apply the reviewed preview with `linker profile restore --apply --preview <id>`",
			Flags: []FlagSpec{
				{Name: "file", Kind: KindString, Required: true, Usage: "the file's name from `linker webdav list`"},
				{Name: "passphrase", Kind: KindString, Usage: "- reads the passphrase of an encrypted backup from stdin (default: the saved one)"},
				{Name: "passphrase-file", Kind: KindString, Usage: "read the passphrase from this file's first line"},
			},
			Example: "linker webdav restore --file linker-macbook-20261203-100000.linker-backup.json",
			Run: func(ctx context.Context, e *Env) (any, error) {
				var stdinUsed bool
				pass, err := secretInput(e, "passphrase", &stdinUsed)
				if err != nil {
					return nil, err
				}
				req := api.RestorePreviewRequest{WebDAVFile: e.Str("file")}
				if pass != nil {
					req.Passphrase = *pass
				}
				return do[api.RestorePreview](ctx, e, http.MethodPost, "/v1/profile/restore/preview", req)
			},
			Human: humanRestoreBackup,
		},
		{
			Noun: "webdav", Verb: "test", DryRun: true, Summary: "check the WebDAV folder: make or find it, write a probe file, list and remove it",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.WebDAVTest](ctx, e, http.MethodPost, "/v1/backups/webdav/test", api.WebDAVTestRequest{DryRun: dry(e)})
			},
			Human: func(w io.Writer, v any) {
				t := v.(api.WebDAVTest)
				if t.DryRun {
					fmt.Fprintln(w, "the setting and password are in order; the server was not contacted")
					return
				}
				fmt.Fprintf(w, "WebDAV works: %d other files in the folder\n", t.Files)
			},
		},
		{
			Noun: "webdav", Verb: "upload", DryRun: true, Summary: "upload a backup of the current configuration now (public, or encrypted with credentials)",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.WebDAVUpload](ctx, e, http.MethodPost, "/v1/backups/webdav/upload", api.WebDAVUploadRequest{DryRun: dry(e)})
			},
			Human: func(w io.Writer, v any) {
				u := v.(api.WebDAVUpload)
				verb := "uploaded"
				if u.DryRun {
					verb = "would upload"
				}
				kind := "without credentials"
				if u.Encrypted {
					kind = "encrypted, with credentials"
				}
				fmt.Fprintf(w, "%s %s (%d bytes, %s)\n", verb, u.File, u.Size, kind)
				for _, r := range u.Removed {
					fmt.Fprintf(w, "removed older %s\n", r)
				}
			},
		},
	}
}
