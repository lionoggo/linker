package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestUploadStreamsAndHasNoTotalTimeout(t *testing.T) {
	c := NewWith("127.0.0.1:1", "t")
	if c.http.Timeout != 5*time.Minute || c.upload.Timeout != 0 {
		t.Fatalf("timeouts: Do %v, Upload %v", c.http.Timeout, c.upload.Timeout)
	}
	var gotBody, gotQuery, gotType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody, gotQuery, gotType = string(b), r.URL.RawQuery, r.Header.Get("Content-Type")
		_ = json.NewEncoder(w).Encode(map[string]any{"applied": true})
	}))
	defer srv.Close()
	c = NewWith(strings.TrimPrefix(srv.URL, "http://"), "t")
	var out struct {
		Applied bool `json:"applied"`
	}
	if err := c.Upload(context.Background(), "/v1/taildrop/send", url.Values{"peer": {"exit"}, "name": {"a.txt"}}, strings.NewReader("hello"), 5, &out); err != nil {
		t.Fatal(err)
	}
	if !out.Applied || gotBody != "hello" || gotQuery != "name=a.txt&peer=exit" || gotType != "application/octet-stream" {
		t.Fatalf("upload: %+v %q %q %q", out, gotBody, gotQuery, gotType)
	}
	// An API error comes back as the API's error.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"code":"bad_request","message":"no"}`)
	}))
	defer errSrv.Close()
	if err := NewWith(strings.TrimPrefix(errSrv.URL, "http://"), "t").Upload(context.Background(), "/v1/taildrop/send", nil, nil, -1, nil); err == nil || !strings.Contains(err.Error(), "no") {
		t.Fatalf("error: %v", err)
	}
}

func TestUploadIsBoundedByTheContext(t *testing.T) {
	// The server answers only after the caller's context is done: the
	// context, not a client timeout, ends the upload.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(500 * time.Millisecond)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c := NewWith(strings.TrimPrefix(srv.URL, "http://"), "t")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := c.Upload(ctx, "/v1/taildrop/send", nil, strings.NewReader("hello"), 5, nil)
	if err == nil || !strings.Contains(err.Error(), context.DeadlineExceeded.Error()) || time.Since(start) > 3*time.Second {
		t.Fatalf("upload ended with %v after %v, want the context deadline", err, time.Since(start))
	}
}
