// Package client talks to a running linkerd over its local HTTP API.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
)

// Client is an API client.
type Client struct {
	base  string
	token string
	http  *http.Client
	// upload has no total timeout: sending a large file with Taildrop can
	// take longer than the five minutes Do allows, and only the caller's
	// context bounds it.
	upload *http.Client
	// daemon is the daemon's version from its last answer ("" before
	// one, or from a daemon that does not say).
	daemon string
}

// DaemonVersion is the version the daemon gave in its last answer, or ""
// (no answer yet, or a daemon from before it said).
func (c *Client) DaemonVersion() string { return c.daemon }

// New connects to the daemon recorded under home.
func New(home string) (*Client, error) {
	ep, err := daemon.ReadEndpoint(home)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// Not transient: nothing answers until someone starts Linker.
			return nil, &api.Error{Code: api.CodeUnavailable, Message: "linker daemon is not running",
				Suggestion: "start it with `linker daemon run` (or open the Linker app)"}
		}
		return nil, &api.Error{Code: api.CodeUnavailable, Message: "cannot read daemon file: " + err.Error(), Retryable: true}
	}
	return &Client{base: "http://" + ep.Addr, token: ep.Token, http: &http.Client{Timeout: 5 * time.Minute}, upload: &http.Client{}}, nil
}

// NewWith builds a client for an explicit address and token.
func NewWith(addr, token string) *Client {
	return &Client{base: "http://" + addr, token: token, http: &http.Client{Timeout: 5 * time.Minute}, upload: &http.Client{}}
}

// Do sends a request; in is JSON-encoded when non-nil; out receives the response.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	return c.finish(resp, err, out)
}

// Upload POSTs body (size bytes, -1 when unknown) to path with the query
// string, as application/octet-stream. Unlike Do it has no total timeout:
// sending a large file with Taildrop can take longer than five minutes, and
// only the context bounds it.
func (c *Client) Upload(ctx context.Context, path string, query url.Values, body io.Reader, size int64, out any) error {
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/octet-stream")
	if size >= 0 {
		req.ContentLength = size
	}
	resp, err := c.upload.Do(req)
	return c.finish(resp, err, out)
}

// finish reads a response into out and maps errors to the API's.
func (c *Client) finish(resp *http.Response, err error, out any) error {
	if err != nil {
		return &api.Error{Code: api.CodeUnavailable, Message: "cannot reach linker daemon: " + err.Error(),
			Suggestion: "start it with `linker daemon run`", Retryable: true}
	}
	defer resp.Body.Close()
	if v := resp.Header.Get(api.VersionHeader); v != "" {
		c.daemon = v
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var ae api.Error
		if json.Unmarshal(b, &ae) == nil && ae.Code != "" {
			return &ae
		}
		return &api.Error{Code: api.CodeInternal, Message: fmt.Sprintf("HTTP %s: %s", resp.Status, bytes.TrimSpace(b))}
	}
	if out == nil {
		return nil
	}
	if raw, ok := out.(*json.RawMessage); ok {
		*raw = append((*raw)[:0], b...)
		return nil
	}
	return json.Unmarshal(b, out)
}
