package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/chenhg5/linker/internal/core"
)

// The tailnet in the Linker Helper (enhanced mode): its identity handed
// over and back (core.TailnetState), and Taildrop over this socket. The
// helper only ever touches its own folders: received files are streamed
// to the daemon, which writes them where the person wants them, as the
// person; files to send are streamed from the daemon.

// tailnetStateStore is implemented by the helper's core: it keeps each
// tailnet's identity in a folder of its own.
type tailnetStateStore interface {
	// StartWithTailnetState starts config like Start, replacing the
	// helper's copy of the tailnet's identity with st once config passed
	// every check (not while its core runs that tailnet), and turns IP
	// forwarding on or back like StartForwardingContext.
	StartWithTailnetState(ctx context.Context, config []byte, st core.TailnetState, forward bool) (string, error)
	// ExportTailnetState is the helper's copy of the tailnet name (a
	// TailnetSlug), with the generation it was given.
	ExportTailnetState(name string) (core.TailnetState, error)
}

type (
	tailnetStateReq struct{ Name string }
	taildropNameReq struct{ Name, Sender string }
)

// Taildrop transfer headers.
const (
	hdrTaildropSize = "X-Linker-Size"
)

func tailnetHandlers(mux *http.ServeMux, h func(string, func(*http.Request) (any, error)), dec func(*http.Request, any) error, c core.Core) {
	taildrop := func() (core.Taildrop, error) {
		t, ok := c.(core.Taildrop)
		if !ok {
			return nil, core.ErrTailnetUnsupported
		}
		return t, nil
	}
	h("/tailnet/state", func(r *http.Request) (any, error) {
		var q tailnetStateReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		s, ok := c.(tailnetStateStore)
		if !ok {
			return nil, core.ErrTailnetUnsupported
		}
		return s.ExportTailnetState(q.Name)
	})
	h("/tailnet/taildrop/inbox", func(r *http.Request) (any, error) {
		t, err := taildrop()
		if err != nil {
			return nil, err
		}
		return t.TaildropInbox(r.Context())
	})
	h("/tailnet/taildrop/delete", func(r *http.Request) (any, error) {
		var q taildropNameReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		t, err := taildrop()
		if err != nil {
			return nil, err
		}
		return struct{}{}, t.TaildropDelete(q.Name)
	})
	h("/tailnet/taildrop/cancel", func(r *http.Request) (any, error) {
		var q taildropNameReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		t, err := taildrop()
		if err != nil {
			return nil, err
		}
		return struct{}{}, t.TaildropCancel(q.Sender, q.Name)
	})
	fail := func(w http.ResponseWriter, err error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(wireError(err))
	}
	// A received file, streamed: the body is the file.
	mux.HandleFunc("POST /tailnet/taildrop/open", func(w http.ResponseWriter, r *http.Request) {
		var q taildropNameReq
		if err := dec(r, &q); err != nil {
			fail(w, err)
			return
		}
		t, err := taildrop()
		if err != nil {
			fail(w, err)
			return
		}
		f, size, err := t.TaildropOpen(r.Context(), q.Name)
		if err != nil {
			fail(w, err)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set(hdrTaildropSize, strconv.FormatInt(size, 10))
		_, _ = io.Copy(w, f)
	})
	// A file to send, streamed: the body is the file; the peer (a
	// StableID or name, looked up by the core), name and size are in the
	// query.
	mux.HandleFunc("POST /tailnet/taildrop/send", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		size, err := strconv.ParseInt(q.Get("size"), 10, 64)
		if err != nil || size < 0 {
			fail(w, errors.New("taildrop: bad size"))
			return
		}
		t, err := taildrop()
		if err != nil {
			fail(w, err)
			return
		}
		body := io.LimitReader(r.Body, size)
		if err := t.TaildropSend(r.Context(), q.Get("peer"), q.Get("name"), size, body, nil); err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct{}{})
	})
}

// SupportsTailnetContext is false for helpers released before the
// embedded tailnet (or built without it).
func (c *Client) SupportsTailnetContext(ctx context.Context) (bool, error) {
	var i infoResp
	err := c.call(ctx, "/info", nil, &i)
	return i.Tailscale, err
}

// SetTailnetState hands st to the helper with the next Start (nil: none).
func (c *Client) SetTailnetState(st *core.TailnetState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pendingTailnet = st
}

// TailnetState is the helper's copy of the tailnet name's identity.
func (c *Client) TailnetState(ctx context.Context, name string) (core.TailnetState, error) {
	var st core.TailnetState
	err := c.call(ctx, "/tailnet/state", tailnetStateReq{Name: name}, &st)
	return st, tailnetErr(err)
}

// TaildropInbox implements core.Taildrop.
func (c *Client) TaildropInbox(ctx context.Context) (core.TaildropInbox, error) {
	var in core.TaildropInbox
	err := c.call(ctx, "/tailnet/taildrop/inbox", nil, &in)
	return in, tailnetErr(err)
}

// TaildropDelete implements core.Taildrop.
func (c *Client) TaildropDelete(name string) error {
	return tailnetErr(c.quick("/tailnet/taildrop/delete", taildropNameReq{Name: name}, nil))
}

// TaildropCancel implements core.Taildrop.
func (c *Client) TaildropCancel(sender, name string) error {
	return tailnetErr(c.quick("/tailnet/taildrop/cancel", taildropNameReq{Name: name, Sender: sender}, nil))
}

// TaildropOpen implements core.Taildrop: the file streams from the
// helper while ctx lasts. Close the reader to end it.
func (c *Client) TaildropOpen(ctx context.Context, name string) (io.ReadCloser, int64, error) {
	b, err := json.Marshal(taildropNameReq{Name: name})
	if err != nil {
		return nil, 0, err
	}
	resp, err := c.stream(ctx, "/tailnet/taildrop/open", "application/json", bytes.NewReader(b))
	if err != nil {
		return nil, 0, err
	}
	size, err := strconv.ParseInt(resp.Header.Get(hdrTaildropSize), 10, 64)
	if err != nil {
		resp.Body.Close()
		return nil, 0, errors.New("Linker Helper: Taildrop file without a size")
	}
	return resp.Body, size, nil
}

// TaildropSend implements core.Taildrop: r streams to the helper, which
// sends it. progress counts the bytes handed to the helper.
func (c *Client) TaildropSend(ctx context.Context, peer, name string, size int64, r io.Reader, progress func(int64)) error {
	if progress != nil {
		r = &countingReader{r: r, fn: progress}
	}
	q := url.Values{"peer": {peer}, "name": {name}, "size": {strconv.FormatInt(size, 10)}}
	resp, err := c.stream(ctx, "/tailnet/taildrop/send?"+q.Encode(), "application/octet-stream", io.LimitReader(r, size))
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// stream posts body to path and returns a 200 response, its body open.
func (c *Client) stream(ctx context.Context, path, ctype string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://helper"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", ctype)
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Linker Helper: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, core.ErrTailnetUnsupported
	}
	var e errResp
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&e) == nil && e.Error != "" {
		return nil, e.err()
	}
	return nil, fmt.Errorf("Linker Helper: HTTP %s", resp.Status)
}

type countingReader struct {
	r  io.Reader
	n  int64
	fn func(int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if n > 0 {
		c.fn(c.n)
	}
	return n, err
}

var _ core.Taildrop = (*Client)(nil)
