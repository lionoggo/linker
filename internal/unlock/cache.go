package unlock

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// Reuse times (design section 5): a result is reused for Reuse; with
// force, results older than Floor are asked again. A failed check (error)
// is kept only for Floor, so it is asked again soon, but not at once.
const (
	Reuse = 6 * time.Hour
	Floor = 10 * time.Minute
)

// Due says whether a line and service with this cached result (ok: there
// is one) should be asked again now.
func Due(r api.UnlockResult, ok bool, now time.Time, force bool) bool {
	if !ok {
		return true
	}
	age := now.Sub(r.CheckedAt)
	if age < 0 {
		return true // checked "in the future": the clock was turned back
	}
	if age < Floor {
		return false
	}
	return force || r.Status == api.UnlockError || age >= Reuse
}

// Cache holds the results by line and service, and which list is in use,
// in one file (unlock.json, 0600) that survives restarts.
type Cache struct {
	mu   sync.Mutex
	path string
	f    cacheFile
}

type cacheFile struct {
	// List is the downloaded list in use: where it came from and when
	// (none: the built-in list).
	List    *ListSource                            `json:"list,omitempty"`
	Results map[string]map[string]api.UnlockResult `json:"results"`
	// Lines holds, for each line with results, the fingerprint of where
	// it went when it was checked (Fingerprint): a line whose destination
	// changed loses its results.
	Lines map[string]string `json:"lines,omitempty"`
}

// ListSource is where a downloaded list came from, and when.
type ListSource struct {
	URL     string    `json:"url"`
	Updated time.Time `json:"updated"`
}

// OpenCache reads the cache at path; a missing or unreadable file is an
// empty cache.
func OpenCache(path string) *Cache {
	c := &Cache{path: path}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &c.f)
	}
	if c.f.Results == nil {
		c.f.Results = map[string]map[string]api.UnlockResult{}
	}
	return c
}

// Results is a copy of every cached result.
func (c *Cache) Results() map[string]map[string]api.UnlockResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]map[string]api.UnlockResult, len(c.f.Results))
	for line, m := range c.f.Results {
		cp := make(map[string]api.UnlockResult, len(m))
		for k, v := range m {
			cp[k] = v
		}
		out[line] = cp
	}
	return out
}

// Get is the cached result of one line and service.
func (c *Cache) Get(line, target string) (api.UnlockResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.f.Results[line][target]
	return r, ok
}

// Put records a result (Save writes it).
func (c *Cache) Put(line, target string, r api.UnlockResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.f.Results[line]
	if m == nil {
		m = map[string]api.UnlockResult{}
		c.f.Results[line] = m
	}
	m[target] = r
}

// Fingerprint names where a line goes, without secrets: its protocol,
// server and port, and the node or group it connects through, hashed.
func Fingerprint(typ, server string, port int, via string) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%s", typ, strings.ToLower(server), port, via)))
	return hex.EncodeToString(h[:8])
}

// Sync matches the cache to the lines that exist now (fingerprint by
// name): results of lines that are gone, or whose fingerprint changed
// (same name, another server), are dropped. Lines with results and no
// fingerprint yet take the current one. It reports whether anything
// was dropped.
func (c *Cache) Sync(lines map[string]string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.f.Lines == nil {
		c.f.Lines = map[string]string{}
	}
	dropped := false
	for line := range c.f.Results {
		fp, ok := lines[line]
		if old, had := c.f.Lines[line]; !ok || had && old != fp {
			delete(c.f.Results, line)
			delete(c.f.Lines, line)
			dropped = true
			continue
		}
		c.f.Lines[line] = fp
	}
	for line := range c.f.Lines {
		if _, ok := c.f.Results[line]; !ok {
			delete(c.f.Lines, line)
		}
	}
	return dropped
}

// Source is the downloaded list in use, or nil for the built-in one.
func (c *Cache) Source() *ListSource {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.f.List == nil {
		return nil
	}
	s := *c.f.List
	return &s
}

// SetSource records the list in use (nil: the built-in one).
func (c *Cache) SetSource(s *ListSource) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.f.List = s
}

// Save writes the cache, dropping the results of lines keep says no
// longer exist (nil keeps all), atomically and readable by the owner only.
func (c *Cache) Save(keep func(line string) bool) error {
	c.mu.Lock()
	if keep != nil {
		for line := range c.f.Results {
			if !keep(line) {
				delete(c.f.Results, line)
			}
		}
	}
	b, err := json.MarshalIndent(c.f, "", "  ")
	c.mu.Unlock()
	if err != nil || c.path == "" {
		return err
	}
	return WriteFile(c.path, b)
}

// WriteFile writes b to path atomically with mode 0600.
func WriteFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
