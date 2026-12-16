package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/node"
)

// The folder's Linker backups are listed (every device, newest first);
// one previews like a backup file: a public one keeps this computer's
// secrets for nodes of the same name and destination, an encrypted one
// opens with the passphrase; a wrong passphrase and a damaged file are
// different errors.
func TestWebDAVRestorePreview(t *testing.T) {
	s, srv := webdavService(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return now }
	if _, err := s.SetWebDAV(api.WebDAVPatch{URL: ptr(srv.URL + "/dav"), Username: ptr("alice"), Password: ptr(davPassword), Device: ptr("box")}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	public, err := s.UploadWebDAV(ctx, api.WebDAVUploadRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetWebDAV(api.WebDAVPatch{IncludeSecrets: ptr(true), Passphrase: ptr(davPhrase)}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	sealed, err := s.UploadWebDAV(ctx, api.WebDAVUploadRequest{})
	if err != nil {
		t.Fatal(err)
	}
	srv.PutFile("/dav/linker-laptop-20261201-080000.linker-backup.json", []byte("{}"))
	srv.PutFile("/dav/readme.txt", []byte("x"))
	list, err := s.WebDAVFiles(ctx)
	if err != nil || len(list.Files) != 3 || list.Files[0].Name != sealed.File || !list.Files[0].Encrypted || !list.Files[0].ThisDevice ||
		list.Files[2].Device != "laptop" || list.Files[2].ThisDevice {
		t.Fatalf("list: %+v %v", list, err)
	}
	// Public: the node's password is not in the file, but this computer
	// has the same node (name and destination): its secret is kept.
	v, err := s.PreviewRestore(api.RestorePreviewRequest{WebDAVFile: public.File})
	if err != nil || !v.CanApply || len(v.Issues) != 0 {
		t.Fatalf("public preview: %+v %v", v, err)
	}
	// Encrypted: the saved passphrase opens it; a given one too.
	if v, err := s.PreviewRestore(api.RestorePreviewRequest{WebDAVFile: sealed.File}); err != nil || !v.CanApply || !v.IncludesSecrets {
		t.Fatalf("encrypted preview: %+v %v", v, err)
	}
	if v, err := s.PreviewRestore(api.RestorePreviewRequest{WebDAVFile: sealed.File, Passphrase: davPhrase}); err != nil || !v.CanApply {
		t.Fatalf("with passphrase: %+v %v", v, err)
	}
	code := func(err error) string {
		var e *api.Error
		if errors.As(err, &e) {
			return e.Code
		}
		return ""
	}
	if _, err := s.PreviewRestore(api.RestorePreviewRequest{WebDAVFile: sealed.File, Passphrase: "wrong passphrase"}); code(err) != api.CodeUnauthorized {
		t.Fatalf("wrong passphrase: %v", err)
	}
	b := srv.Files()["/dav/"+sealed.File]
	damaged := strings.Replace(string(b), `"ciphertext": "`, `"ciphertext": "AAAA`, 1)
	srv.PutFile("/dav/"+sealed.File, []byte(damaged))
	if _, err := s.PreviewRestore(api.RestorePreviewRequest{WebDAVFile: sealed.File}); code(err) != api.CodeInvalid {
		t.Fatalf("damaged: %v", err)
	}
	for _, bad := range []string{"../state.json", "readme.txt", "linker-box-20261203-100000.linker-backup.json/../x"} {
		if _, err := s.PreviewRestore(api.RestorePreviewRequest{WebDAVFile: bad}); code(err) != api.CodeBadRequest {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := s.PreviewRestore(api.RestorePreviewRequest{WebDAVFile: public.File, BackupID: "x"}); code(err) != api.CodeBadRequest {
		t.Fatalf("two sources: %v", err)
	}
}

// A public backup restored on another computer: the node without
// credentials is kept and marked, the preview says so, it compiles to an
// outbound that refuses connections (its server gets nothing), exports
// leave it out; importing its link again fills it in and it works.
func TestRestoreMarksMissingCredentials(t *testing.T) {
	src, srv := webdavService(t)
	if _, err := src.SetWebDAV(api.WebDAVPatch{URL: ptr(srv.URL + "/dav"), Username: ptr("alice"), Password: ptr(davPassword)}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	up, err := src.UploadWebDAV(ctx, api.WebDAVUploadRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// Another computer, same WebDAV folder, without the node.
	dst, _ := newBackupService(t)
	dst.secrets = src.secrets
	if _, err := dst.SetWebDAV(api.WebDAVPatch{URL: ptr(srv.URL + "/dav"), Username: ptr("alice"), Password: ptr(davPassword)}); err != nil {
		t.Fatal(err)
	}
	v, err := dst.PreviewRestore(api.RestorePreviewRequest{WebDAVFile: up.File})
	if err != nil || !v.CanApply {
		t.Fatalf("preview: %+v %v", v, err)
	}
	var marked bool
	for _, w := range v.WarningDetails {
		marked = marked || w.Code == "missing_credentials" && w.Params["name"] == "Tokyo"
	}
	if !marked {
		t.Fatalf("warnings: %+v", v.WarningDetails)
	}
	if _, err := dst.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID}); err != nil {
		t.Fatal(err)
	}
	nodes, err := dst.Nodes(false)
	if err != nil {
		t.Fatal(err)
	}
	var tokyo *api.NodeInfo
	for i := range nodes.Nodes {
		if nodes.Nodes[i].Name == "Tokyo" {
			tokyo = &nodes.Nodes[i]
		}
	}
	if tokyo == nil || !tokyo.MissingCredentials {
		t.Fatalf("not marked: %+v", tokyo)
	}
	cfg, err := dst.Compiled()
	if err != nil {
		t.Fatal(err)
	}
	if typ := outboundType(t, cfg, "Tokyo"); typ != "block" {
		t.Fatalf("Tokyo is a %q outbound", typ)
	}
	if strings.Contains(string(cfg), "203.0.113.10") {
		t.Fatal("the server is in the config")
	}
	ex, err := dst.NodesExport(api.NodesExport{Format: "clash"}, false)
	if err != nil || strings.Contains(ex.Content, "Tokyo") || len(ex.Skipped) != 1 || ex.Skipped[0].Code != "missing-credentials" {
		t.Fatalf("export: %+v %v", ex, err)
	}
	// The link again: filled in, in place.
	link := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:"+nodePassword)) + "@203.0.113.10:8388#Tokyo"
	res, err := dst.ImportNodes(api.ImportRequest{Text: link})
	if err != nil || len(res.Filled) != 1 || len(res.Imported) != 0 {
		t.Fatalf("fill: %+v %v", res, err)
	}
	nodes, _ = dst.Nodes(false)
	for _, n := range nodes.Nodes {
		if n.Name == "Tokyo" && n.MissingCredentials {
			t.Fatal("still marked")
		}
	}
	cfg, _ = dst.Compiled()
	if typ := outboundType(t, cfg, "Tokyo"); typ != "shadowsocks" {
		t.Fatalf("not a working node again: %q", typ)
	}
}

func outboundType(t *testing.T, cfg []byte, tag string) string {
	t.Helper()
	var c struct {
		Outbounds []struct{ Tag, Type string } `json:"outbounds"`
	}
	if err := json.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	for _, o := range c.Outbounds {
		if o.Tag == tag {
			return o.Type
		}
	}
	return ""
}

// socks, http and hysteria log in without credentials too: restored
// without theirs they stay marked (blocked) after the restore is applied,
// and the mark goes only when the missing fields are given again.
func TestRestoreKeepsMarksForOptionalCredentials(t *testing.T) {
	src, _ := newBackupService(t)
	links := "socks5://sockuser:sockpass@198.51.100.1:1080#Sock\nhttp://httpuser:httppass@198.51.100.2:8080#Web"
	if _, err := src.ImportNodes(api.ImportRequest{Text: links}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.ImportNodes(api.ImportRequest{Text: "proxies:\n  - {name: Hy, type: hysteria, server: 198.51.100.3, port: 443, auth-str: hypass, up: 10, down: 50}\n"}); err != nil {
		t.Fatal(err)
	}
	pub, err := src.ExportBackup(api.BackupExportRequest{})
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := newBackupService(t)
	v, err := dst.PreviewRestore(api.RestorePreviewRequest{Data: pub.Data})
	if err != nil || !v.CanApply {
		t.Fatalf("preview: %+v %v", v, err)
	}
	if _, err := dst.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID}); err != nil {
		t.Fatal(err)
	}
	marked := func() map[string]bool {
		out := map[string]bool{}
		nodes, _ := dst.Nodes(false)
		for _, n := range nodes.Nodes {
			out[n.Name] = n.MissingCredentials
		}
		return out
	}
	m := marked()
	for _, name := range []string{"Sock", "Web", "Hy"} {
		if !m[name] {
			t.Fatalf("%s lost its mark on apply: %v", name, m)
		}
	}
	cfg, err := dst.Compiled()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Sock", "Web", "Hy"} {
		if typ := outboundType(t, cfg, name); typ != "block" {
			t.Fatalf("%s is a %q outbound", name, typ)
		}
	}
	// The socks link without its user and password does not fill it.
	if res, err := dst.ImportNodes(api.ImportRequest{Text: "socks5://198.51.100.1:1080#Sock"}); err != nil || len(res.Filled) != 0 {
		t.Fatalf("filled without credentials: %+v %v", res, err)
	}
	if !marked()["Sock"] {
		t.Fatal("mark cleared without credentials")
	}
	// With them it is filled, and works again.
	if res, err := dst.ImportNodes(api.ImportRequest{Text: "socks5://sockuser:sockpass@198.51.100.1:1080#Sock"}); err != nil || len(res.Filled) != 1 {
		t.Fatalf("fill: %+v %v", res, err)
	}
	if marked()["Sock"] {
		t.Fatal("still marked")
	}
	cfg, _ = dst.Compiled()
	if typ := outboundType(t, cfg, "Sock"); typ != "socks" {
		t.Fatalf("Sock is a %q outbound", typ)
	}
}

// A mark without missing_fields (written by hand, or by an older build)
// is filled only by a node that brings credentials.
func TestFillFieldsWithoutList(t *testing.T) {
	m := node.Node{Name: "S", Type: node.TypeSOCKS, Server: "198.51.100.1", Port: 1080, MissingCredentials: true}
	bare := node.Node{Name: "S", Type: node.TypeSOCKS, Server: "198.51.100.1", Port: 1080}
	if bare.Supplies(fillFields(m, bare)) {
		t.Fatal("a node without credentials fills the mark")
	}
	with := bare
	with.Username, with.Password = "u", "p"
	if !with.Supplies(fillFields(m, with)) {
		t.Fatal("a node with credentials does not fill the mark")
	}
	m.MissingFields = []string{"password", "username"}
	only := bare
	only.Password = "p"
	if only.Supplies(fillFields(m, only)) {
		t.Fatal("filled with a field still missing")
	}
}
