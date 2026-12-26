package webdav

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenhg5/linker/internal/webdav/webdavtest"
)

func TestClient(t *testing.T) {
	srv := webdavtest.New("me", "pa55-w0rd")
	defer srv.Close()
	u, _ := url.Parse(srv.URL + "/dav/linker")
	c := &Client{Base: u, Username: "me", Password: "pa55-w0rd"}
	ctx := context.Background()
	// The parent folder is missing: making ours fails until it exists.
	if err := c.Mkdir(ctx); err == nil {
		t.Fatal("made a folder whose parent is missing")
	}
	parent, _ := url.Parse(srv.URL + "/dav")
	if err := (&Client{Base: parent, Username: "me", Password: "pa55-w0rd"}).Mkdir(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Mkdir(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Mkdir(ctx); err != nil {
		t.Fatalf("again: %v", err)
	}
	if err := c.Put(ctx, "a b.json", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := c.Put(ctx, "c.json", []byte("three")); err != nil {
		t.Fatal(err)
	}
	files, err := c.List(ctx)
	if err != nil || len(files) != 2 || files[0].Name != "a b.json" || files[0].Size != 3 || files[1].Modified.IsZero() {
		t.Fatalf("list: %+v %v", files, err)
	}
	if b, err := c.Get(ctx, "a b.json"); err != nil || string(b) != "one" {
		t.Fatalf("get: %q %v", b, err)
	}
	if err := c.Delete(ctx, "a b.json"); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, "a b.json"); err != nil {
		t.Fatalf("delete twice: %v", err)
	}
	if _, err := c.Get(ctx, "a b.json"); !NotFound(err) {
		t.Fatalf("get gone: %v", err)
	}
	// A wrong password is told as such, and no error carries the password
	// or the address.
	bad := &Client{Base: u, Username: "me", Password: "wrong-secret"}
	_, err = bad.List(ctx)
	if !Unauthorized(err) {
		t.Fatalf("wrong password: %v", err)
	}
	for _, e := range []error{err, bad.Put(ctx, "x", nil)} {
		if strings.Contains(e.Error(), "wrong-secret") || strings.Contains(e.Error(), srv.URL) {
			t.Fatalf("error text: %v", e)
		}
	}
	// An unreachable server: the error may name host and port, never the
	// folder's path (which often holds the user name) or the password.
	gone, _ := url.Parse("http://127.0.0.1:1/dav/alice")
	if err := (&Client{Base: gone, Password: "pw-in-error?"}).Mkdir(ctx); err == nil || strings.Contains(err.Error(), "alice") || strings.Contains(err.Error(), "pw-in-error") {
		t.Fatalf("unreachable: %v", err)
	}
	for _, r := range srv.Requests {
		if strings.Contains(r.Path, "pa55") {
			t.Fatalf("password in a path: %+v", r)
		}
	}
}

// A redirect is never followed: a PUT redirected is a failure (not a
// GET that "succeeded"), and the credentials go nowhere else.
func TestClientDoesNotFollowRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/x", http.StatusFound)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL + "/dav")
	for _, c := range []*Client{
		{Base: u, Username: "me", Password: "pw"},
		{Base: u, Username: "me", Password: "pw", HTTP: &http.Client{}}, // a caller's client too
	} {
		ctx := context.Background()
		if err := c.Put(ctx, "a.json", []byte("x")); err == nil {
			t.Fatal("a redirected PUT succeeded")
		}
		if err := c.Mkdir(ctx); err == nil {
			t.Fatal("a redirected MKCOL succeeded")
		}
		if _, err := c.Get(ctx, "a.json"); err == nil {
			t.Fatal("a redirected GET succeeded")
		}
		if _, err := c.List(ctx); err == nil {
			t.Fatal("a redirected PROPFIND succeeded")
		}
		if err := c.Delete(ctx, "a.json"); err == nil {
			t.Fatal("a redirected DELETE succeeded")
		}
	}
	if n := elsewhere.Load(); n != 0 {
		t.Fatalf("followed %d redirects", n)
	}
}

// A 401 is the user and password; a 403 is the server refusing this
// request (坚果云 refuses files at the root of /dav/), not the password.
// The root here behaves like 坚果云's: PROPFIND and MKCOL (it exists)
// answer, a PUT is refused.
func TestUnauthorizedAndForbidden(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); user != "me" || pass != "app-password" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == "PROPFIND":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>/dav/</D:href></D:response></D:multistatus>`))
		case r.Method == "MKCOL" && r.URL.Path == "/dav/":
			w.WriteHeader(http.StatusMethodNotAllowed)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL + "/dav/")
	ctx := context.Background()
	wrong := &Client{Base: u, Username: "me", Password: "account-password"}
	err := wrong.Put(ctx, "a.json", []byte("x"))
	if !Unauthorized(err) || Forbidden(err) {
		t.Fatalf("401: %v", err)
	}
	right := &Client{Base: u, Username: "me", Password: "app-password"}
	if err := right.Mkdir(ctx); err != nil {
		t.Fatalf("MKCOL of the root: %v", err)
	}
	if _, err := right.List(ctx); err != nil {
		t.Fatalf("PROPFIND of the root: %v", err)
	}
	err = right.Put(ctx, "a.json", []byte("x"))
	if !Forbidden(err) || Unauthorized(err) || !strings.Contains(err.Error(), "403") {
		t.Fatalf("403: %v", err)
	}
	if Forbidden(nil) || Unauthorized(nil) || Forbidden(&Error{Op: "PUT", Err: context.Canceled}) {
		t.Fatal("not a status")
	}
}

func TestFolder(t *testing.T) {
	for raw, want := range map[string]string{
		"https://dav.jianguoyun.com/dav/":         "https://dav.jianguoyun.com/dav/linker/",
		"https://dav.jianguoyun.com/dav":          "https://dav.jianguoyun.com/dav/linker/",
		"https://DAV.Jianguoyun.com./dav/":        "https://DAV.Jianguoyun.com./dav/linker/",
		"https://dav.jianguoyun.com:443/dav/":     "https://dav.jianguoyun.com:443/dav/linker/",
		"https://dav.jianguoyun.com/dav/linker/":  "",
		"https://dav.jianguoyun.com/dav/backups":  "",
		"https://dav.jianguoyun.com/":             "",
		"https://dav.example.com/dav/":            "",
		"https://jianguoyun.com.example.com/dav/": "",
	} {
		u, _ := url.Parse(raw)
		got, changed := Folder(u)
		if want == "" {
			if changed || got.String() != raw {
				t.Errorf("%s: changed to %s", raw, got)
			}
			continue
		}
		if !changed || got.String() != want {
			t.Errorf("%s: %s (changed %v), want %s", raw, got, changed, want)
		}
		if u.String() != raw {
			t.Errorf("%s: the argument was modified", raw)
		}
	}
}
