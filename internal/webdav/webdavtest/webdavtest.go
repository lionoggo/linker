// Package webdavtest is a WebDAV server in memory for tests: one folder
// (and any path below Root), Basic authentication, PROPFIND with Depth 1,
// MKCOL, PUT, GET and DELETE. It records every request it was sent.
package webdavtest

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"time"
)

// Server is the WebDAV server.
type Server struct {
	*httptest.Server
	User, Password string

	mu       sync.Mutex
	dirs     map[string]bool
	files    map[string][]byte
	modified map[string]time.Time
	Requests []Request
}

// Request is one request the server answered.
type Request struct {
	Method, Path string
	Auth         string // the Authorization header as sent
	Body         []byte
}

// New starts a server with user and password; "" for no authentication.
func New(user, password string) *Server {
	s := &Server{User: user, Password: password, dirs: map[string]bool{"/": true}, files: map[string][]byte{}, modified: map[string]time.Time{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// Files returns the stored files by path.
func (s *Server) Files() map[string][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]byte{}
	for k, v := range s.files {
		out[k] = append([]byte(nil), v...)
	}
	return out
}

// PutFile stores a file directly (another device's backup, say).
func (s *Server) PutFile(path string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[path] = data
	s.modified[path] = time.Now().UTC()
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Requests = append(s.Requests, Request{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Body: body})
	if s.User != "" || s.Password != "" {
		u, p, ok := r.BasicAuth()
		if !ok || u != s.User || p != s.Password {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	p := r.URL.Path
	dir := strings.TrimSuffix(p, "/") + "/"
	switch r.Method {
	case "MKCOL":
		if s.dirs[dir] {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		parent := dir[:strings.LastIndex(strings.TrimSuffix(dir, "/"), "/")+1]
		if !s.dirs[parent] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		s.dirs[dir] = true
		w.WriteHeader(http.StatusCreated)
	case http.MethodPut:
		parent := p[:strings.LastIndex(p, "/")+1]
		if !s.dirs[parent] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		s.files[p] = body
		s.modified[p] = time.Now().UTC()
		w.WriteHeader(http.StatusCreated)
	case http.MethodGet:
		b, ok := s.files[p]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(b)
	case http.MethodDelete:
		if _, ok := s.files[p]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(s.files, p)
		w.WriteHeader(http.StatusNoContent)
	case "PROPFIND":
		if !s.dirs[dir] {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
		fmt.Fprintf(&b, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, dir)
		var names []string
		for f := range s.files {
			if strings.HasPrefix(f, dir) && !strings.Contains(f[len(dir):], "/") {
				names = append(names, f)
			}
		}
		for d := range s.dirs {
			if d != dir && strings.HasPrefix(d, dir) && strings.Count(d[len(dir):], "/") == 1 {
				fmt.Fprintf(&b, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, d)
			}
		}
		sort.Strings(names)
		for _, f := range names {
			fmt.Fprintf(&b, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>%d</D:getcontentlength><D:getlastmodified>%s</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`,
				strings.ReplaceAll(f, " ", "%20"), len(s.files[f]), s.modified[f].Format(http.TimeFormat))
		}
		b.WriteString(`</D:multistatus>`)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, b.String())
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// RequestCount is how many requests the server answered.
func (s *Server) RequestCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.Requests)
}
