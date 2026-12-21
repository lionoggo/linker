package remote

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

type infoCore struct{ core.Core }

func (infoCore) Name() string    { return "sing-box" }
func (infoCore) Version() string { return "test" }
func (infoCore) Running() bool   { return true }

// The helper measures itself in /info when asked (not for every status
// check); the daemon reads it through the client, and a helper from
// before that reports nothing, without error.
func TestHelperProcessStats(t *testing.T) {
	info := func(body string) infoResp {
		rec := httptest.NewRecorder()
		Handler(infoCore{}).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/info", strings.NewReader(body)))
		var i infoResp
		if err := json.Unmarshal(rec.Body.Bytes(), &i); err != nil {
			t.Fatal(err)
		}
		return i
	}
	if i := info(`{"Process":true}`); i.Process == nil || i.Process.PID != os.Getpid() || i.Process.GoMemory == 0 || !i.Running {
		t.Fatalf("info: %+v", i)
	}
	for _, body := range []string{"", "{}"} {
		if i := info(body); i.Process != nil || !i.Running {
			t.Fatalf("info %q: %+v", body, i)
		}
	}

	c := serve(t, Handler(infoCore{}))
	p, err := c.ProcessStats(context.Background())
	if err != nil || p == nil || p.PID != os.Getpid() {
		t.Fatalf("client: %+v %v", p, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /info", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"Running":true}`)) })
	old := serve(t, mux)
	if p, err := old.ProcessStats(context.Background()); err != nil || p != nil {
		t.Fatalf("old helper: %+v %v", p, err)
	}
}
