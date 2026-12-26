// Package webdav is the small WebDAV client Linker's backup sync needs:
// list a folder, make it, put, get and delete files. It speaks Basic
// authentication and never puts the password in a URL, an error or a log.
package webdav

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// MaxFile is the largest file Get reads.
const MaxFile = 16 << 20

// Client is a WebDAV folder: Base is its URL (http or https, no user
// info), files are named relative to it.
type Client struct {
	Base     *url.URL
	Username string
	Password string
	HTTP     *http.Client
}

// File is one file in the folder.
type File struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// Error is a failed request: what was asked and the status; Status 0 when
// the server was not reached. Its text has no URL, user or password.
type Error struct {
	Op     string
	Status int
	Err    error
}

func (e *Error) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("WebDAV %s: %d %s", e.Op, e.Status, http.StatusText(e.Status))
	}
	return fmt.Sprintf("WebDAV %s: %v", e.Op, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

// Unauthorized reports whether err is the server refusing the user and
// password (401).
func Unauthorized(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusUnauthorized
}

// Forbidden reports whether err is a 403: the server took the user and
// password but refuses this request, most often because the folder does
// not allow writing there (the root of 坚果云/Jianguoyun takes folders
// only, not files), sometimes a rate limit. It is not a wrong password.
func Forbidden(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusForbidden
}

// JianguoyunHost is 坚果云's (Jianguoyun's) WebDAV server.
const JianguoyunHost = "dav.jianguoyun.com"

// Folder is the folder to use for the address u. For most servers that is
// u itself. The root of 坚果云 (https://dav.jianguoyun.com/dav/) lists the
// account's folders but refuses files put directly in it (403), so there
// Folder is a folder named linker inside it, which Mkdir makes; changed
// says so. u is not modified.
func Folder(u *url.URL) (folder *url.URL, changed bool) {
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host != JianguoyunHost || (u.Path != "/dav" && u.Path != "/dav/") {
		return u, false
	}
	out := *u
	out.Path, out.RawPath = "/dav/linker/", ""
	return &out, true
}

// NotFound reports whether err is a 404.
func NotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// http is the client, never following redirects: a PUT redirected
// would come back as a GET that "succeeds", and Go would send the Basic
// credentials on to the redirect's target. A 3xx is an error like any
// other status the request did not expect.
func (c *Client) http() *http.Client {
	hc := http.Client{Timeout: 60 * time.Second}
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &hc
}

// fileURL is the URL of name in the folder (the folder itself for "").
func (c *Client) fileURL(name string) string {
	u := *c.Base
	u.User = nil
	dir := u.Path
	if !strings.HasSuffix(dir, "/") {
		dir += "/"
	}
	u.Path = dir + name
	u.RawPath = ""
	return u.String()
}

func (c *Client) do(ctx context.Context, op, method, target string, body []byte, header map[string]string) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, r)
	if err != nil {
		return nil, &Error{Op: op, Err: errors.New("bad address")}
	}
	if c.Username != "" || c.Password != "" {
		req.SetBasicAuth(c.Username, c.Password)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		// Go's error quotes the URL; say only what failed.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, &Error{Op: op, Err: err}
	}
	return resp, nil
}

func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
}

// Mkdir makes the folder; one that exists already is fine.
func (c *Client) Mkdir(ctx context.Context) error {
	resp, err := c.do(ctx, "MKCOL", "MKCOL", c.fileURL(""), nil, nil)
	if err != nil {
		return err
	}
	defer drain(resp)
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusOK, http.StatusMethodNotAllowed: // 405: it exists
		return nil
	}
	return &Error{Op: "MKCOL", Status: resp.StatusCode}
}

// Put writes name.
func (c *Client) Put(ctx context.Context, name string, data []byte) error {
	resp, err := c.do(ctx, "PUT", http.MethodPut, c.fileURL(name), data, map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode/100 != 2 {
		return &Error{Op: "PUT", Status: resp.StatusCode}
	}
	return nil
}

// Get reads name, at most MaxFile bytes.
func (c *Client) Get(ctx context.Context, name string) ([]byte, error) {
	resp, err := c.do(ctx, "GET", http.MethodGet, c.fileURL(name), nil, nil)
	if err != nil {
		return nil, err
	}
	defer drain(resp)
	if resp.StatusCode != http.StatusOK {
		return nil, &Error{Op: "GET", Status: resp.StatusCode}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxFile+1))
	if err != nil {
		return nil, &Error{Op: "GET", Err: err}
	}
	if len(b) > MaxFile {
		return nil, &Error{Op: "GET", Err: errors.New("file too large")}
	}
	return b, nil
}

// Delete removes name; one that is gone already is fine.
func (c *Client) Delete(ctx context.Context, name string) error {
	resp, err := c.do(ctx, "DELETE", http.MethodDelete, c.fileURL(name), nil, nil)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
		return &Error{Op: "DELETE", Status: resp.StatusCode}
	}
	return nil
}

const propfindBody = `<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:resourcetype/><D:getcontentlength/><D:getlastmodified/></D:prop></D:propfind>`

type multistatus struct {
	Responses []struct {
		Href  string `xml:"href"`
		Props []struct {
			Prop struct {
				ResourceType struct {
					Collection *struct{} `xml:"collection"`
				} `xml:"resourcetype"`
				Length   int64  `xml:"getcontentlength"`
				Modified string `xml:"getlastmodified"`
			} `xml:"prop"`
			Status string `xml:"status"`
		} `xml:"propstat"`
	} `xml:"response"`
}

// List returns the files directly in the folder (not sub-folders),
// sorted by name.
func (c *Client) List(ctx context.Context) ([]File, error) {
	resp, err := c.do(ctx, "PROPFIND", "PROPFIND", c.fileURL(""), []byte(propfindBody),
		map[string]string{"Depth": "1", "Content-Type": "application/xml; charset=utf-8"})
	if err != nil {
		return nil, err
	}
	defer drain(resp)
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, &Error{Op: "PROPFIND", Status: resp.StatusCode}
	}
	var ms multistatus
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&ms); err != nil {
		return nil, &Error{Op: "PROPFIND", Err: errors.New("unreadable answer")}
	}
	out := []File{}
	for _, r := range ms.Responses {
		href, err := url.PathUnescape(r.Href)
		if err != nil {
			href = r.Href
		}
		if u, err := url.Parse(href); err == nil && u.Path != "" {
			href = u.Path
		}
		name := path.Base(strings.TrimSuffix(href, "/"))
		if strings.HasSuffix(href, "/") || name == "" || name == "." || name == "/" {
			continue // the folder itself, or a sub-folder
		}
		f := File{Name: name}
		collection := false
		for _, ps := range r.Props {
			if !strings.Contains(ps.Status, " 200") && ps.Status != "" {
				continue
			}
			if ps.Prop.ResourceType.Collection != nil {
				collection = true
			}
			if ps.Prop.Length > 0 {
				f.Size = ps.Prop.Length
			}
			if t, err := http.ParseTime(ps.Prop.Modified); err == nil {
				f.Modified = t.UTC()
			}
		}
		if !collection {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
