package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/core"
)

// The embedded tailnet in the helper. Its folders are the helper's own,
// per owner and tailnet, whatever the config names:
//
//	<Dir>/tailscale/<owner uid>/<name>/state       identity (root, 0700)
//	<Dir>/tailscale/<owner uid>/<name>/taildrop    received files (root, 0700)
//	<Dir>/tailscale/<owner uid>/<name>/generation  the hand-over it holds
//
// so the core, running as root, never reads or writes a folder the client
// chose, and two people never share a node. The daemon hands the identity
// over before the core starts the tailnet and takes it back (core.TailnetState);
// received files go to the daemon over the socket.

// tailnetRoot is the helper's folder for the owner's tailnet name.
func tailnetRoot(dir string, owner int, name string) string {
	who := "any" // Sanitize without an owner (tests, the CLI check)
	if owner >= 0 {
		who = strconv.Itoa(owner)
	}
	return filepath.Join(dir, "tailscale", who, core.TailnetSlug(name))
}

// forceTailnetDirs points the config's tailnet at the helper's own
// folders. One tailnet per config, as Linker's compiler makes.
func forceTailnetDirs(cfg map[string]any, dir string, owner int) error {
	eps, _ := cfg["endpoints"].([]any)
	n := 0
	for _, e := range eps {
		m, ok := e.(map[string]any)
		if !ok || m["type"] != "tailscale" {
			continue
		}
		if n++; n > 1 {
			return errors.New("helper: one tailnet per config")
		}
		tag, _ := m["tag"].(string)
		root := tailnetRoot(dir, owner, tag)
		m["state_directory"] = filepath.Join(root, "state")
		m["taildrop_directory"] = filepath.Join(root, "taildrop")
	}
	return nil
}

// tailnetOf is the folder name of config's tailnet ("" for none).
func tailnetOf(config []byte) string {
	var cfg struct {
		Endpoints []struct {
			Type string `json:"type"`
			Tag  string `json:"tag"`
		} `json:"endpoints"`
	}
	if json.Unmarshal(config, &cfg) != nil {
		return ""
	}
	for _, e := range cfg.Endpoints {
		if e.Type == "tailscale" {
			return core.TailnetSlug(e.Tag)
		}
	}
	return ""
}

func (f *filtered) tailnetPath(name string) (string, error) {
	if name == "" || core.TailnetSlug(name) != name {
		return "", fmt.Errorf("helper: bad tailnet name %q", name)
	}
	return tailnetRoot(f.dir, f.ownerUID, name), nil
}

// importTailnetLocked replaces the owner's copy of st.Name before the core
// starts it. While the core runs that tailnet, its identity is in use:
// the helper keeps its own (the daemon then sees an older generation and
// keeps its copy). Callers hold f.mu.
func (f *filtered) importTailnetLocked(st core.TailnetState) error {
	root, err := f.tailnetPath(st.Name)
	if err != nil {
		return err
	}
	if f.Core.Running() && f.tailnet == st.Name {
		log.Printf("linker helper: tailnet %s runs; its identity is kept", st.Name)
		return nil
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	if err := core.WriteTailnetState(filepath.Join(root, "state"), st.Files); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(root, "generation"), []byte(strconv.FormatUint(st.Generation, 10)))
}

// ExportTailnetState is the owner's copy of the tailnet name, with the
// generation it was handed over with (0: never).
func (f *filtered) ExportTailnetState(name string) (core.TailnetState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	root, err := f.tailnetPath(name)
	if err != nil {
		return core.TailnetState{}, err
	}
	st := core.TailnetState{Name: name}
	if b, err := os.ReadFile(filepath.Join(root, "generation")); err == nil {
		st.Generation, _ = strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	}
	st.Files, err = core.ReadTailnetState(filepath.Join(root, "state"))
	return st, err
}

func writeFileAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// The wrapped core's tailnet, passed through.

func (f *filtered) SupportsTailnet() bool {
	c, ok := f.Core.(core.TailnetCapability)
	return ok && c.SupportsTailnet()
}

func (f *filtered) tailnetCore() (core.Tailnet, error) {
	if t, ok := f.Core.(core.Tailnet); ok {
		return t, nil
	}
	return nil, core.ErrTailnetUnsupported
}

func (f *filtered) TailnetStatus(ctx context.Context) (core.TailnetStatus, error) {
	t, err := f.tailnetCore()
	if err != nil {
		return core.TailnetStatus{}, err
	}
	return t.TailnetStatus(ctx)
}

func (f *filtered) TailnetSetExitNode(ctx context.Context, peer string) error {
	t, err := f.tailnetCore()
	if err != nil {
		return err
	}
	return t.TailnetSetExitNode(ctx, peer)
}

func (f *filtered) TailnetLogout(ctx context.Context) error {
	t, err := f.tailnetCore()
	if err != nil {
		return err
	}
	return t.TailnetLogout(ctx)
}

func (f *filtered) taildrop() (core.Taildrop, error) {
	if t, ok := f.Core.(core.Taildrop); ok {
		return t, nil
	}
	return nil, core.ErrTailnetUnsupported
}

func (f *filtered) TaildropInbox(ctx context.Context) (core.TaildropInbox, error) {
	t, err := f.taildrop()
	if err != nil {
		return core.TaildropInbox{}, err
	}
	return t.TaildropInbox(ctx)
}

func (f *filtered) TaildropOpen(ctx context.Context, name string) (io.ReadCloser, int64, error) {
	t, err := f.taildrop()
	if err != nil {
		return nil, 0, err
	}
	return t.TaildropOpen(ctx, name)
}

func (f *filtered) TaildropDelete(name string) error {
	t, err := f.taildrop()
	if err != nil {
		return err
	}
	return t.TaildropDelete(name)
}

func (f *filtered) TaildropCancel(sender, name string) error {
	t, err := f.taildrop()
	if err != nil {
		return err
	}
	return t.TaildropCancel(sender, name)
}

func (f *filtered) TaildropSend(ctx context.Context, peer, name string, size int64, r io.Reader, progress func(int64)) error {
	t, err := f.taildrop()
	if err != nil {
		return err
	}
	return t.TaildropSend(ctx, peer, name, size, r, progress)
}

var (
	_ core.Tailnet           = (*filtered)(nil)
	_ core.Taildrop          = (*filtered)(nil)
	_ core.TailnetCapability = (*filtered)(nil)
)
