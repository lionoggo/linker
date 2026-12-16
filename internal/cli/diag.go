package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
)

// diagWritten is `diag export` with a file: where it went and what is in it.
type diagWritten struct {
	Output  string `json:"output"`
	Format  string `json:"format"` // zip or json
	Bytes   int    `json:"bytes"`
	Logs    int    `json:"logs"`
	Events  int    `json:"events"`
	Version string `json:"version"`
	DryRun  bool   `json:"dry_run"`
}

// exportDiagnostics fetches the report and writes it as a zip
// (diagnostics.json and logs.txt) or, for a .json name, as JSON; with
// --output - the JSON goes to stdout. Files are written with mode 0600
// (on Windows, where modes do not apply, with the folder's permissions).
func exportDiagnostics(ctx context.Context, e *Env) (any, error) {
	out := e.Str("output")
	if out != "" && out != "-" {
		if err := checkOutputPath(out); err != nil {
			return nil, err
		}
	}
	var d api.Diagnostics
	if err := call(ctx, e, http.MethodGet, "/v1/diagnostics", nil, &d); err != nil {
		return nil, err
	}
	if out == "-" {
		return d, nil
	}
	if out == "" {
		out = daemon.DiagnosticsFilename(d.GeneratedAt) + ".zip"
	}
	format := "zip"
	var data []byte
	switch ext := strings.ToLower(filepath.Ext(out)); ext {
	case ".zip", ".json":
	default:
		return nil, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("--output %q: the report is a .zip or a .json file", out),
			Suggestion: "name the file report.zip or report.json, or use --output - for JSON on stdout"}
	}
	if strings.EqualFold(filepath.Ext(out), ".json") {
		format = "json"
		b, err := json.MarshalIndent(d, "", "  ")
		if err != nil {
			return nil, err
		}
		data = append(b, '\n')
	} else {
		b, err := daemon.DiagnosticsZip(d)
		if err != nil {
			return nil, err
		}
		data = b
	}
	res := diagWritten{Output: out, Format: format, Bytes: len(data), Logs: len(d.Logs), Events: len(d.Events), Version: d.Version, DryRun: dry(e)}
	if dry(e) {
		return res, nil
	}
	if err := writeFileMode(out, data, 0o600); err != nil {
		return nil, &api.Error{Code: api.CodeBadRequest, Message: err.Error(), Suggestion: "choose a writable path"}
	}
	return res, nil
}

func humanDiag(w io.Writer, v any) {
	switch r := v.(type) {
	case diagWritten:
		verb := "wrote"
		if r.DryRun {
			verb = "would write"
		}
		fmt.Fprintf(w, "%s %s (%s, %d bytes): %d log lines, %d events; no passwords, UUIDs, tokens or subscription URLs\n", verb, r.Output, r.Format, r.Bytes, r.Logs, r.Events)
	default:
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(w, string(b))
	}
}
