package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

// New contents for a running rule set (core.RuleSetUpdater):
//
//	POST /ruleset/update?tag=<tag>&format=<binary|source>
//
// with the contents as the body and their size in Content-Length. No path
// is sent: the Helper knows which of its private copies the tag names.

const ruleSetUpdatePath = "/ruleset/update"

// ruleSetReceiveTimeout is how long a client may take to send the contents,
// from the moment the Helper starts to read them.
var ruleSetReceiveTimeout = 10 * time.Second

func ruleSetHandler(mux *http.ServeMux, c core.Core) {
	mux.HandleFunc("POST "+ruleSetUpdatePath, func(w http.ResponseWriter, r *http.Request) {
		conn := http.NewResponseController(w)
		body := &timedBody{r: r.Body, deadline: conn.SetReadDeadline}
		err := updateRuleSet(r, c, body)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			if !body.done {
				// Answer now: do not read the rest of a refused body first.
				_ = conn.SetReadDeadline(time.Unix(1, 0))
				w.Header().Set("Connection", "close")
			}
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(wireError(err))
			return
		}
		_ = json.NewEncoder(w).Encode(struct{}{})
	})
}

func updateRuleSet(r *http.Request, c core.Core, body io.Reader) error {
	u, ok := c.(core.RuleSetUpdater)
	if !ok {
		return core.ErrRuleSetUpdateUnsupported
	}
	if r.ContentLength < 0 {
		return errors.New("a rule set update needs a Content-Length")
	}
	if r.ContentLength > core.MaxInputBytes {
		return &core.RuleSetError{Code: core.RuleSetTooLarge, Detail: fmt.Sprintf("the rule set is larger than %d MB", core.MaxInputBytes>>20)}
	}
	q := r.URL.Query()
	return u.UpdateRuleSet(r.Context(), q.Get("tag"), q.Get("format"), r.ContentLength, body)
}

// timedBody gives the client ruleSetReceiveTimeout to send the body, from
// the first read on. The deadline goes once the body is in: left in place,
// it would end the request while the core loads the contents.
type timedBody struct {
	r             io.Reader
	deadline      func(time.Time) error
	started, done bool
}

func (b *timedBody) Read(p []byte) (int, error) {
	if !b.started {
		b.started = true
		_ = b.deadline(time.Now().Add(ruleSetReceiveTimeout))
	}
	n, err := b.r.Read(p)
	if err == io.EOF && !b.done {
		b.done = true
		_ = b.deadline(time.Time{})
	}
	return n, err
}

// UpdateRuleSet implements core.RuleSetUpdater: body is streamed to the
// Helper. One without the request answers core.ErrRuleSetUpdateUnsupported.
func (c *Client) UpdateRuleSet(ctx context.Context, tag, format string, size int64, body io.Reader) error {
	q := url.Values{"tag": {tag}, "format": {format}}
	content := io.NopCloser(io.LimitReader(body, size))
	if size == 0 {
		content = http.NoBody
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://helper"+ruleSetUpdatePath+"?"+q.Encode(), content)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	// The Helper refuses an unknown rule set without reading the contents.
	req.Header.Set("Expect", "100-continue")
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("Linker Helper: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusNotFound:
		return core.ErrRuleSetUpdateUnsupported
	}
	var e errResp
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&e) == nil && e.Error != "" {
		return e.err()
	}
	return fmt.Errorf("Linker Helper: HTTP %s", resp.Status)
}

var _ core.RuleSetUpdater = (*Client)(nil)
