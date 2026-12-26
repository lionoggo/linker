//go:build linux

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed cores.json
var coresJSON []byte

type pin struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	Format  string `json:"format"` // raw, gz or tar.gz
	Member  string `json:"member"` // tar.gz: the executable's path inside
}

func pins() (map[string]pin, error) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(coresJSON, &all); err != nil {
		return nil, err
	}
	key := runtime.GOOS + "/" + runtime.GOARCH
	raw, ok := all[key]
	if !ok {
		return nil, fmt.Errorf("cores.json pins no cores for %s", key)
	}
	var m map[string]pin
	return m, json.Unmarshal(raw, &m)
}

// corePath is where fetch leaves a core's executable.
func corePath(cache, name string, p pin) string {
	return filepath.Join(cache, name+"-"+strings.ReplaceAll(p.Version, "+", "."), name)
}

func cmdFetch(args []string) error {
	fs := flag.NewFlagSet("fetch", flag.ContinueOnError)
	cache := fs.String("cache", "", "download folder")
	clients := fs.String("clients", "mihomo,concord,sing-box", "cores to fetch")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *cache == "" {
		return fmt.Errorf("--cache is required")
	}
	ps, err := pins()
	if err != nil {
		return err
	}
	// The official sing-box also runs the upstream server, so it is always
	// fetched.
	want := map[string]bool{"sing-box": true}
	for _, c := range strings.Split(*clients, ",") {
		if c = strings.TrimSpace(c); c != "" && c != "linker" {
			want[pinName(c)] = true
		}
	}
	for name := range want {
		p, ok := ps[name]
		if !ok {
			return fmt.Errorf("cores.json has no %s", name)
		}
		if err := fetchOne(*cache, name, p); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// pinName is the cores.json entry a client runs: the sing-box variants
// (sing-box-nofp, ...) are the official sing-box with another config.
func pinName(client string) string {
	switch client {
	case "sing-box-nofp", "sing-box-nosniff", "sing-box-bare":
		return "sing-box"
	}
	return client
}

func fetchOne(cache, name string, p pin) error {
	dst := corePath(cache, name, p)
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	fmt.Fprintf(os.Stderr, "bench: downloading %s %s\n", name, p.Version)
	cl := &http.Client{Timeout: 5 * time.Minute}
	resp, err := cl.Get(p.URL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", p.URL, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != p.SHA256 {
		return fmt.Errorf("sha256 %s, cores.json pins %s", got, p.SHA256)
	}
	var exe []byte
	switch p.Format {
	case "raw":
		exe = data
	case "gz":
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		if exe, err = io.ReadAll(zr); err != nil {
			return err
		}
	case "tar.gz":
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		tr := tar.NewReader(zr)
		for {
			h, err := tr.Next()
			if err != nil {
				return fmt.Errorf("%s not in the archive: %v", p.Member, err)
			}
			if h.Name == p.Member {
				if exe, err = io.ReadAll(tr); err != nil {
					return err
				}
				break
			}
		}
	default:
		return fmt.Errorf("unknown format %q", p.Format)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, exe, 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}
