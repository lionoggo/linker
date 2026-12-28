package daemon

import (
	"os"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/rulematch"
)

// setCache keeps the rule-set copies read for route explain, so the Home
// box stays fast: a copy is read again only when its file changes. The
// matchers hold tens of MB with many large sets, so they are all dropped
// once nothing was explained for explainCacheIdle.
type setCache struct {
	mu   sync.Mutex
	m    map[string]cachedSet // by copy name
	idle *time.Timer
}

const explainCacheIdle = 10 * time.Minute

// used puts off dropping the matchers. Callers hold c.mu.
func (c *setCache) used() {
	if c.idle == nil {
		c.idle = time.AfterFunc(explainCacheIdle, c.drop)
		return
	}
	c.idle.Reset(explainCacheIdle)
}

func (c *setCache) drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m = nil
}

type cachedSet struct {
	path  string
	mtime time.Time
	size  int64
	m     *rulematch.Matcher
	err   error
}

// explainSets gives route.Explain Linker's local rule-set copies for p,
// read on first use. No network access.
func (s *Service) explainSets(p *profile.Profile) func(string) (*rulematch.Matcher, bool, error) {
	files := s.ruleSetFiles(p)
	return func(name string) (*rulematch.Matcher, bool, error) {
		f, ok := files[name]
		if !ok {
			return nil, false, nil
		}
		st, err := os.Stat(f.Path)
		if err != nil {
			return nil, false, nil
		}
		c := &s.explainCache
		c.mu.Lock()
		defer c.mu.Unlock()
		c.used()
		if e, ok := c.m[name]; ok && e.path == f.Path && e.mtime.Equal(st.ModTime()) && e.size == st.Size() {
			return e.m, true, e.err
		}
		e := cachedSet{path: f.Path, mtime: st.ModTime(), size: st.Size()}
		data, err := os.ReadFile(f.Path)
		if err == nil {
			e.m, err = rulematch.Load(data, f.Format)
		}
		e.err = err
		if c.m == nil {
			c.m = map[string]cachedSet{}
		}
		c.m[name] = e
		return e.m, true, e.err
	}
}
