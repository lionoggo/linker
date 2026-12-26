package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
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
	// Profile is how many seconds of CPU profile the zip holds (--profile).
	Profile int  `json:"profile_seconds,omitempty"`
	DryRun  bool `json:"dry_run"`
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
	secs := e.Int("profile")
	if secs != 0 {
		if secs < 1 || secs > daemon.ProfileMax {
			return nil, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("--profile %d: use 1 to %d seconds", secs, daemon.ProfileMax), Suggestion: "for example --profile 15"}
		}
		if out == "-" || strings.EqualFold(filepath.Ext(out), ".json") {
			return nil, &api.Error{Code: api.CodeBadRequest, Message: "--profile adds files to the .zip report", Suggestion: "leave out --output, or name a .zip file"}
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
		var extra []daemon.ZipFile
		if secs > 0 && !dry(e) {
			var p api.CPUReport
			if err := call(ctx, e, http.MethodGet, "/v1/diagnostics/profile?seconds="+strconv.Itoa(secs), nil, &p); err != nil {
				return nil, err
			}
			extra = daemon.ProfileFiles(p)
		}
		b, err := daemon.DiagnosticsZip(d, extra...)
		if err != nil {
			return nil, err
		}
		data = b
	}
	res := diagWritten{Output: out, Format: format, Bytes: len(data), Logs: len(d.Logs), Events: len(d.Events), Version: d.Version, Profile: secs, DryRun: dry(e)}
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
		if r.Profile > 0 {
			fmt.Fprintf(w, "with %ds of CPU profile (cpu.pprof), the goroutine stacks (goroutines.txt) and a heap profile (heap.pprof): code locations only\n", r.Profile)
		}
	default:
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(w, string(b))
	}
}
