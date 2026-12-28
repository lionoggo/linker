package integration

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
	"github.com/chenhg5/linker/internal/export"
	"github.com/chenhg5/linker/internal/node"
)

// TestNodeShareAndExport runs node share and node export through the
// daemon, its API and the CLI. All credentials are made up.
func TestNodeShareAndExport(t *testing.T) {
	h := newHarness(t)
	const ssSecret, subSecret, snellSecret = "share-secret-1", "sub-secret-2", "snell-secret-3"
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "proxies:\n  - {name: Sub HK, type: trojan, server: hk.example.com, port: 443, password: "+subSecret+"}\n")
	}))
	defer sub.Close()
	h.ok(nil, "sub", "add", "--name", "air", "--url", sub.URL)
	h.ok(nil, "node", "import", "--text", "ss://aes-128-gcm:"+ssSecret+"@1.2.3.4:8388#Mine")
	h.ok(nil, "node", "import", "--text", "proxies:\n  - {name: Snelly, type: snell, server: sn.example.com, port: 443, psk: "+snellSecret+", version: 4}\n")

	// Share: placeholders by default, the real link with --secrets.
	var sh api.NodeShare
	h.ok(&sh, "node", "share", "--name", "Mine")
	if n, err := node.ParseURI(sh.URI); err != nil || n.Password != node.PlaceholderPassword || strings.Contains(sh.URI, ssSecret) || sh.Secrets || len(sh.Warnings) != 0 {
		t.Fatalf("share without secrets: %+v %v", sh, err)
	}
	h.ok(&sh, "node", "share", "--name", "Mine", "--secrets")
	if n, err := node.ParseURI(sh.URI); err != nil || n.Password != ssSecret || n.Name != "Mine" || !sh.Secrets {
		t.Fatalf("share with secrets: %+v %v", sh, err)
	}
	h.ok(&sh, "node", "share", "--name", "Sub HK")
	if sh.Source != "subscription:air" || len(sh.Warnings) != 1 || !strings.Contains(sh.Warnings[0], "subscription") {
		t.Fatalf("subscription node share: %+v", sh)
	}
	if code, _, errs := h.run("node", "share", "--name", "Snelly"); code != cli.ExitUnsupported || !strings.Contains(errs, "Clash") {
		t.Fatalf("snell share: exit %d %s", code, errs)
	}
	if code, _, _ := h.run("node", "share", "--name", "Ghost"); code != cli.ExitNotFound {
		t.Fatalf("unknown node: exit %d", code)
	}

	// Export to a file: placeholders and a normal mode without secrets,
	// 0600 with them; the subscription node is flagged.
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.yaml")
	var res struct {
		export.Result
		Output string `json:"output"`
	}
	h.ok(&res, "node", "export", "--format", "clash", "--output", plain)
	b, _ := os.ReadFile(plain)
	if strings.Contains(string(b), ssSecret) || strings.Contains(string(b), subSecret) || !strings.Contains(string(b), node.PlaceholderPassword) ||
		len(res.FromSubscription) != 1 || res.FromSubscription[0].Subscription != "air" || len(res.Nodes) != 3 {
		t.Fatalf("export without secrets: %+v\n%s", res.Result, b)
	}
	secret := filepath.Join(dir, "secret.yaml")
	h.ok(&res, "node", "export", "--format", "clash", "--secrets", "--output", secret)
	b, _ = os.ReadFile(secret)
	if !strings.Contains(string(b), ssSecret) || !strings.Contains(string(b), "# from subscription \"air\"") {
		t.Fatalf("export with secrets:\n%s", b)
	}
	if fi, err := os.Stat(secret); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("secret export mode: %v %v", fi.Mode(), err)
	}
	if imported, err := node.ParseSubscription(b); err != nil || len(imported.Nodes) != 3 {
		t.Fatalf("export does not import back: %v", err)
	}

	// The diagnostics report: a 0600 zip by default, JSON for a .json
	// name or on stdout, never a node password.
	var diag struct {
		Output string `json:"output"`
		Format string `json:"format"`
		DryRun bool   `json:"dry_run"`
	}
	report := filepath.Join(dir, "report.zip")
	if code, out, _ := h.run("diag", "export", "--output", report, "--dry-run"); code != cli.ExitDryRun || !strings.Contains(out, `"dry_run": true`) {
		t.Fatalf("dry run: exit %d %s", code, out)
	}
	if _, err := os.Stat(report); err == nil {
		t.Fatalf("dry run wrote %s", report)
	}
	h.ok(&diag, "diag", "export", "--output", report)
	b, _ = os.ReadFile(report)
	if diag.Format != "zip" || !bytes.HasPrefix(b, []byte("PK")) {
		t.Fatalf("zip report: %+v", diag)
	}
	if fi, err := os.Stat(report); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("report mode: %v %v", fi.Mode(), err)
	}
	h.ok(&diag, "diag", "export", "--output", filepath.Join(dir, "report.json"))
	b, _ = os.ReadFile(filepath.Join(dir, "report.json"))
	var full api.Diagnostics
	if err := json.Unmarshal(b, &full); err != nil || diag.Format != "json" || len(full.Profile.Nodes) != 3 {
		t.Fatalf("json report: %+v %v", diag, err)
	}
	if strings.Contains(string(b), ssSecret) || strings.Contains(string(b), subSecret) {
		t.Fatalf("a node password is in the report:\n%s", b)
	}
	if code, _, errs := h.run("diag", "export", "--output", filepath.Join(dir, "report.txt")); code != cli.ExitUsage || !strings.Contains(errs, ".zip or a .json") {
		t.Fatalf(".txt: exit %d %s", code, errs)
	}
	if _, err := os.Stat(filepath.Join(dir, "report.txt")); err == nil {
		t.Fatal("a .txt report was written")
	}
	var stdout api.Diagnostics
	h.ok(&stdout, "diag", "export", "--output", "-")
	if stdout.Version == "" || len(stdout.Profile.Nodes) != 3 {
		t.Fatalf("report on stdout: %+v", stdout)
	}

	// --profile adds where the time and memory go to the zip:
	// goroutines.txt, cpu.pprof and heap.pprof, with no node password in
	// them.
	profiled := filepath.Join(dir, "profiled.zip")
	h.ok(&diag, "diag", "export", "--output", profiled, "--profile", "1")
	zr, err := zip.OpenReader(profiled)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name], _ = io.ReadAll(rc)
		rc.Close()
	}
	zr.Close()
	if !strings.Contains(string(files["goroutines.txt"]), "goroutine ") || len(files["cpu.pprof"]) == 0 || len(files["heap.pprof"]) == 0 || files["diagnostics.json"] == nil {
		t.Fatalf("profiled report holds %d files: goroutines %d bytes, cpu %d bytes, heap %d bytes", len(files), len(files["goroutines.txt"]), len(files["cpu.pprof"]), len(files["heap.pprof"]))
	}
	var withMem api.Diagnostics
	if err := json.Unmarshal(files["diagnostics.json"], &withMem); err != nil || withMem.Memory == nil || withMem.Memory.HeapInUse == 0 || withMem.Memory.Goroutines == 0 {
		t.Fatalf("report memory: %+v (%v)", withMem.Memory, err)
	}
	if strings.Contains(string(files["goroutines.txt"]), ssSecret) {
		t.Fatal("a node password is in the goroutine stacks")
	}
	for _, bad := range [][]string{{"--output", "-", "--profile", "1"}, {"--output", filepath.Join(dir, "p.json"), "--profile", "1"}, {"--profile", "61"}} {
		if code, _, errs := h.run(append([]string{"diag", "export"}, bad...)...); code != cli.ExitUsage || !strings.Contains(errs, "profile") {
			t.Fatalf("%v: exit %d %s", bad, code, errs)
		}
	}

	// Links, for chosen nodes; snell has no link and is skipped with a reason.
	h.ok(&res, "node", "export", "--format", "links", "--name", "Mine", "--name", "Snelly", "--secrets")
	dec, _ := base64.StdEncoding.DecodeString(res.Content)
	if !strings.HasPrefix(string(dec), "ss://") || len(res.Skipped) != 1 || res.Skipped[0].Name != "Snelly" {
		t.Fatalf("links export: %+v %s", res.Result, dec)
	}
	h.ok(&res, "node", "export", "--format", "singbox")
	if !strings.Contains(res.Content, `"outbounds"`) || strings.Contains(res.Content, ssSecret) {
		t.Fatalf("sing-box export: %s", res.Content)
	}
	if code, _, _ := h.run("node", "export", "--format", "nope"); code != cli.ExitUsage {
		t.Fatalf("bad format: exit %d", code)
	}
	if code, _, _ := h.run("node", "export", "--format", "clash", "--name", "Ghost"); code != cli.ExitNotFound {
		t.Fatalf("unknown node: exit %d", code)
	}
}
