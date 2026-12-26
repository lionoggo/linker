package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/export"
	"github.com/chenhg5/linker/internal/helper"
	"github.com/chenhg5/linker/internal/mcp"
	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
	"github.com/chenhg5/linker/internal/skill"
	"github.com/chenhg5/linker/internal/version"
	"gopkg.in/yaml.v3"
)

// NewCore creates the proxy core for `linker daemon run`. main sets it so
// this package does not depend on a specific core.
var NewCore func() core.Core

// DaemonCore wraps the in-process core so enhanced mode can move it into
// the Linker Helper with label (where the helper is supported).
func DaemonCore(local core.Core, label string) core.Core {
	var r dual.Remote
	if sock := helper.PathsFor(label).Socket; sock != "" {
		r = remote.Dial(sock)
	}
	return dual.New(local, r)
}

// sudoUID is the user who ran sudo, else the current user.
func sudoUID() int {
	if v, err := strconv.Atoi(os.Getenv("SUDO_UID")); err == nil && v > 0 {
		return v
	}
	return os.Getuid()
}

func call(ctx context.Context, e *Env, method, path string, in, out any) error {
	c, err := e.Client()
	if err != nil {
		return err
	}
	return c.Do(ctx, method, path, in, out)
}

// do sends a request and returns the decoded response.
func do[T any](ctx context.Context, e *Env, method, path string, in any) (any, error) {
	var out T
	err := call(ctx, e, method, path, in, &out)
	return out, err
}

// get returns a runFunc for a simple GET.
func get[T any](path string) runFunc {
	return func(ctx context.Context, e *Env) (any, error) {
		return do[T](ctx, e, http.MethodGet, path, nil)
	}
}

// readInput reads --file (or "-" for stdin) or falls back to --text.
func readInput(e *Env, fileFlag, textFlag string) (string, error) {
	if textFlag != "" {
		if t := e.Str(textFlag); t != "" {
			return t, nil
		}
	}
	f := e.Str(fileFlag)
	switch f {
	case "":
		return "", &api.Error{Code: api.CodeBadRequest, Message: "no input", Suggestion: "pass --" + fileFlag + " (use - for stdin)"}
	case "-":
		b, err := io.ReadAll(e.Stdin)
		return string(b), err
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return "", &api.Error{Code: api.CodeNotFound, Message: err.Error()}
	}
	return string(b), nil
}

var dry = func(e *Env) bool { return e.Bool("dry-run") }

// urlFlags let an address that carries a secret (a subscription token)
// stay out of the command line, where ps and shell history see it.
var urlFlags = []FlagSpec{
	{Name: "url-file", Kind: KindString, Usage: "read the address from this file's first line instead (- for stdin): keeps a token out of the command line"},
}

// urlInput is --url, or the first line of --url-file; --url - reads it
// from stdin too. required says one of them must be given.
func urlInput(e *Env, required bool) (string, error) {
	u, f := strings.TrimSpace(e.Str("url")), strings.TrimSpace(e.Str("url-file"))
	if u != "" && f != "" {
		return "", &api.Error{Code: api.CodeBadRequest, Message: "both --url and --url-file given", Suggestion: "pass one of them"}
	}
	if u == "-" {
		f = "-"
	}
	if f != "" {
		var b []byte
		var err error
		if f == "-" {
			b, err = io.ReadAll(io.LimitReader(e.Stdin, 64<<10))
		} else {
			b, err = os.ReadFile(f)
		}
		if err != nil {
			return "", &api.Error{Code: api.CodeNotFound, Message: err.Error(), Suggestion: "--url-file names a file holding the address"}
		}
		u = ""
		for _, line := range strings.Split(string(b), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				u = line
				break
			}
		}
		if u == "" {
			from := f
			if f == "-" {
				from = "stdin"
			}
			return "", &api.Error{Code: api.CodeBadRequest, Message: "no address in " + from, Suggestion: "put the address on the first line"}
		}
	}
	if u == "" && required {
		return "", &api.Error{Code: api.CodeBadRequest, Message: "--url is required", Suggestion: "pass --url, or --url-file (- for stdin) to keep a token out of the command line"}
	}
	return u, nil
}

func humanOverrides(w io.Writer, v any) {
	l := v.(api.OverrideList)
	if len(l.Overrides) == 0 {
		fmt.Fprintln(w, "no overrides")
		return
	}
	for i, o := range l.Overrides {
		state := "on"
		switch {
		case !o.On():
			state = "off"
		case !o.Active:
			state = "waiting (no such subscription)"
		}
		fmt.Fprintf(w, "%d. %s  [%s, %s]\n", i, o.Name, o.Scope, state)
		for _, wn := range o.Warnings {
			if wn.Node != "" {
				fmt.Fprintf(w, "     ! %s: %s\n", wn.Node, wn.Text)
			} else {
				fmt.Fprintf(w, "     ! %s\n", wn.Text)
			}
		}
	}
}

func humanOverrideChange(w io.Writer, v any) {
	c := v.(api.OverrideChange)
	humanChange(w, c.Change)
	d := c.Diff
	for _, n := range d.Insecure {
		fmt.Fprintf(w, "  ! %s: certificate checks turned off (anyone on the path can pose as the server)\n", n)
	}
	for _, n := range d.Nodes.Added {
		fmt.Fprintf(w, "  + node %s\n", n)
	}
	for _, n := range d.Nodes.Removed {
		fmt.Fprintf(w, "  - node %s\n", n)
	}
	for _, n := range d.Nodes.Changed {
		fmt.Fprintf(w, "  ~ node %s: %s %q -> %q\n", n.Name, n.Field, n.From, n.To)
	}
	for _, g := range d.Groups.Added {
		fmt.Fprintf(w, "  + group %s\n", g)
	}
	for _, g := range d.Groups.Removed {
		fmt.Fprintf(w, "  - group %s\n", g)
	}
	for _, g := range d.Groups.Members {
		if len(g.Added)+len(g.Removed) > 0 {
			fmt.Fprintf(w, "  ~ group %s: +%v -%v\n", g.Group, g.Added, g.Removed)
		}
		if g.OrderTo != nil {
			fmt.Fprintf(w, "  ↕ group %s order: %v -> %v\n", g.Group, g.OrderFrom, g.OrderTo)
		}
	}
	for _, r := range d.Rules.Added {
		fmt.Fprintf(w, "  + rule %d: %s\n", r.At, r.Line)
	}
	for _, r := range d.Rules.Removed {
		fmt.Fprintf(w, "  - rule %s\n", r)
	}
	for _, r := range d.Rules.Moved {
		fmt.Fprintf(w, "  ↕ rule %d -> %d: %s\n", r.From, r.To, r.Line)
	}
	for _, wn := range d.Warnings {
		fmt.Fprintf(w, "  ! override %q: %s\n", wn.Override, wn.Text)
	}
}

func humanChange(w io.Writer, v any) {
	var ch api.Change
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, &ch)
	prefix := ""
	if ch.DryRun {
		prefix = "[dry-run] "
	}
	fmt.Fprintf(w, "%s%s", prefix, ch.Summary)
	if ch.Reloaded {
		fmt.Fprint(w, " (core reloaded)")
	}
	fmt.Fprintln(w)
	if ch.BackupID != "" {
		fmt.Fprintf(w, "  recovery point %s saved first; to undo: linker profile restore --backup %s --expect-revision %s, then --apply --preview <id>\n", ch.BackupID, ch.BackupID, ch.Revision)
	}
	marks := map[string]string{"add": "+", "remove": "-", "update": "~", "move": "↕"}
	for _, c := range ch.Changes {
		fmt.Fprintf(w, "  %s %s %s\n", marks[c.Action], strings.ReplaceAll(c.Kind, "_", " "), c.Name)
	}
	if ch.ChangesMore > 0 {
		fmt.Fprintf(w, "  … %d more\n", ch.ChangesMore)
	}
	for _, wn := range ch.Warnings {
		fmt.Fprintln(w, "warning:", wn)
	}
}

var commands []*Command

func init() {
	commands = []*Command{
		{
			Noun: "daemon", Verb: "run", Local: true,
			Summary: "run linkerd in the foreground: owns the profile, drives the core, serves the local API",
			Flags: []FlagSpec{
				{Name: "addr", Kind: KindString, Default: defaultAPIAddr(), Usage: "API listen address (loopback)"},
				{Name: "helper-label", Kind: KindString, Default: defaultHelperLabel(), Usage: "the Linker Helper to use for enhanced mode"},
				{Name: "no-updates", Kind: KindBool, Usage: "never look for Linker releases (a package manager updates this Linker, as on OpenWrt)"},
				{Name: "web-addr", Kind: KindString, Usage: "also serve the web UI here for browsers on the LAN, behind `linker web password`: address:port, or interface:port for that interface's address (a router: br-lan:9099)"},
				{Name: "server", Kind: KindBool, Usage: "runs as a server's service without a desktop (set by `linker server install`): the web UI hides the system proxy, launch at login and the menu bar"},
			},
			Run: func(ctx context.Context, e *Env) (any, error) {
				if NewCore == nil {
					return nil, &api.Error{Code: api.CodeUnsupported, Message: "this build has no proxy core"}
				}
				noUpdates := ""
				if e.Bool("no-updates") {
					noUpdates = "this Linker is updated by its package manager"
				}
				s, err := daemon.New(daemon.Config{Home: e.Home, Core: DaemonCore(NewCore(), e.Str("helper-label")),
					HelperSetup: helperSetup(e.Str("helper-label")), InstallHelper: helperInstaller(e.Str("helper-label")), NoUpdates: noUpdates, Server: e.Bool("server")})
				if err != nil {
					return nil, err
				}
				log.SetOutput(os.Stderr)
				daemon.CaptureLog(s)
				if err := daemon.KeepCrashOutput(e.Home); err != nil {
					log.Printf("linkerd: crash log: %v", err)
				}
				return nil, daemon.Run(ctx, s, daemon.RunOptions{Addr: e.Str("addr"), WebAddr: e.Str("web-addr")})
			},
		},
		{
			Noun: "helper", Verb: "run", Local: true,
			Summary: "run the Linker Helper (as root): the core for enhanced mode, served to one user on a local socket",
			Flags: []FlagSpec{
				{Name: "label", Kind: KindString, Default: defaultHelperLabel(), Usage: "service label; sets the socket and folder"},
				{Name: "owner-uid", Kind: KindInt, Default: "-1", Usage: "the user allowed to connect (default: the user who ran sudo)"},
				{Name: "socket", Kind: KindString, Usage: "override the socket path"},
				{Name: "dir", Kind: KindString, Usage: "override the helper's folder"},
				{Name: "owner-home", Kind: KindString, Usage: "override the owner's home folder (config files must be inside it)"},
			},
			Run: func(ctx context.Context, e *Env) (any, error) {
				if NewCore == nil {
					return nil, &api.Error{Code: api.CodeUnsupported, Message: "this build has no proxy core"}
				}
				uid := e.Int("owner-uid")
				if uid < 0 {
					uid = sudoUID()
				}
				home := e.Str("owner-home")
				if home == "" {
					u, err := user.LookupId(strconv.Itoa(uid))
					if err != nil {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("owner uid %d: %v", uid, err), Suggestion: "pass --owner-uid"}
					}
					home = u.HomeDir
				}
				paths := helper.PathsFor(e.Str("label"))
				if v := e.Str("socket"); v != "" {
					paths.Socket = v
				}
				if v := e.Str("dir"); v != "" {
					paths.Dir = v
				}
				if paths.Socket == "" {
					return nil, &api.Error{Code: api.CodeUnsupported, Message: "the Linker Helper runs on macOS and Linux"}
				}
				log.SetOutput(os.Stderr)
				return nil, helper.Serve(ctx, helper.Options{Socket: paths.Socket, Dir: paths.Dir, OwnerUID: uid, OwnerHome: home, Core: NewCore(), Resolver: net.DefaultResolver})
			},
		},
		{
			Noun: "helper", Verb: "install", Local: true,
			Summary: "install the Linker Helper as a system service for enhanced mode (macOS, or Linux with systemd; needs sudo); installing again upgrades it",
			Flags: []FlagSpec{
				{Name: "label", Kind: KindString, Default: defaultHelperLabel(), Usage: "service label (the preview app uses " + helper.PreviewLabel + ")"},
				{Name: "owner-uid", Kind: KindInt, Default: "-1", Usage: "the user allowed to use it (default: the user who ran sudo)"},
			},
			Example: "sudo linker helper install",
			Run: func(ctx context.Context, e *Env) (any, error) {
				uid := e.Int("owner-uid")
				if uid < 0 {
					uid = sudoUID()
				}
				if err := helper.Install(e.Str("label"), uid); err != nil {
					return nil, &api.Error{Code: api.CodeUnavailable, Message: err.Error(), Suggestion: "run it with sudo, or turn on enhanced mode in the app (it asks for the administrator password)"}
				}
				return map[string]any{"installed": true, "label": e.Str("label"), "owner_uid": uid, "socket": helper.PathsFor(e.Str("label")).Socket}, nil
			},
		},
		{
			Noun: "helper", Verb: "uninstall", Local: true,
			Summary: "remove the Linker Helper service (needs sudo); enhanced mode stops working until it is installed again",
			Flags:   []FlagSpec{{Name: "label", Kind: KindString, Default: defaultHelperLabel(), Usage: "service label"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				if err := helper.Uninstall(e.Str("label")); err != nil {
					return nil, &api.Error{Code: api.CodeUnavailable, Message: err.Error(), Suggestion: "run it with sudo"}
				}
				return map[string]any{"installed": false, "label": e.Str("label")}, nil
			},
		},
		{
			Noun: "helper", Verb: "status", Local: true,
			Summary: "is the Linker Helper installed, answering and compatible?",
			Flags:   []FlagSpec{{Name: "label", Kind: KindString, Default: defaultHelperLabel(), Usage: "service label"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				p := helper.PathsFor(e.Str("label"))
				out := map[string]any{"label": e.Str("label"), "installed": helper.Installed(e.Str("label")), "socket": p.Socket, "answering": false}
				if p.Socket != "" {
					c := remote.Dial(p.Socket)
					pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
					defer cancel()
					if err := c.Ping(pctx); err == nil {
						out["answering"] = true
						out["core_running"] = c.Running()
						out["version"], _ = c.LinkerVersionContext(pctx)
						if NewCore != nil {
							engine := NewCore()
							compatible, err := c.CompatibleContext(pctx, engine.Name(), engine.Version())
							out["compatible"] = compatible
							if err != nil {
								out["compatibility_error"] = err.Error()
							}
						}
					} else {
						out["error"] = err.Error()
					}
				}
				return out, nil
			},
		},
		{
			Noun: "skill", Verb: "install", Local: true, DryRun: true,
			Summary: "install the Linker skill for Claude Code and Codex (~/.claude/skills, ~/.codex/skills)",
			Flags:   []FlagSpec{{Name: "agent", Kind: KindStrings, Usage: "claude, codex or all (default: all agents found on this computer)", Enum: []string{"claude", "codex", "all"}}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				home, err := os.UserHomeDir()
				if err != nil {
					return nil, err
				}
				got, err := skill.Install(home, e.Strs("agent"), dry(e))
				if err != nil {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: err.Error()}
				}
				return map[string]any{"dry_run": dry(e), "skills": got,
					"next": "start a new agent session so it loads the skill; check with `linker status`"}, nil
			},
		},
		{
			Noun: "skill", Verb: "show", Local: true, Summary: "print the Linker skill (SKILL.md)",
			Run: func(ctx context.Context, e *Env) (any, error) {
				_, err := e.Stdout.Write(skill.Content)
				return nil, err
			},
		},
		{
			Noun: "mcp", Local: true,
			Summary: "serve Linker to MCP clients over stdio (claude mcp add linker -- linker mcp)",
			Run: func(ctx context.Context, e *Env) (any, error) {
				// The daemon may start after the client: connect per call.
				call := func(ctx context.Context, method, path string, in, out any) error {
					c, err := client.New(e.Home)
					if err != nil {
						return err
					}
					return c.Do(ctx, method, path, in, out)
				}
				// Sending a local file (send_taildrop) streams it from here,
				// as the user: the daemon never opens a path of yours.
				upload := func(ctx context.Context, path string, q url.Values, file string, out any) error {
					c, err := client.New(e.Home)
					if err != nil {
						return err
					}
					fi, err := os.Stat(file)
					if err != nil {
						return &api.Error{Code: api.CodeNotFound, Message: err.Error(), Suggestion: "pass the path of a regular file"}
					}
					if !fi.Mode().IsRegular() {
						return &api.Error{Code: api.CodeBadRequest, Message: "not a regular file"}
					}
					if q.Get("name") == "" {
						q.Set("name", filepath.Base(file))
					}
					if q.Get("dry_run") == "true" {
						return c.Upload(ctx, path, q, nil, -1, out)
					}
					f, err := os.Open(file)
					if err != nil {
						return &api.Error{Code: api.CodeNotFound, Message: err.Error()}
					}
					defer f.Close()
					return c.Upload(ctx, path, q, f, fi.Size(), out)
				}
				return nil, mcp.Serve(ctx, e.Stdin, e.Stdout, call, mcp.WithUploader(upload))
			},
		},
		{
			Noun: "status", Summary: "daemon, core, mode, system proxy and groups at a glance",
			Flags: []FlagSpec{{Name: "brief", Kind: KindBool, Usage: "leave out each group's member list (member_count says how many): small with thousands of lines"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				path := "/v1/status"
				if e.Bool("brief") {
					path += "?brief=true"
				}
				return do[api.Status](ctx, e, http.MethodGet, path, nil)
			},
			Human: humanStatus,
		},
		{
			Noun: "web", Verb: "password", Local: true, DryRun: true,
			Summary: "set the password of the LAN web UI (daemon run --web-addr); asks for it, or reads one line from stdin",
			Flags:   []FlagSpec{{Name: "clear", Kind: KindBool, Usage: "remove the password: nobody can sign in"}},
			Example: "linker web password",
			Run:     webPassword, Human: humanWebPassword,
		},
		{
			Noun: "server", Verb: "install", Local: true, DryRun: true,
			Summary: "install Linker as a systemd service on a Linux server without a desktop, managed from a browser (needs root); run it again from a newer release to upgrade",
			Flags: []FlagSpec{
				{Name: "web-addr", Kind: KindString, Usage: "web UI address:port (default 0.0.0.0:9099, or the installed one); beyond loopback it needs a password; 127.0.0.1:9099 for a server on the internet (SSH tunnel or reverse proxy)"},
				{Name: "home-dir", Kind: KindString, Usage: "the service's data folder (default /var/lib/linker, or the installed one)"},
				{Name: "user", Kind: KindString, Usage: "the system user it runs as, created when missing (default linker)"},
				{Name: "bin", Kind: KindString, Usage: "where the binary is installed (default /usr/local/bin/linker)"},
				{Name: "password-stdin", Kind: KindBool, Usage: "read the web password from the first line of stdin (otherwise asked on a terminal when none is set)"},
			},
			Example:  "sudo linker server install",
			Examples: []string{"printf '%s\\n' \"$PW\" | sudo linker server install --password-stdin", "sudo linker server install --web-addr 127.0.0.1:9099", "linker server install --dry-run"},
			Run:      serverInstall, Human: humanServerResult,
		},
		{
			Noun: "server", Verb: "uninstall", Local: true, DryRun: true,
			Summary: "remove the systemd service `linker server install` made (needs root); keeps the data unless --purge",
			Flags:   []FlagSpec{{Name: "purge", Kind: KindBool, Usage: "also remove the data folder (profile, subscriptions, web password) and the user"}},
			Example: "sudo linker server uninstall",
			Run:     serverUninstall, Human: humanServerResult,
		},
		{
			Noun: "server", Verb: "status", Local: true,
			Summary: "show the Linker service on this server: running or not, web UI address, password, version",
			Run:     serverStatus, Human: humanServerStatus,
		},
		{
			Noun: "version", Summary: "print the Linker version", Local: true,
			Run: func(ctx context.Context, e *Env) (any, error) {
				return map[string]string{"version": version.Version}, nil
			},
		},
		{
			Noun: "core", Verb: "start", Summary: "start (or restart) the proxy core", DryRun: true,
			Flags: []FlagSpec{{Name: "system-proxy", Kind: KindBool, Usage: "also point the OS proxy at Linker"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/core/start", api.StartRequest{SystemProxy: e.Bool("system-proxy"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "core", Verb: "stop", Summary: "stop the proxy core and restore the OS proxy if Linker set it", DryRun: true,
			Flags: []FlagSpec{{Name: "force", Kind: KindBool, Usage: "stop even if the OS proxy or DNS cannot be restored first"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/core/stop", api.StopRequest{DryRun: dry(e), Force: e.Bool("force")})
			},
			Human: humanChange,
		},
		{
			Noun: "mode", Verb: "set", Summary: "switch outbound mode", DryRun: true,
			Flags:   []FlagSpec{{Name: "mode", Kind: KindString, Required: true, Usage: "rule, global or direct", Enum: modes}},
			Example: "linker mode set --mode global",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/mode", api.ModeRequest{Mode: e.Str("mode"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "node", Verb: "list", Summary: "list nodes (secrets masked unless --secrets); --source, --q and --limit narrow a long list, and total counts the matches",
			Flags: []FlagSpec{
				{Name: "source", Kind: KindString, Usage: "only lines from here: manual (added by hand) or a subscription name"},
				{Name: "q", Kind: KindString, Usage: "only lines whose name contains this (any case)"},
				{Name: "limit", Kind: KindInt, Usage: "at most this many lines (0: all); truncated says some were left out"},
				{Name: "secrets", Kind: KindBool, Usage: "include passwords and UUIDs"},
			},
			Example: "linker node list --source airport --q JP --limit 20",
			Run: func(ctx context.Context, e *Env) (any, error) {
				q := url.Values{}
				if e.Bool("secrets") {
					q.Set("secrets", "true")
				}
				if src := nodeSource(e.Str("source")); src != "" {
					q.Set("source", src)
				}
				if v := e.Str("q"); v != "" {
					q.Set("q", v)
				}
				if n := e.Int("limit"); n != 0 {
					q.Set("limit", strconv.Itoa(n))
				}
				path := "/v1/nodes"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return do[api.NodeList](ctx, e, http.MethodGet, path, nil)
			},
			Human: humanNodes,
		},
		{
			Noun: "node", Verb: "share", Summary: "print a node's share link (secrets are placeholders unless --secrets)",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "node name"},
				{Name: "secrets", Kind: KindBool, Usage: "include the password, UUID or key: anyone with the link can use the node"},
			},
			Example: "linker node share --name \"HK 01\"",
			Run: func(ctx context.Context, e *Env) (any, error) {
				q := url.Values{"name": {e.Str("name")}}
				if e.Bool("secrets") {
					q.Set("secrets", "true")
				}
				return do[api.NodeShare](ctx, e, http.MethodGet, "/v1/nodes/share?"+q.Encode(), nil)
			},
			Human: func(w io.Writer, v any) {
				r := v.(api.NodeShare)
				fmt.Fprintln(w, r.URI)
				if !r.Secrets {
					fmt.Fprintln(w, "note: secrets are placeholders; add --secrets for a link others can import")
				}
				for _, x := range r.Warnings {
					fmt.Fprintln(w, "note: "+x)
				}
			},
		},
		{
			Noun: "node", Verb: "export", Summary: "export nodes as Clash YAML, sing-box outbounds or a base64 link list (secrets are placeholders unless --secrets)", DryRun: true,
			Flags: []FlagSpec{
				{Name: "format", Kind: KindString, Required: true, Usage: "clash, singbox or links", Enum: []string{"clash", "singbox", "links"}},
				{Name: "name", Kind: KindStrings, Usage: "node to export (repeatable; default: every node)"},
				{Name: "secrets", Kind: KindBool, Usage: "include passwords, UUIDs and keys"},
				{Name: "output", Kind: KindString, Usage: "write the export to this file (mode 0600 with --secrets) instead of printing it"},
			},
			Example: "linker node export --format clash --output nodes.yaml",
			Run: func(ctx context.Context, e *Env) (any, error) {
				path := "/v1/nodes/export"
				if e.Bool("secrets") {
					path += "?secrets=true"
				}
				if out := e.Str("output"); out != "" {
					if err := checkOutputPath(out); err != nil {
						return nil, err
					}
				}
				var res export.Result
				if err := call(ctx, e, http.MethodPost, path, api.NodesExport{Format: e.Str("format"), Names: e.Strs("name")}, &res); err != nil {
					return nil, err
				}
				if out := e.Str("output"); out != "" && dry(e) {
					// Say what would be written, write nothing.
					return exportWritten{Result: res, Output: out, DryRun: true}, nil
				}
				if out := e.Str("output"); out != "" {
					mode := os.FileMode(0o644)
					if res.Secrets {
						mode = 0o600
					}
					if err := writeFileMode(out, []byte(res.Content), mode); err != nil {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: err.Error()}
					}
					return exportWritten{Result: res, Output: out}, nil
				}
				return res, nil
			},
			Human: func(w io.Writer, v any) {
				var r export.Result
				out := ""
				switch x := v.(type) {
				case exportWritten:
					r, out = x.Result, x.Output
				case export.Result:
					r = x
				}
				if out == "" {
					fmt.Fprint(w, r.Content)
					if !strings.HasSuffix(r.Content, "\n") {
						fmt.Fprintln(w)
					}
				} else {
					fmt.Fprintf(w, "wrote %d nodes to %s\n", len(r.Nodes), out)
				}
				if !r.Secrets {
					fmt.Fprintln(w, "note: secrets are placeholders (YOUR_PASSWORD, ...); add --secrets to include them")
				}
				for _, sk := range r.Skipped {
					fmt.Fprintf(w, "skipped %s: %s\n", sk.Name, sk.Reason)
				}
				for _, fs := range r.FromSubscription {
					fmt.Fprintf(w, "note: %s is %s\n", fs.Name, export.SubscriptionNote(fs.Subscription))
				}
				for _, x := range r.Warnings {
					fmt.Fprintln(w, "note: "+x)
				}
			},
		},
		{
			Noun: "node", Verb: "import", DryRun: true,
			Summary: "add nodes from share links (vless/vmess/ss/trojan/hy2/tuic), base64 lists or Clash YAML",
			Flags: []FlagSpec{
				{Name: "text", Kind: KindString, Usage: "links or YAML inline"},
				{Name: "file", Kind: KindString, Usage: "file to read, - for stdin"},
			},
			Example: `linker node import --text "vless://...#US"`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				text, err := readInput(e, "file", "text")
				if err != nil {
					return nil, err
				}
				return do[api.ImportResult](ctx, e, http.MethodPost, "/v1/nodes/import", api.ImportRequest{Text: text, DryRun: dry(e)})
			},
			Human: func(w io.Writer, v any) {
				r := v.(api.ImportResult)
				humanChange(w, r.Change)
				for _, n := range r.Filled {
					fmt.Fprintf(w, "filled in %s: it has its credentials again\n", n)
				}
				for _, s := range r.Skipped {
					fmt.Fprintf(w, "skipped %s: %s\n", s.Item, s.Reason)
				}
			},
		},
		{
			Noun: "node", Verb: "remove", Summary: "remove profile nodes (and their group and rule references)", DryRun: true,
			Flags: []FlagSpec{{Name: "name", Kind: KindStrings, Required: true, Usage: "node name"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/nodes/remove", api.NamesRequest{Names: e.Strs("name"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "node", Verb: "delays", Summary: "the last latency measured for each node or group (node test, the window or the menu bar), with when; does not measure",
			Flags: []FlagSpec{
				{Name: "max-age", Kind: KindInt, Default: "600", Usage: "only measurements this many seconds old or newer; 0 for every one kept (Linker keeps the last per node across restarts)"},
			},
			Example: "linker node delays --max-age 0",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Delays](ctx, e, http.MethodGet, "/v1/delays?max_age="+strconv.Itoa(e.Int("max-age")), nil)
			},
			Human: func(w io.Writer, v any) {
				d := v.(api.Delays).Delays
				for _, n := range slices.Sorted(maps.Keys(d)) {
					x := d[n]
					ago := humanAgo(time.Since(x.At))
					if x.Error != "" {
						fmt.Fprintf(w, "%-32s %-12s %s\n", n, ago, x.Error)
					} else {
						fmt.Fprintf(w, "%-32s %-12s %d ms\n", n, ago, x.MS)
					}
				}
				if len(d) == 0 {
					fmt.Fprintln(w, "nothing measured in that time: linker node test, or --max-age 0 for older results")
				}
			},
		},
		{
			Noun: "node", Verb: "test", Summary: "measure latency through nodes or groups, fastest first",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindStrings, Usage: "node or group (default: every node)"},
				{Name: "group", Kind: KindString, Usage: "test every member of this group"},
				{Name: "url", Kind: KindString, Usage: "test URL (default: profile test_url)"},
				{Name: "timeout-ms", Kind: KindInt, Default: "5000", Usage: "per-node timeout"},
			},
			Example: "linker node test --group Proxy",
			Run: func(ctx context.Context, e *Env) (any, error) {
				req := api.TestRequest{Names: e.Strs("name"), Group: e.Str("group"), URL: e.Str("url"), TimeoutMS: e.Int("timeout-ms")}
				return do[api.TestResult](ctx, e, http.MethodPost, "/v1/test", req)
			},
			Human: humanTest,
		},
		{
			Noun: "settings", Verb: "show", Summary: "everyday settings: local proxy port, LAN access, test URL, DNS, launch at login, the app's accent colour and Overview page",
			Run: get[api.Settings]("/v1/settings"),
		},
		{
			Noun: "settings", Verb: "set", Summary: "change everyday settings (unset flags keep their value)", DryRun: true,
			Flags: []FlagSpec{
				{Name: "listen", Kind: KindString, Usage: "local HTTP+SOCKS proxy, e.g. 127.0.0.1:7890"},
				{Name: "browser-listen", Kind: KindString, Usage: "the browser extension's local address, e.g. 127.0.0.1:7891 (empty: none)"},
				{Name: "socks-listen", Kind: KindString, Usage: "an extra SOCKS5-only port, e.g. 127.0.0.1:7892 ('' turns it off; open to the LAN with --allow-lan, without a password)"},
				{Name: "http-listen", Kind: KindString, Usage: "an extra HTTP-only port, e.g. 127.0.0.1:7893 ('' turns it off; open to the LAN with --allow-lan, without a password)"},
				{Name: "ipv6", Kind: KindOnOff, Usage: "IPv6 (off: names resolve to IPv4 only and connections to public IPv6 are refused, never sent around the proxy; desktop only)"},
				{Name: "ipv6-allow-ula", Kind: KindOnOff, Usage: "with IPv6 off, let non-public IPv6 (ULA fc00::/7) resolve and follow the rules while public IPv6 stays filtered in DNS and refused (desktop only)"},
				{Name: "tun-stack", Kind: KindString, Usage: "enhanced mode's network stack", Enum: []string{"system", "gvisor", "mixed"}},
				{Name: "tun-mtu", Kind: KindInt, Usage: "enhanced mode's interface MTU, 1280 to 9000 (0: the core's default)"},
				{Name: "fake-ip-filter", Kind: KindStrings, Usage: "a name that keeps its real answer while Fake IP is on: example.com, +.example.com (with subdomains), .example.com (subdomains only), *.example.com, geosite:<category>, rule-set:<name> (repeatable; replaces the list; '' clears it)"},
				{Name: "tun-strict-route", Kind: KindOnOff, Usage: "enhanced mode keeps traffic from going around the interface (off only to debug: DNS may leak)"},
				{Name: "quick-links-trusted", Kind: KindStrings, Usage: "the kinds of linker:// link that still run without asking: a subset of the trusted ones, or none (trust itself is given in the app, when a link asks)", Enum: []string{"mode", "select", "route", "none"}},
				{Name: "allow-lan", Kind: KindOnOff, Usage: "let other devices use the proxy"},
				{Name: "test-url", Kind: KindString, Usage: "latency test URL"},
				{Name: "dns-remote", Kind: KindStrings, Usage: "resolver for proxied traffic (repeatable)"},
				{Name: "dns-direct", Kind: KindStrings, Usage: "resolver for direct traffic (repeatable; system = OS resolver)"},
				{Name: "tailscale-bypass", Kind: KindOnOff, Usage: "opt-in tailnet/process bypass in enhanced mode"},
				{Name: "log-level", Kind: KindString, Usage: "the least important log lines kept (trace, debug, info, warn, error); takes effect at once, connections stay up", Enum: []string{"trace", "debug", "info", "warn", "error"}},
				{Name: "launch-at-login", Kind: KindOnOff, Usage: "start Linker when you log in (only when the Linker app runs)"},
				{Name: "menu-bar-speed", Kind: KindOnOff, Usage: "speed next to the menu-bar icon (only when the Linker app runs)"},
				{Name: "launch-silently", Kind: KindOnOff, Usage: "opened at login, start in the tray (menu bar) without the window (only when the Linker app runs)"},
				{Name: "lightweight-window", Kind: KindOnOff, Usage: "closing the window frees it, leaving the tray and the core; opening it builds it again (only when the Linker app runs)"},
				{Name: "android-per-app", Kind: KindString, Usage: "Linker for Android: off, include (only --android-app apps use the VPN) or exclude (they go around it)", Enum: []string{"off", "include", "exclude"}},
				{Name: "android-app", Kind: KindStrings, Usage: "an Android package for the per-app VPN (repeatable; replaces the list)"},
				{Name: "accent", Kind: KindString, Usage: "the accent colour of the app and the LAN web UI on this computer (default mist)", Enum: api.Accents},
				{Name: "home-layout", Kind: KindString, Usage: `the Overview page's cards, in order, as JSON: {"cards":[{"id":"connection","size":"full"},...]} (size third, twoThirds or full; replaces the layout)`},
				{Name: "home-layout-reset", Kind: KindBool, Usage: "back to the default Overview page"},
			},
			Example:  "linker settings set --listen 127.0.0.1:7899",
			Examples: []string{"linker settings set --socks-listen 127.0.0.1:7892 --dry-run", "linker settings set --http-listen ''"},
			Run: func(ctx context.Context, e *Env) (any, error) {
				// PATCH: only what is given changes, even if something else
				// changes the settings at the same time.
				req := api.SettingsPatch{DryRun: dry(e)}
				if e.Has("listen") {
					v := e.Str("listen")
					req.Listen = &v
				}
				if e.Has("test-url") {
					v := e.Str("test-url")
					req.TestURL = &v
				}
				if e.Has("browser-listen") {
					v := e.Str("browser-listen")
					req.BrowserListen = &v
				}
				if e.Has("socks-listen") {
					v := e.Str("socks-listen")
					req.SOCKSListen = &v
				}
				if e.Has("http-listen") {
					v := e.Str("http-listen")
					req.HTTPListen = &v
				}
				if e.Has("tun-stack") {
					v := e.Str("tun-stack")
					req.TUNStack = &v
				}
				if e.Has("tun-mtu") {
					v := e.Int("tun-mtu")
					req.TUNMTU = &v
				}
				if e.Has("fake-ip-filter") {
					list := []string{}
					for _, v := range e.Strs("fake-ip-filter") {
						if v = strings.TrimSpace(v); v != "" {
							list = append(list, v)
						}
					}
					req.FakeIPFilter = &list
				}
				if e.Has("log-level") {
					v := e.Str("log-level")
					req.LogLevel = &v
				}
				if e.Has("accent") {
					v := e.Str("accent")
					req.Accent = &v
				}
				if e.Has("home-layout") {
					var l api.HomeLayout
					if err := json.Unmarshal([]byte(e.Str("home-layout")), &l); err != nil {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: "--home-layout: " + err.Error(),
							Suggestion: `pass JSON such as {"cards":[{"id":"connection","size":"full"}]}; linker settings show prints the current one`}
					}
					req.HomeLayout = &l
				}
				req.HomeLayoutReset = e.Bool("home-layout-reset")
				if v := e.Strs("quick-links-trusted"); len(v) > 0 {
					kinds := []string{}
					for _, k := range v {
						for _, k := range strings.Split(k, ",") {
							if k = strings.TrimSpace(k); k != "" && k != "none" {
								kinds = append(kinds, k)
							}
						}
					}
					req.QuickLinksTrusted = &kinds
				}
				if v := e.Strs("dns-remote"); len(v) > 0 {
					req.DNSRemote = &v
				}
				if v := e.Strs("dns-direct"); len(v) > 0 {
					req.DNSDirect = &v
				}
				if e.Has("android-per-app") || len(e.Strs("android-app")) > 0 {
					// The section is replaced as a whole: keep what is not given.
					cur, err := get[api.Settings]("/v1/settings")(ctx, e)
					if err != nil {
						return nil, err
					}
					a := profile.Android{}
					if c := cur.(api.Settings).Android; c != nil {
						a = *c
					}
					if e.Has("android-per-app") {
						a.PerApp = e.Str("android-per-app")
					}
					if v := e.Strs("android-app"); len(v) > 0 {
						a.Apps = v
					}
					req.Android = &a
				}
				for flag, dst := range map[string]**bool{"launch-at-login": &req.LaunchAtLogin, "tailscale-bypass": &req.TUNPreserveTailscale, "allow-lan": &req.AllowLAN, "ipv6": &req.IPv6, "ipv6-allow-ula": &req.IPv6AllowULA, "tun-strict-route": &req.TUNStrictRoute, "menu-bar-speed": &req.MenuBarSpeed, "launch-silently": &req.LaunchSilently, "lightweight-window": &req.LightweightWindow} {
					if v := e.Str(flag); v != "" {
						b := v == "true"
						if !b && v != "false" {
							return nil, &api.Error{Code: api.CodeBadRequest, Message: "--" + flag + " must be true or false"}
						}
						*dst = &b
					}
				}
				return do[api.Change](ctx, e, http.MethodPatch, "/v1/settings", req)
			},
			Human: humanChange,
		},
		{
			Noun: "event", Verb: "list",
			Summary: "recent routing decisions with their reasons: speed picks, line switches, app routes, reloads, moved connections",
			Flags:   []FlagSpec{{Name: "limit", Kind: KindInt, Default: "50", Usage: "how many of the latest"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return get[api.EventList](fmt.Sprintf("/v1/events?limit=%d", e.Int("limit")))(ctx, e)
			},
			Human: func(w io.Writer, v any) {
				for _, ev := range v.(api.EventList).Events {
					fmt.Fprintf(w, "%s  %-7s %s\n", ev.Time.Local().Format("15:04:05"), ev.Kind, ev.Text)
				}
			},
		},
		{
			Noun: "log", Verb: "list",
			Summary: "the latest log lines from the proxy core and Linker, oldest first; secrets are masked",
			Flags: append(append([]FlagSpec{}, logFlags...),
				FlagSpec{Name: "limit", Kind: KindInt, Default: "200", Usage: "how many of the latest (at most 2000)"}),
			Examples: []string{"linker log list --level warn", "linker log list --source core --q tokyo --limit 50"},
			Run:      listLogs,
			Human:    humanLogs,
		},
		{
			Noun: "log", Verb: "tail",
			Summary: "print the latest log lines, then new ones as they come, until Ctrl-C (JSON: one object per line)",
			Flags: append(append([]FlagSpec{}, logFlags...),
				FlagSpec{Name: "lines", Kind: KindInt, Default: "20", Usage: "how many of the latest to print first"}),
			Examples: []string{"linker log tail --level error", "linker log tail --source linker --lines 0"},
			Run:      tailLogs,
		},
		{
			Noun: "diag", Verb: "export", DryRun: true,
			Summary: "save a report for support: version, system, settings and profile summary (names and counts), recent logs, events and errors; secrets are left out",
			Flags: []FlagSpec{
				{Name: "output", Kind: KindString, Usage: "file to write: .zip (diagnostics.json and logs.txt) or .json, mode 0600 (Windows: the folder's permissions); an existing file is replaced; - prints the JSON (default: linker-diagnostics-<time>.zip here)"},
			},
			Examples: []string{"linker diag export", "linker diag export --output report.json", "linker diag export --output -"},
			Run:      exportDiagnostics,
			Human:    humanDiag,
		},
		{
			Noun: "temp", Verb: "list", Summary: "temporary rules in force (made with --for, --ttl or --until), the soonest to end first",
			Run:   get[api.TempRules]("/v1/temporary"),
			Human: humanTemp,
		},
		{
			Noun: "temp", Verb: "extend", Summary: "change when a temporary rule ends", DryRun: true,
			Flags: []FlagSpec{
				{Name: "id", Kind: KindString, Required: true, Usage: "from `linker temp list`"},
				{Name: "for", Kind: KindString, Usage: "from now: 30m, 2h, 1d"},
				{Name: "until", Kind: KindString, Usage: "or until this time (RFC 3339)"},
			},
			Example: "linker temp extend --id 3f2a9c01 --for 1h",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/temporary/extend", api.TempChange{ID: e.Str("id"), DryRun: dry(e), Temporary: api.Temporary{For: e.Str("for"), Until: e.Str("until")}})
			},
			Human: humanChange,
		},
		{
			Noun: "temp", Verb: "remove", Summary: "end a temporary rule now", DryRun: true,
			Flags: []FlagSpec{{Name: "id", Kind: KindString, Required: true, Usage: "from `linker temp list`"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/temporary/remove", api.TempChange{ID: e.Str("id"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "module", Verb: "list", Summary: "modules: rule sets switched on and off as a whole, in the order they apply (addresses masked unless --secrets)",
			Flags: []FlagSpec{{Name: "secrets", Kind: KindBool, Usage: "show the full addresses (they may carry a token)"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				path := "/v1/modules"
				if e.Bool("secrets") {
					path += "?secrets=true"
				}
				return get[api.ModuleList](path)(ctx, e)
			},
			Human: humanModules,
		},
		{
			Noun: "module", Verb: "add",
			Summary: "read a module (a Surge .sgmodule or Linker's YAML) and show what it would do; it is added only with --yes or `linker module apply`",
			DryRun:  true,
			Flags: []FlagSpec{
				{Name: "url", Kind: KindString, Usage: "https address; checked for newer versions on --interval; - reads it from stdin"},
				urlFlags[0],
				{Name: "file", Kind: KindString, Usage: "a module file (- for stdin)"},
				{Name: "name", Kind: KindString, Usage: "name it (default: the module's own)"},
				{Name: "via", Kind: KindString, Usage: "where rules with a policy Linker lacks go: proxy (default, the current line), auto, a country code, node:<name>, direct"},
				{Name: "interval", Kind: KindString, Usage: "how often an address is checked (default 24h; at least 1h)"},
				{Name: "yes", Kind: KindBool, Usage: "add it right after showing the preview"},
			},
			Example: "linker module add --file block-ads.sgmodule",
			Run: func(ctx context.Context, e *Env) (any, error) {
				u, err := urlInput(e, false)
				if err != nil {
					return nil, err
				}
				if u != "" && e.Str("file") != "" {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "both an address and --file given", Suggestion: "pass --url (or --url-file) or --file"}
				}
				src := api.ModuleSource{URL: u, Name: e.Str("name"), Via: e.Str("via"), Interval: e.Str("interval")}
				if src.URL == "" {
					text, err := readInput(e, "file", "")
					if err != nil {
						return nil, err
					}
					src.Text = text
				}
				var pv api.ModulePreview
				err = call(ctx, e, http.MethodPost, "/v1/modules/preview", src, &pv)
				if err != nil || !e.Bool("yes") {
					return pv, err
				}
				var ch api.Change
				err = call(ctx, e, http.MethodPost, "/v1/modules/apply", api.ModuleApply{PreviewID: pv.PreviewID, DryRun: dry(e)}, &ch)
				return moduleResult{Preview: pv, Change: &ch}, err
			},
			Human: humanModuleResult,
		},
		{
			Noun: "module", Verb: "apply", Summary: "add or update a module as previewed (`linker module add` or `linker module update` print the preview id)", DryRun: true,
			Flags: []FlagSpec{{Name: "preview", Kind: KindString, Required: true, Usage: "the preview id"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/modules/apply", api.ModuleApply{PreviewID: e.Str("preview"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "module", Verb: "update",
			Summary: "read a module's address now and show what a newer version changes; it is used only with --yes or `linker module apply`",
			DryRun:  true,
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "from `linker module list`"},
				{Name: "yes", Kind: KindBool, Usage: "apply the newer version right after showing what changes"},
			},
			Run: func(ctx context.Context, e *Env) (any, error) {
				var pv api.ModulePreview
				err := call(ctx, e, http.MethodPost, "/v1/modules/update", api.ModuleRef{Name: e.Str("name"), DryRun: dry(e) && !e.Bool("yes")}, &pv)
				if err != nil || !e.Bool("yes") || pv.PreviewID == "" {
					return pv, err
				}
				var ch api.Change
				err = call(ctx, e, http.MethodPost, "/v1/modules/apply", api.ModuleApply{PreviewID: pv.PreviewID, DryRun: dry(e)}, &ch)
				return moduleResult{Preview: pv, Change: &ch}, err
			},
			Human: humanModuleResult,
		},
		{
			Noun: "module", Verb: "enable", Summary: "turn a module on", DryRun: true,
			Flags: []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "from `linker module list`"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/modules/enable", api.ModuleRef{Name: e.Str("name"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "module", Verb: "disable", Summary: "turn a module off; its rules stop applying", DryRun: true,
			Flags: []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "from `linker module list`"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/modules/disable", api.ModuleRef{Name: e.Str("name"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "module", Verb: "set", Summary: "change where a module's unknown policies go, how often it is checked, or its place in the list", DryRun: true,
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "from `linker module list`"},
				{Name: "via", Kind: KindString, Usage: "proxy, auto, a country code, node:<name>, direct"},
				{Name: "interval", Kind: KindString, Usage: "how often its address is checked (12h, 1d)"},
				{Name: "position", Kind: KindInt, Default: "-1", Usage: "its place, 0 = first (applies first)"},
			},
			Run: func(ctx context.Context, e *Env) (any, error) {
				req := api.ModuleSet{Name: e.Str("name"), Via: e.Str("via"), Interval: e.Str("interval"), DryRun: dry(e)}
				if p := e.Int("position"); p >= 0 {
					req.Position = &p
				}
				return do[api.Change](ctx, e, http.MethodPost, "/v1/modules/set", req)
			},
			Human: humanChange,
		},
		{
			Noun: "module", Verb: "remove", Summary: "remove a module and its rules", DryRun: true,
			Flags: []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "from `linker module list`"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/modules/remove", api.ModuleRef{Name: e.Str("name"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "notification", Verb: "list",
			Summary: "recent notifications (plans expiring, enhanced mode failing, updates, line failovers, network policies) and which kinds are on",
			Flags:   []FlagSpec{{Name: "since", Kind: KindInt, Default: "0", Usage: "only those after this id"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return get[api.Notifications](fmt.Sprintf("/v1/notifications?since=%d", e.Int("since")))(ctx, e)
			},
			Human: humanNotifications,
		},
		{
			Noun: "autobackup", Verb: "show", Summary: "the backup schedule: on or off, how often, how many are kept, and what it last did",
			Run: get[api.AutoBackup]("/v1/backups/schedule"), Human: humanAutoBackup,
		},
		{
			Noun: "autobackup", Verb: "set", DryRun: true,
			Summary: "schedule backups of the configuration on this computer (unset flags keep their value)",
			Flags: []FlagSpec{
				{Name: "enabled", Kind: KindOnOff, Usage: "make scheduled backups"},
				{Name: "interval", Kind: KindString, Usage: "how often", Enum: api.AutoBackupIntervals},
				{Name: "keep", Kind: KindInt, Usage: "how many scheduled backups to keep, 1 to 100 (older ones are removed)"},
				{Name: "only-changed", Kind: KindOnOff, Usage: "skip a backup when the configuration is as at the last one"},
			},
			Example:  "linker autobackup set --enabled --interval 24h --keep 7",
			Examples: []string{"linker autobackup set --no-enabled", "linker autobackup set --keep 30 --no-only-changed"},
			Run: func(ctx context.Context, e *Env) (any, error) {
				req := api.AutoBackupPatch{DryRun: dry(e)}
				onOff := func(name string, dst **bool) error {
					switch v := e.Str(name); v {
					case "":
					case "true", "false":
						b := v == "true"
						*dst = &b
					default:
						return &api.Error{Code: api.CodeBadRequest, Message: "--" + name + " must be true or false"}
					}
					return nil
				}
				if err := onOff("enabled", &req.Enabled); err != nil {
					return nil, err
				}
				if err := onOff("only-changed", &req.OnlyWhenChanged); err != nil {
					return nil, err
				}
				if e.Has("interval") {
					v := e.Str("interval")
					req.Interval = &v
				}
				if e.Has("keep") {
					v := e.Int("keep")
					req.Keep = &v
				}
				if req.Enabled == nil && req.OnlyWhenChanged == nil && req.Interval == nil && req.Keep == nil {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "say what to change", Suggestion: "e.g. --enabled --interval 24h; `linker autobackup show` shows the schedule"}
				}
				return do[api.AutoBackup](ctx, e, http.MethodPatch, "/v1/backups/schedule", req)
			},
			Human: humanAutoBackup,
		},
		{
			Noun: "autobackup", Verb: "run", DryRun: true,
			Summary: "save a scheduled backup now, changed or not (restore it like a recovery point: `linker profile list-backups`)",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.AutoBackupResult](ctx, e, http.MethodPost, "/v1/backups/run", api.AutoBackupRun{DryRun: dry(e)})
			},
			Human: func(w io.Writer, v any) {
				r := v.(api.AutoBackupResult)
				switch {
				case r.DryRun:
					fmt.Fprintln(w, "would save a scheduled backup now")
				case r.Backup != nil:
					fmt.Fprintf(w, "saved %s (%d bytes)\n", r.Backup.ID, r.Backup.Size)
				}
			},
		},
		{
			Noun: "notification", Verb: "set", Summary: "turn kinds of notifications on or off (unset flags keep their value)", DryRun: true,
			Flags: []FlagSpec{
				{Name: "subscription", Kind: KindOnOff, Usage: "a plan expiring, expired or running out of data"},
				{Name: "enhanced", Kind: KindOnOff, Usage: "enhanced mode failed, or the Linker Helper stopped"},
				{Name: "update", Kind: KindOnOff, Usage: "a newer Linker is out"},
				{Name: "failover", Kind: KindOnOff, Usage: "an automatic group left a line that stopped answering"},
				{Name: "network", Kind: KindOnOff, Usage: "a network policy took effect"},
				{Name: "temporary", Kind: KindOnOff, Usage: "a temporary rule ended"},
				{Name: "modules", Kind: KindOnOff, Usage: "a module has a newer version to look at"},
				{Name: "smart", Kind: KindOnOff, Usage: "a smart group moved to a member that scores better"},
				{Name: "backup", Kind: KindOnOff, Usage: "scheduled backups keep failing (said once, until one works)"},
				{Name: "tailnet", Kind: KindOnOff, Usage: "a file arrived over the tailnet, or the tailnet waits for a login"},
				{Name: "performance", Kind: KindOnOff, Usage: "Linker uses more than 1 GB of memory, or its memory keeps rising for half an hour"},
			},
			Example: "linker notification set --failover --no-temporary",
			Run: func(ctx context.Context, e *Env) (any, error) {
				req := api.NotificationSettings{Settings: map[string]bool{}, DryRun: dry(e)}
				for _, c := range api.NoteCategories {
					if v := e.Str(c); v != "" {
						if v != "true" && v != "false" {
							return nil, &api.Error{Code: api.CodeBadRequest, Message: "--" + c + " must be true or false"}
						}
						req.Settings[c] = v == "true"
					}
				}
				if len(req.Settings) == 0 {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "say which kinds to change", Suggestion: "e.g. --failover true; `linker notification list` shows them"}
				}
				return do[api.Notifications](ctx, e, http.MethodPatch, "/v1/notifications", req)
			},
			Human: humanNotifications,
		},
		{
			Noun: "net", Verb: "audit", Summary: "read-only macOS tunnel, route and DNS audit with Linker's recovery record (redacted by default)",
			Flags: []FlagSpec{{Name: "target", Kind: KindStrings, Usage: "IP literal to inspect without sending traffic (repeatable, at most 16)"}, {Name: "redact", Kind: KindBool, Default: "true", Usage: "remove IPs, domains and service names for export; false exposes local network details"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				q := url.Values{}
				q.Set("redact", strconv.FormatBool(e.Bool("redact")))
				for _, ip := range e.Strs("target") {
					q.Add("target", ip)
				}
				return get[api.NetworkAudit]("/v1/net/audit?"+q.Encode())(ctx, e)
			},
			Human: func(w io.Writer, v any) {
				r := v.(api.NetworkAudit)
				fmt.Fprintf(w, "Network audit (%s, redacted=%t); observations do not certify connectivity\n", r.Platform, r.Redacted)
				for _, f := range r.Findings {
					fmt.Fprintf(w, "  %s: %s\n", f.Severity, f.Summary)
				}
				fmt.Fprintln(w, "Use --json for interfaces, routes, resolvers and change records.")
			},
		},
		{
			Noun: "net", Verb: "check",
			Summary: "is it this computer's own connection (Wi-Fi, cable, broadband, mobile data) or the node? measures both and says which is unstable",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Diagnosis](ctx, e, http.MethodPost, "/v1/diagnose", struct{}{})
			},
			Human: func(w io.Writer, v any) {
				d := v.(api.Diagnosis)
				verdict := map[string]string{
					"ok":      "all good: the network and the node are steady",
					"local":   "this computer's network is unstable; switching nodes will not help, check Wi-Fi, the cable or the broadband",
					"line":    "the network is fine, the node is unstable; try another node",
					"offline": "no internet: this computer cannot reach anything",
					"off":     "the network is fine (Linker is off, so no node was checked)",
				}[d.Verdict]
				fmt.Fprintln(w, verdict)
				fmt.Fprintf(w, "  network: %d ms, jitter %d ms, lost %d/%d\n", d.Local.AvgMS, d.Local.JitterMS, d.Local.Lost, d.Local.Samples)
				if d.Line != nil {
					fmt.Fprintf(w, "  node %s: %d ms, jitter %d ms, lost %d/%d\n", d.Node, d.Line.AvgMS, d.Line.JitterMS, d.Line.Lost, d.Line.Samples)
				}
			},
		},
		{
			Noun: "site", Verb: "check", Summary: "can Google, YouTube, ChatGPT, GitHub, Netflix, Baidu be opened through Linker right now",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[[]api.SiteResult](ctx, e, http.MethodPost, "/v1/check", api.CheckRequest{})
			},
			Human: func(w io.Writer, v any) {
				for _, r := range v.([]api.SiteResult) {
					if r.OK {
						fmt.Fprintf(w, "✓ %-10s %5d ms  via %s\n", r.Name, r.MS, r.Via)
					} else {
						fmt.Fprintf(w, "✗ %-10s %s\n", r.Name, r.Error)
					}
				}
			},
		},
		{
			Noun: "node", Verb: "nickname", DryRun: true,
			Summary: "give a node a display name (empty --nickname removes it); rules keep using the node name",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "node name"},
				{Name: "nickname", Kind: KindString, Usage: "name to show, at most 40 characters"},
			},
			Example: "linker node nickname --name \"台湾HiNet[M][Trojan]\" --nickname 台湾家宽",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/nodes/nickname", api.Nickname{Name: e.Str("name"), Nickname: e.Str("nickname"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "node", Verb: "via", DryRun: true,
			Summary: "chain proxies: the node connects through another node or group (empty --via connects it directly)",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "node name"},
				{Name: "via", Kind: KindString, Usage: "node or group to connect through; empty removes the chain"},
			},
			Example: "linker node via --name \"US Home\" --via HK",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/nodes/via", api.Via{Name: e.Str("name"), Via: e.Str("via"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "node", Verb: "speed",
			Summary: "measure download speed through the quickest nodes and move speed-picked groups (Auto, Auto <CC>) to the fastest; about 1 MB per node (--dry-run measures and says where they would go)", DryRun: true,
			Flags: []FlagSpec{{Name: "last", Kind: KindBool, Usage: "show the last results without measuring"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				if e.Bool("last") {
					return get[api.SpeedPick]("/v1/speed")(ctx, e)
				}
				return do[api.SpeedPick](ctx, e, http.MethodPost, "/v1/speed", api.SpeedRequest{DryRun: dry(e)})
			},
		},
		{
			Noun: "node", Verb: "regions", Summary: "where each node's traffic exits, as measured earlier (node locate); reads the cache, measures nothing",
			Flags:   []FlagSpec{{Name: "name", Kind: KindStrings, Usage: "only these nodes (repeatable)"}},
			Example: `linker node regions --name "JP 01"`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				var all map[string]api.Region
				if err := call(ctx, e, http.MethodGet, "/v1/regions", nil, &all); err != nil || len(e.Strs("name")) == 0 {
					return all, err
				}
				out := map[string]api.Region{}
				for _, n := range e.Strs("name") {
					if r, ok := all[n]; ok {
						out[n] = r
					}
				}
				return out, nil
			},
		},
		{
			Noun: "node", Verb: "locate", Summary: "measure where each node's traffic exits (country and city of its real exit IP), through the node; cached 24 h",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindStrings, Usage: "node name (default: every node)"},
				{Name: "force", Kind: KindBool, Usage: "measure again even if a recent result exists"},
			},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[map[string]api.Region](ctx, e, http.MethodPost, "/v1/regions/locate", api.LocateRequest{Names: e.Strs("name"), Force: e.Bool("force")})
			},
		},
		{
			Noun: "node", Verb: "unlock", DryRun: true,
			Summary: "check whether services (Netflix, Disney+, YouTube Premium, ChatGPT, Claude, Gemini) work through lines, and in which region: asks those services through each line, spaced out; results are reused for 6 h. Needs Linker on; at most 100 lines and 10 minutes per check. The check goes on if this command is stopped (`linker unlock cancel` stops it); --dry-run says what would be asked and what comes from the cache, asking nothing",
			Flags: []FlagSpec{
				{Name: "node", Kind: KindStrings, Usage: "line to check (repeatable; default: every line)"},
				{Name: "group", Kind: KindString, Usage: "check this group's lines instead"},
				{Name: "target", Kind: KindStrings, Usage: "service id from `linker unlock list`, e.g. netflix (repeatable; default: every service)"},
				{Name: "force", Kind: KindBool, Usage: "ask again results younger than 6 h (not those of the last 10 minutes)"},
			},
			Example: `linker node unlock --node "JP 01" --target netflix`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				req := api.UnlockCheckRequest{Nodes: e.Strs("node"), Group: e.Str("group"), Targets: e.Strs("target"), Force: e.Bool("force"), DryRun: dry(e)}
				return do[api.UnlockCheck](ctx, e, http.MethodPost, "/v1/unlock/check", req)
			},
			Human: humanUnlockCheck,
		},
		{
			Noun: "unlock", Verb: "list", Summary: "the services Linker can check, the list in use, and each line's last results (checks nothing; node unlock checks)",
			Flags:   []FlagSpec{{Name: "node", Kind: KindStrings, Usage: "only these lines' results (repeatable)"}},
			Example: `linker unlock list --node "JP 01"`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				var st api.UnlockState
				if err := call(ctx, e, http.MethodGet, "/v1/unlock", nil, &st); err != nil || len(e.Strs("node")) == 0 {
					return st, err
				}
				keep := map[string]map[string]api.UnlockResult{}
				for _, n := range e.Strs("node") {
					if r, ok := st.Results[n]; ok {
						keep[n] = r
					}
				}
				st.Results = keep
				return st, nil
			},
			Human: humanUnlockList,
		},
		{
			Noun: "unlock", Verb: "cancel", Summary: "stop the service check under way (node unlock); what it has not checked yet is not kept",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.UnlockCancel](ctx, e, http.MethodPost, "/v1/unlock/cancel", nil)
			},
			Human: func(w io.Writer, v any) {
				if v.(api.UnlockCancel).Canceled {
					fmt.Fprintln(w, "stopped the service check")
				} else {
					fmt.Fprintln(w, "no service check was running")
				}
			},
		},
		{
			Noun: "unlock", Verb: "update", DryRun: true,
			Summary: "download a newer list of services to check (default: the address used last, else Linker's own list on GitHub; https only); a list that breaks the limits is refused and the one in use stays",
			Flags:   []FlagSpec{{Name: "url", Kind: KindString, Usage: "https address of a list in Linker's format"}},
			Example: "linker unlock update --dry-run",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.UnlockUpdate](ctx, e, http.MethodPost, "/v1/unlock/update", api.UnlockUpdateRequest{URL: e.Str("url"), DryRun: dry(e)})
			},
			Human: humanUnlockUpdate,
		},
		{
			Noun: "app", Verb: "list", Summary: "apps that used the network recently, the route they took, and any per-app rule",
			Run: get[api.AppList]("/v1/apps"),
		},
		{
			Noun: "app", Verb: "route", DryRun: true,
			Summary: "choose how one app's traffic goes: follow (the current line and rules), auto (fastest node), a country code (fastest node exiting there), node:<name> (that node), proxy or direct",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "app name as `linker app list` shows it"},
				{Name: "via", Kind: KindString, Required: true, Usage: "follow, auto, proxy, direct, a country code such as US, or one node: node:<name>"},
				{Name: "for", Kind: KindString, Usage: "temporary: for how long (30m, 2h, 1d); undone by itself, without changing your rules"},
				{Name: "until", Kind: KindString, Usage: "temporary: until this time (RFC 3339, e.g. 2026-12-01T23:59:00+08:00)"},
			},
			Example: "linker app route --name ChatGPT --via US",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/apps/route", api.AppRoute{Name: e.Str("name"), Via: e.Str("via"), DryRun: dry(e),
					Temporary: api.Temporary{For: e.Str("for"), Until: e.Str("until")}})
			},
			Human: humanChange,
		},
		{
			Noun: "traffic", Verb: "show", Summary: "current upload/download speed, totals and open connections",
			Run: get[api.Traffic]("/v1/traffic"),
			Human: func(w io.Writer, v any) {
				t := v.(api.Traffic)
				fmt.Fprintf(w, "↑ %s/s  ↓ %s/s  · total ↑ %s ↓ %s · %d connections\n",
					bytes(t.UpBPS), bytes(t.DownBPS), bytes(t.UpTotal), bytes(t.DownTotal), t.Connections)
			},
		},
		{
			Noun: "performance", Verb: "show", Summary: "memory and CPU Linker's own processes use (the app or daemon, and the Linker Helper while enhanced mode runs), a memory alert, and how long the latest core restarts took",
			Aliases: []string{"perf show"},
			Flags:   []FlagSpec{{Name: "history", Kind: KindBool, Usage: "include the memory sampled every 10 seconds over the last hour"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				path := "/v1/performance"
				if e.Bool("history") {
					path += "?history=true"
				}
				return get[api.Performance](path)(ctx, e)
			},
			Human: func(w io.Writer, v any) {
				p := v.(api.Performance)
				fmt.Fprintf(w, "memory %s\n", bytes(int64(p.Memory)))
				switch {
				case p.Alert == nil:
				case p.Alert.Kind == "high":
					fmt.Fprintf(w, "  ! above %s since %s\n", bytes(api.MemoryHighLimit), p.Alert.Since.Local().Format("15:04"))
				default:
					fmt.Fprintf(w, "  ! kept rising over the last half hour, from %s\n", bytes(int64(p.Alert.From)))
				}
				for _, x := range p.Processes {
					if x.Unreported {
						fmt.Fprintf(w, "  %-7s not reported (update the Linker Helper)\n", x.Role)
						continue
					}
					cpu := "—"
					if x.CPUPercent != nil {
						cpu = fmt.Sprintf("%.1f%%", *x.CPUPercent)
					}
					fmt.Fprintf(w, "  %-7s pid %-7d memory %-9s cpu %-7s go heap %-9s goroutines %d  up %s\n", x.Role, x.PID, bytes(int64(x.Memory)), cpu,
						bytes(int64(x.GoHeap)), x.Goroutines, time.Since(x.Started).Round(time.Second))
				}
				if len(p.History) > 1 {
					lo, hi := p.History[0].Memory, p.History[0].Memory
					for _, h := range p.History {
						lo, hi = min(lo, h.Memory), max(hi, h.Memory)
					}
					fmt.Fprintf(w, "last %s: %s – %s\n", p.History[len(p.History)-1].At.Sub(p.History[0].At).Round(time.Minute), bytes(int64(lo)), bytes(int64(hi)))
				}
				if len(p.CoreStarts) > 0 {
					fmt.Fprintln(w, "core starts (latest last):")
				}
				for _, c := range p.CoreStarts {
					kind := "start"
					if c.Reload {
						kind = "restart"
					}
					if c.Enhanced {
						kind += ", enhanced"
					}
					if c.Failed {
						kind += ", failed"
					}
					fmt.Fprintf(w, "  %s  %-8s %s\n", c.At.Local().Format("15:04:05"), (time.Duration(c.TookMS) * time.Millisecond).String(), kind)
				}
			},
		},
		{
			Noun: "conn", Verb: "list", Summary: "open connections: host, app, rule and route, newest first",
			Aliases: []string{"connection list"},
			Run:     get[api.ConnectionList]("/v1/connections"),
			Human: func(w io.Writer, v any) {
				for _, c := range v.(api.ConnectionList).Connections {
					app := c.Process
					if i := strings.LastIndexAny(app, "/\\"); i >= 0 {
						app = app[i+1:]
					}
					fmt.Fprintf(w, "%-32s %-14s %-28s ↑%-8s ↓%s\n", c.Host, app, strings.Join(c.Chain, " → "), bytes(c.Upload), bytes(c.Download))
				}
			},
		},
		{
			Noun: "request", Verb: "list", Summary: "request history: open and recently closed connections (the last 1000), newest first, with app, rule, route and bytes",
			Aliases: []string{"req list"},
			Flags: []FlagSpec{
				{Name: "app", Kind: KindString, Usage: "only this app (name or path, substring)"},
				{Name: "host", Kind: KindString, Usage: "only hosts containing this"},
				{Name: "via", Kind: KindString, Usage: "direct, proxy or reject", Enum: []string{"direct", "proxy", "reject"}},
				{Name: "state", Kind: KindString, Usage: "active, closed or failed", Enum: []string{"active", "closed", "failed"}},
				{Name: "q", Kind: KindString, Usage: "search host, app, rule and route"},
				{Name: "limit", Kind: KindInt, Default: "50", Usage: "at most this many (up to 1000)"},
			},
			Example: "linker request list --app Chrome --via proxy",
			Run: func(ctx context.Context, e *Env) (any, error) {
				q := url.Values{}
				for _, k := range []string{"app", "host", "via", "state", "q"} {
					if v := e.Str(k); v != "" {
						q.Set(k, v)
					}
				}
				q.Set("limit", strconv.Itoa(e.Int("limit")))
				return do[api.RequestList](ctx, e, http.MethodGet, "/v1/requests?"+q.Encode(), nil)
			},
			Human: func(w io.Writer, v any) {
				l := v.(api.RequestList)
				for _, r := range l.Requests {
					state := "    "
					if r.Error != "" {
						state = "fail"
					} else if r.Active {
						state = "open"
					}
					fmt.Fprintf(w, "%s %s %-32s %-16s %-28s ↑%-8s ↓%s\n", r.Start.Local().Format("15:04:05"), state, r.Host, r.App, strings.Join(r.Chain, " → "), bytes(r.Upload), bytes(r.Download))
					if r.Error != "" {
						fmt.Fprintf(w, "         %s\n", r.Error)
					}
				}
				if l.Total > len(l.Requests) {
					fmt.Fprintf(w, "(%d of %d; --limit for more)\n", len(l.Requests), l.Total)
				}
			},
		},
		{
			Noun: "device", Verb: "list", Summary: "LAN proxy clients, recent requests and traffic retained for 90 days",
			Run: get[api.DeviceList]("/v1/devices"),
			Human: func(w io.Writer, v any) {
				for _, d := range v.(api.DeviceList).Devices {
					fmt.Fprintf(w, "%-39s %-20s %-7s %d open  ↑%-9s ↓%-9s %s\n", d.IP, d.Name, d.Source, d.Active, bytes(d.Up), bytes(d.Down), d.Route)
				}
			},
		},
		{
			Noun: "device", Verb: "setup", Summary: "LAN interface addresses and shared HTTP/SOCKS5 proxy port",
			Run: get[api.LAN]("/v1/lan"),
			Human: func(w io.Writer, v any) {
				l := v.(api.LAN)
				fmt.Fprintf(w, "allow_lan=%t running=%t listen=%s\n", l.AllowLAN, l.Running, l.Listen)
				if l.AllowLAN {
					for _, a := range l.Addresses {
						fmt.Fprintf(w, "%s  %s\n", net.JoinHostPort(a.IP, strconv.Itoa(l.Port)), a.Interface)
					}
				}
			},
		},
		{
			Noun: "device", Verb: "route", Summary: "put an exact SRC-IP-CIDR rule first, overriding existing site and app rules", DryRun: true,
			Flags:   []FlagSpec{{Name: "ip", Kind: KindString, Required: true, Usage: "device IPv4 or IPv6 address"}, {Name: "via", Kind: KindString, Required: true, Usage: "follow, proxy, auto, direct, reject, country code or node:<name>"}},
			Example: "linker device route --ip 192.168.1.50 --via direct --dry-run",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/devices/route", api.DeviceRoute{IP: e.Str("ip"), Via: e.Str("via"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "tailscale", Verb: "status", Summary: "the built-in tailnet: state, login page, this node, peers, exit node, Taildrop folder and settings",
			Run:   get[api.TailscaleStatus]("/v1/tailscale"),
			Human: humanTailscale,
		},
		{
			Noun: "tailscale", Verb: "set", DryRun: true,
			Summary: "change the profile's tailscale block: only the flags given change, a list flag replaces its list; --off removes the block and keeps the node's identity",
			Flags: []FlagSpec{
				{Name: "control-url", Kind: KindString, Usage: "coordination server (http:// or https://); empty uses Tailscale's own"},
				{Name: "hostname", Kind: KindString, Usage: "this node's name in the tailnet (empty: the machine name)"},
				{Name: "ephemeral", Kind: KindOnOff, Usage: "leave the tailnet when this computer goes offline"},
				{Name: "accept-routes", Kind: KindOnOff, Usage: "use the subnets other nodes advertise"},
				{Name: "accept-search-domain", Kind: KindOnOff, Usage: "resolve short MagicDNS names"},
				{Name: "exit-node", Kind: KindString, Usage: "default exit node: a device name or tailnet address (empty: none)"},
				{Name: "exit-node-allow-lan-access", Kind: KindOnOff, Usage: "keep the local network reachable while an exit node is in use"},
				{Name: "advertise-routes", Kind: KindStrings, Usage: "subnet this computer offers the tailnet, e.g. 192.168.1.0/24 (repeatable; '' clears the list)"},
				{Name: "advertise-exit-node", Kind: KindOnOff, Usage: "offer this computer as an exit node"},
				{Name: "advertise-tags", Kind: KindStrings, Usage: "ACL tag this node asks for, tag:name (repeatable; '' clears the list)"},
				{Name: "allow-local-ports", Kind: KindStrings, Usage: "restrict local service access to these ports (repeatable; '' restores native access; Linker's own ports stay blocked)"},
				{Name: "taildrop-dir", Kind: KindString, Usage: "folder for received files (absolute, or starting with ~/)"},
				{Name: "off", Kind: KindBool, Usage: "remove the tailscale block from the profile; the node's identity stays until `linker tailscale logout`"},
				{Name: "preserve-external", Kind: KindOnOff, Usage: "change external Tailscale preservation in the same transaction (off with built-in Tailscale; on with --off)"},
			},
			Example: "linker tailscale set --accept-routes on --dry-run",
			Run: func(ctx context.Context, e *Env) (any, error) {
				off := e.Bool("off")
				for _, name := range []string{"control-url", "hostname", "ephemeral", "accept-routes", "accept-search-domain", "exit-node",
					"exit-node-allow-lan-access", "advertise-routes", "advertise-exit-node", "advertise-tags", "allow-local-ports", "taildrop-dir"} {
					if off && e.Has(name) {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: "--off removes the tailscale block; do not combine it with configuration flags",
							Suggestion: "run `linker tailscale set --off`, or `linker tailscale logout` to delete this node's identity too"}
					}
				}
				st, err := do[api.TailscaleStatus](ctx, e, http.MethodGet, "/v1/tailscale", nil)
				if err != nil {
					return nil, err
				}
				status := st.(api.TailscaleStatus)
				req := api.TailscaleSet{ProfileRevision: status.ProfileRevision, DryRun: dry(e)}
				if e.Has("preserve-external") {
					v := e.Str("preserve-external")
					if v != "true" && v != "false" {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: "--preserve-external must be true or false"}
					}
					preserve := v == "true"
					req.PreserveExternal = &preserve
				}
				if off {
					req.Off = true
					return do[api.Change](ctx, e, http.MethodPut, "/v1/tailscale", req)
				}
				cfg := profile.Tailscale{}
				if status.Config != nil {
					cfg = *status.Config
				}
				for _, f := range []struct {
					name string
					dst  *bool
				}{
					{"ephemeral", &cfg.Ephemeral}, {"accept-routes", &cfg.AcceptRoutes}, {"accept-search-domain", &cfg.AcceptSearchDomain},
					{"exit-node-allow-lan-access", &cfg.ExitNodeAllowLANAccess}, {"advertise-exit-node", &cfg.AdvertiseExitNode},
				} {
					if !e.Has(f.name) {
						continue
					}
					v := e.Str(f.name)
					if v != "true" && v != "false" {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: "--" + f.name + " must be on or off"}
					}
					*f.dst = v == "true"
				}
				if e.Has("control-url") {
					cfg.ControlURL = e.Str("control-url")
				}
				if e.Has("hostname") {
					cfg.Hostname = e.Str("hostname")
				}
				if e.Has("exit-node") {
					cfg.ExitNode = e.Str("exit-node")
				}
				if e.Has("taildrop-dir") {
					cfg.TaildropDir = e.Str("taildrop-dir")
				}
				list := func(name string) []string {
					var out []string
					for _, v := range e.Strs(name) {
						if v = strings.TrimSpace(v); v != "" {
							out = append(out, v)
						}
					}
					return out
				}
				if e.Has("advertise-routes") {
					cfg.AdvertiseRoutes = list("advertise-routes")
				}
				if e.Has("advertise-tags") {
					cfg.AdvertiseTags = list("advertise-tags")
				}
				if e.Has("allow-local-ports") {
					var ports []int
					for _, p := range list("allow-local-ports") {
						n, err := strconv.Atoi(p)
						if err != nil {
							return nil, &api.Error{Code: api.CodeBadRequest, Message: "--allow-local-ports takes port numbers",
								Suggestion: "for example --allow-local-ports 8080 --allow-local-ports 8081"}
						}
						ports = append(ports, n)
					}
					cfg.AllowLocalPorts = ports
				}
				req.Config = &cfg
				return do[api.Change](ctx, e, http.MethodPut, "/v1/tailscale", req)
			},
			Human: humanChange,
		},
		{
			Noun: "tailscale", Verb: "login", DryRun: true,
			Summary: "log in to the tailnet: with a key it is saved and used once; without one the status shows the login page",
			Flags:   []FlagSpec{{Name: "auth-key-stdin", Kind: KindBool, Usage: "read the login key from the first line of stdin (it is never passed on the command line)"}},
			Example: "linker tailscale login --auth-key-stdin < key.txt",
			Run: func(ctx context.Context, e *Env) (any, error) {
				req := api.TailscaleLogin{DryRun: dry(e)}
				if e.Bool("auth-key-stdin") {
					b, err := io.ReadAll(io.LimitReader(e.Stdin, 4096))
					if err != nil {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: "read the login key from stdin: " + err.Error()}
					}
					req.AuthKey = strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
					if req.AuthKey == "" {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: "no login key on stdin",
							Suggestion: "pipe it: linker tailscale login --auth-key-stdin < key.txt"}
					}
				}
				return do[api.TailscaleLoginResult](ctx, e, http.MethodPost, "/v1/tailscale/login", req)
			},
			Human: humanChange,
		},
		{
			Noun: "tailscale", Verb: "logout", DryRun: true,
			Summary: "leave the tailnet: deletes this computer's node identity and the saved login key; the next login is a new device",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/tailscale/logout", api.TailscaleLogout{DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "tailscale", Verb: "exit-node", DryRun: true,
			Summary: "use a tailnet device as exit node, live (no restart), or none; the choice is kept like a group's",
			Flags: []FlagSpec{
				{Name: "peer", Kind: KindString, Usage: "device name, MagicDNS name or tailnet address"},
				{Name: "none", Kind: KindBool, Usage: "use no exit node"},
			},
			Example: "linker tailscale exit-node --peer exit --dry-run",
			Run: func(ctx context.Context, e *Env) (any, error) {
				peer, none := strings.TrimSpace(e.Str("peer")), e.Bool("none")
				if (peer == "") == !none {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "pass --peer <device> or --none, exactly one of them",
						Suggestion: "`linker tailscale status` lists the devices"}
				}
				if none {
					peer = ""
				}
				return do[api.Change](ctx, e, http.MethodPut, "/v1/tailscale/exit-node", api.TailscaleExitNode{Peer: peer, DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "taildrop", Verb: "list", Summary: "files received over the tailnet and transfers in progress",
			Run: get[api.TaildropList]("/v1/taildrop"),
			Human: func(w io.Writer, v any) {
				l := v.(api.TaildropList)
				fmt.Fprintf(w, "%s\n", l.Dir)
				for _, f := range l.Files {
					fmt.Fprintf(w, "%-40s %10s  %s\n", f.Name, bytes(f.Size), f.Sender)
				}
				for _, f := range l.Receiving {
					fmt.Fprintf(w, "%-40s %10s  receiving from %s\n", f.Name, bytes(f.Size), f.Sender)
				}
			},
		},
		{
			Noun: "taildrop", Verb: "send", DryRun: true,
			Summary: "send a file to a tailnet device of the same Tailscale user; it is streamed from the file, never stored by Linker; a device the control server reports offline is tried anyway (with a warning)",
			Flags: []FlagSpec{
				{Name: "peer", Kind: KindString, Required: true, Usage: "device name, MagicDNS name or tailnet address"},
				{Name: "file", Kind: KindString, Required: true, Usage: "path of a regular file"},
				{Name: "name", Kind: KindString, Usage: "name the device receives it under (default: the file's name)"},
			},
			Example: "linker taildrop send --peer laptop --file ./report.pdf --dry-run",
			Run: func(ctx context.Context, e *Env) (any, error) {
				path := e.Str("file")
				fi, err := os.Stat(path)
				if err != nil {
					return nil, &api.Error{Code: api.CodeNotFound, Message: err.Error(), Suggestion: "pass the path of a regular file"}
				}
				if !fi.Mode().IsRegular() {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "not a regular file",
						Suggestion: "send a regular file (a folder or a device cannot be sent)"}
				}
				name := strings.TrimSpace(e.Str("name"))
				if name == "" {
					name = filepath.Base(path)
				}
				q := url.Values{"peer": {e.Str("peer")}, "name": {name}}
				c, err := e.Client()
				if err != nil {
					return nil, err
				}
				var out api.Change
				if dry(e) {
					q.Set("dry_run", "true")
					if err := c.Upload(ctx, "/v1/taildrop/send", q, nil, -1, &out); err != nil {
						return nil, err
					}
					return out, nil
				}
				f, err := os.Open(path)
				if err != nil {
					return nil, &api.Error{Code: api.CodeNotFound, Message: err.Error()}
				}
				defer f.Close()
				var progress io.Writer
				if isTerminal(os.Stderr) {
					progress = os.Stderr
				}
				body := &progressReader{r: f, total: fi.Size(), last: time.Now(), w: progress}
				if err := c.Upload(ctx, "/v1/taildrop/send", q, body, fi.Size(), &out); err != nil {
					return nil, err
				}
				body.done()
				return out, nil
			},
			Human: humanChange,
		},
		{
			Noun: "taildrop", Verb: "delete", DryRun: true,
			Summary: "delete a file received over the tailnet",
			Flags:   []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "the received file's name"}},
			Example: "linker taildrop delete --name hello.txt --dry-run",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/taildrop/delete", api.TaildropFileRequest{Name: e.Str("name"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "taildrop", Verb: "cancel", DryRun: true,
			Summary: "stop receiving a file",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "the file being received"},
				{Name: "sender", Kind: KindString, Usage: "the sender's device id, when several send the same name"},
			},
			Example: "linker taildrop cancel --name big.zip --dry-run",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/taildrop/cancel", api.TaildropFileRequest{Name: e.Str("name"), Sender: e.Str("sender"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "gateway", Verb: "on", Summary: "router mode: capture every device on the LAN interfaces (Linux router, daemon as root)", DryRun: true,
			Flags:   []FlagSpec{{Name: "interface", Kind: KindStrings, Usage: "LAN interface to capture; repeatable (default: the profile's, else br-lan)"}},
			Example: "linker gateway on --dry-run",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/gateway", api.GatewaySet{Enabled: true, Interfaces: e.Strs("interface"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "gateway", Verb: "off", Summary: "turn router mode off: LAN devices are no longer captured", DryRun: true,
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/gateway", api.GatewaySet{Enabled: false, DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "stats", Verb: "series", Summary: "data used over time by app, line or device: today by hour, 7 or 30 days by day, largest first with a curve each",
			Flags: []FlagSpec{
				{Name: "by", Kind: KindString, Default: "app", Usage: "app, line or device", Enum: []string{"app", "line", "device"}},
				{Name: "range", Kind: KindString, Default: "7d", Usage: "today, 7d or 30d", Enum: []string{"today", "7d", "30d"}},
				{Name: "top", Kind: KindInt, Default: "10", Usage: "items before the rest are one \"Other\" (1 to 50)"},
			},
			Example: "linker stats series --by device --range today",
			Run: func(ctx context.Context, e *Env) (any, error) {
				q := url.Values{"by": {e.Str("by")}, "range": {e.Str("range")}, "top": {strconv.Itoa(e.Int("top"))}}
				return do[api.UsageSeries](ctx, e, http.MethodGet, "/v1/stats/series?"+q.Encode(), nil)
			},
			Human: humanUsageSeries,
		},
		{
			Noun: "stats", Verb: "show", Summary: "data used per day and month, by app and by line (kept 90 days in stats.json)",
			Aliases: []string{"usage show"},
			Flags:   []FlagSpec{{Name: "days", Kind: KindInt, Default: "7", Usage: "how many recent days (up to 90)"}},
			Example: "linker stats show --days 30",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Usage](ctx, e, http.MethodGet, "/v1/stats?days="+strconv.Itoa(e.Int("days")), nil)
			},
			Human: func(w io.Writer, v any) {
				u := v.(api.Usage)
				top := func(items []api.UsageItem) string {
					var parts []string
					for i, it := range items {
						if i == 3 {
							break
						}
						parts = append(parts, fmt.Sprintf("%s %s", it.Name, bytes(it.Up+it.Down)))
					}
					return strings.Join(parts, ", ")
				}
				for _, d := range u.Days {
					fmt.Fprintf(w, "%s  ↑ %-9s ↓ %-9s apps: %s · lines: %s\n", d.Date, bytes(d.Up), bytes(d.Down), top(d.Apps), top(d.Vias))
				}
				for _, m := range u.Months {
					fmt.Fprintf(w, "%s     ↑ %-9s ↓ %s\n", m.Date, bytes(m.Up), bytes(m.Down))
				}
				if len(u.Days) == 0 {
					fmt.Fprintln(w, "no traffic counted yet")
				}
			},
		},
		{
			Noun: "network", Verb: "show", Summary: "the network this computer is on (gateway, router MAC, Wi-Fi), the network policies and what the matching one sets",
			Run: get[api.Network]("/v1/network"),
			Human: func(w io.Writer, v any) {
				n := v.(api.Network)
				s := n.Network
				switch {
				case !n.Known:
					fmt.Fprintln(w, "network: not read yet")
				case !s.Online():
					fmt.Fprintln(w, "network: offline")
				default:
					gw := "?"
					if s.Gateway.IsValid() {
						gw = s.Gateway.String()
					}
					ssid := s.SSID
					if s.SSIDHidden {
						ssid = "(hidden by the OS: needs Location permission)"
					}
					fmt.Fprintf(w, "network: %s (%s) gateway %s router %s", s.Interface, s.Type, gw, orDash(s.RouterMAC))
					if s.Type == netinfo.TypeWiFi {
						fmt.Fprintf(w, " wifi %s", ssid)
					}
					fmt.Fprintln(w)
				}
				for _, p := range n.Policies {
					mark := " "
					if p.Name == n.Policy {
						mark = "*"
					}
					var does []string
					if p.Mode != "" {
						does = append(does, "mode "+p.Mode)
					}
					for g, m := range p.Select {
						does = append(does, g+" → "+m)
					}
					fmt.Fprintf(w, "%s %-16s %s\n", mark, p.Name, strings.Join(does, ", "))
				}
				if len(n.Policies) == 0 {
					fmt.Fprintln(w, "no network policies: linker netpolicy set --name Home --here --mode direct")
				}
			},
		},
		{
			Noun: "netpolicy", Verb: "set", DryRun: true, Aliases: []string{"network-policy set"},
			Summary: "add or replace a network policy: on matching networks, use this mode and/or these lines (not saved as your own choice; leaving the network restores yours)",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "policy name, e.g. Home"},
				{Name: "here", Kind: KindBool, Usage: "match this network's router (needs no Location permission)"},
				{Name: "router", Kind: KindStrings, Usage: "router (gateway) MAC, e.g. a4:2b:b0:01:02:03"},
				{Name: "gateway", Kind: KindStrings, Usage: "gateway IP, e.g. 192.168.1.1"},
				{Name: "cidr", Kind: KindStrings, Usage: "this computer's address is in this range, e.g. 10.20.0.0/16"},
				{Name: "ssid", Kind: KindStrings, Usage: "Wi-Fi name (* and ? wildcards); macOS 14+ needs Location permission to read it"},
				{Name: "type", Kind: KindStrings, Usage: "wifi, ethernet or other", Enum: []string{"wifi", "ethernet", "other"}},
				{Name: "mode", Kind: KindString, Usage: "rule, global or direct", Enum: modes},
				{Name: "select", Kind: KindStrings, Usage: "Group=Member, e.g. Proxy=hk-03"},
			},
			Example: "linker netpolicy set --name Home --here --mode direct",
			Run: func(ctx context.Context, e *Env) (any, error) {
				pol := profile.NetworkPolicy{Name: e.Str("name"), Mode: e.Str("mode"),
					Match: netinfo.Matcher{Router: e.Strs("router"), SSID: e.Strs("ssid"), Type: e.Strs("type")}}
				for _, g := range e.Strs("gateway") {
					a, err := netip.ParseAddr(g)
					if err != nil {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("gateway %q is not an IP address", g)}
					}
					pol.Match.Gateway = append(pol.Match.Gateway, a)
				}
				for _, c := range e.Strs("cidr") {
					p, err := netip.ParsePrefix(c)
					if err != nil {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("cidr %q is not a range like 10.20.0.0/16", c)}
					}
					pol.Match.CIDR = append(pol.Match.CIDR, p)
				}
				for _, gm := range e.Strs("select") {
					g, m, ok := strings.Cut(gm, "=")
					if !ok || g == "" || m == "" {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("select %q: want Group=Member", gm)}
					}
					if pol.Select == nil {
						pol.Select = map[string]string{}
					}
					pol.Select[g] = m
				}
				return do[api.Change](ctx, e, http.MethodPost, "/v1/network/policies", api.NetworkPolicyRequest{Policy: pol, Here: e.Bool("here"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "netpolicy", Verb: "remove", DryRun: true, Aliases: []string{"network-policy remove"}, Summary: "delete a network policy",
			Flags: []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "policy name"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/network/policies", api.NetworkPolicyRequest{Remove: e.Str("name"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "conn", Verb: "close", Summary: "close one connection (--id) or all (--all)", DryRun: true,
			Aliases: []string{"connection close"},
			Flags: []FlagSpec{
				{Name: "id", Kind: KindString, Usage: "connection id from `linker conn list`"},
				{Name: "all", Kind: KindBool, Usage: "close every connection"},
			},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/connections/close", api.CloseRequest{ID: e.Str("id"), All: e.Bool("all"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "group", Verb: "list", Summary: "list policy groups with their members and current choice",
			Run: get[[]core.GroupState]("/v1/groups"), Human: humanGroups,
		},
		{
			Noun: "group", Verb: "set", DryRun: true,
			Summary: "add a policy group or replace the one with this name: select, url-test (fastest), fallback, load-balance or smart (best recent results); saves a recovery point first",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "group name"},
				{Name: "type", Kind: KindString, Required: true, Usage: "select, url-test, fallback, load-balance or smart", Enum: []string{"select", "url-test", "fallback", "load-balance", "smart"}},
				{Name: "proxies", Kind: KindStrings, Usage: "members: nodes, groups, DIRECT or REJECT (repeat or comma-separate)"},
				{Name: "use", Kind: KindStrings, Usage: "add every node of these subscriptions"},
				{Name: "filter", Kind: KindString, Usage: "with --use: keep only nodes whose name matches this regex"},
				{Name: "include-all", Kind: KindBool, Usage: "add every node"},
				{Name: "country", Kind: KindString, Usage: "add every node that exits in this country (ISO code, as measured)"},
				{Name: "strategy", Kind: KindString, Usage: "load-balance: round-robin (default) or consistent-hashing", Enum: []string{"round-robin", "consistent-hashing"}},
				{Name: "url", Kind: KindString, Usage: "url-test, fallback, load-balance, smart: health check URL"},
				{Name: "interval", Kind: KindString, Usage: "health check interval, e.g. 5m"},
				{Name: "timeout", Kind: KindInt, Usage: "fallback, smart: milliseconds one health check may take (default 5000)"},
			},
			Example: "linker group set --name Balance --type load-balance --proxies hk-01,jp-01 --strategy consistent-hashing",
			Run: func(ctx context.Context, e *Env) (any, error) {
				var members []string
				for _, p := range e.Strs("proxies") {
					for _, m := range strings.Split(p, ",") {
						if m = strings.TrimSpace(m); m != "" {
							members = append(members, m)
						}
					}
				}
				g := profile.Group{Name: e.Str("name"), Type: e.Str("type"), Proxies: members, Use: e.Strs("use"), Filter: e.Str("filter"),
					IncludeAll: e.Bool("include-all"), Country: e.Str("country"), Strategy: e.Str("strategy"), URL: e.Str("url"), Interval: e.Str("interval"), Timeout: e.Int("timeout")}
				return do[api.Change](ctx, e, http.MethodPost, "/v1/groups/set", api.GroupSet{Group: g, DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "group", Verb: "probe", DryRun: true,
			Summary: "for one site, time a TLS handshake through every member of a smart (Auto) group, next to the member Auto uses for it now and why; records nothing",
			Flags: []FlagSpec{
				{Name: "group", Kind: KindString, Required: true, Usage: "a smart group"},
				{Name: "dest", Kind: KindString, Required: true, Usage: "host:port (port 80: an HTTP HEAD answer is timed instead)"},
			},
			Example:  "linker group probe --group Auto --dest example.com:443",
			Examples: []string{"linker group probe --group Auto --dest example.com:443 --dry-run"},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.GroupProbe](ctx, e, http.MethodPost, "/v1/groups/probe", api.GroupProbeRequest{Group: e.Str("group"), Dest: e.Str("dest"), DryRun: dry(e)})
			},
			Human: humanGroupProbe,
		},
		{
			Noun: "group", Verb: "remove", DryRun: true,
			Summary: "remove a policy group; refused, listing them, while other groups, chains, rules or network policies still use it",
			Flags:   []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "group name"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/groups/remove", api.GroupRemove{Name: e.Str("name"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "override", Verb: "list", Summary: "list overrides (your changes to subscription nodes, groups and rules, kept through updates and imports): scope, on/off, warnings",
			Flags: []FlagSpec{{Name: "secrets", Kind: KindBool, Usage: "include the secrets of nodes overrides add, and header values"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				q := ""
				if e.Bool("secrets") {
					q = "?secrets=true"
				}
				return get[api.OverrideList]("/v1/overrides"+q)(ctx, e)
			},
			Human: humanOverrides,
		},
		{
			Noun: "override", Verb: "set", DryRun: true,
			Summary: "add an override, or replace the one with this name; --file takes one override in YAML (name, scope, nodes, groups, rules), the flags build a simple one. Saves a recovery point first; shows what changes",
			Flags: []FlagSpec{
				{Name: "file", Kind: KindString, Usage: "one override in YAML or JSON ('-' for stdin)"},
				{Name: "name", Kind: KindString, Usage: "override name (with the flags below, or to rename what --file has)"},
				{Name: "scope", Kind: KindString, Usage: "all (default) or subscription:<name>"},
				{Name: "rule-prepend", Kind: KindStrings, Usage: "rules before your own (repeatable)"},
				{Name: "rule-append", Kind: KindStrings, Usage: "rules before the final MATCH (repeatable)"},
				{Name: "rule-delete", Kind: KindStrings, Usage: "rules of yours to remove, whole lines (repeatable)"},
				{Name: "node-remove", Kind: KindStrings, Usage: "regular expressions on node names to remove (repeatable)"},
			},
			Example: `linker override set --name Mine --rule-prepend "PROCESS-NAME,Zoom,DIRECT" --dry-run`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				var o profile.Override
				if e.Str("file") != "" {
					text, err := readInput(e, "file", "")
					if err != nil {
						return nil, err
					}
					dec := yaml.NewDecoder(strings.NewReader(text))
					dec.KnownFields(true) // a misspelt key is an error, not an empty override
					if err := dec.Decode(&o); err != nil {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: "override file: " + err.Error(), Suggestion: "give one override: name, scope, nodes, groups, rules"}
					}
				}
				if n := e.Str("name"); n != "" {
					o.Name = n
				}
				if sc := e.Str("scope"); sc != "" {
					o.Scope = sc
				}
				if p, a, d := e.Strs("rule-prepend"), e.Strs("rule-append"), e.Strs("rule-delete"); len(p)+len(a)+len(d) > 0 {
					if o.Rules == nil {
						o.Rules = &profile.OverrideRules{}
					}
					o.Rules.Prepend = append(o.Rules.Prepend, p...)
					o.Rules.Append = append(o.Rules.Append, a...)
					o.Rules.Delete = append(o.Rules.Delete, d...)
				}
				if rm := e.Strs("node-remove"); len(rm) > 0 {
					if o.Nodes == nil {
						o.Nodes = &profile.OverrideNodes{}
					}
					o.Nodes.Remove = append(o.Nodes.Remove, rm...)
				}
				if o.Name == "" {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "give the override a name", Suggestion: "--name, or name: in --file"}
				}
				return do[api.OverrideChange](ctx, e, http.MethodPost, "/v1/overrides/set", api.OverrideSet{Override: o, DryRun: dry(e)})
			},
			Human: humanOverrideChange,
		},
		{
			Noun: "override", Verb: "enable", DryRun: true, Summary: "switch an override on",
			Flags: []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "override name"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.OverrideChange](ctx, e, http.MethodPost, "/v1/overrides/enable", api.OverrideEnable{Name: e.Str("name"), Enabled: true, DryRun: dry(e)})
			},
			Human: humanOverrideChange,
		},
		{
			Noun: "override", Verb: "disable", DryRun: true, Summary: "switch an override off (it is kept)",
			Flags: []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "override name"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.OverrideChange](ctx, e, http.MethodPost, "/v1/overrides/enable", api.OverrideEnable{Name: e.Str("name"), DryRun: dry(e)})
			},
			Human: humanOverrideChange,
		},
		{
			Noun: "override", Verb: "remove", DryRun: true, Summary: "remove an override",
			Flags: []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "override name"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.OverrideChange](ctx, e, http.MethodPost, "/v1/overrides/remove", api.OverrideName{Name: e.Str("name"), DryRun: dry(e)})
			},
			Human: humanOverrideChange,
		},
		{
			Noun: "override", Verb: "move", DryRun: true, Summary: "put an override at another position (overrides apply in order, the first first)",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "override name"},
				{Name: "to", Kind: KindInt, Required: true, Usage: "new position, 0 for first"},
			},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.OverrideChange](ctx, e, http.MethodPost, "/v1/overrides/move", api.OverrideMove{Name: e.Str("name"), To: e.Int("to"), DryRun: dry(e)})
			},
			Human: humanOverrideChange,
		},
		{
			Noun: "override", Verb: "import-cvr", DryRun: true,
			Summary: "turn a Clash Verge Rev override file (rules, proxies or proxy-groups sequence file, or a Merge file) into one override; lists what it skips and why. Saves a recovery point first; preview with --dry-run",
			Flags: []FlagSpec{
				{Name: "file", Kind: KindString, Required: true, Usage: "the CVR file ('-' for stdin)"},
				{Name: "kind", Kind: KindString, Usage: "rules, proxies, groups or merge (default: told from the file)"},
				{Name: "name", Kind: KindString, Usage: "override name (default: the file name; an override with this name is replaced)"},
				{Name: "scope", Kind: KindString, Usage: "all (default) or subscription:<name>"},
			},
			Example: `linker override import-cvr --file Rules.yaml --kind rules --dry-run`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				text, err := readInput(e, "file", "")
				if err != nil {
					return nil, err
				}
				name := e.Str("name")
				if f := e.Str("file"); name == "" && f != "-" {
					name = strings.TrimSuffix(filepath.Base(f), filepath.Ext(f))
					for len(name) > 64 { // names are at most 64 bytes; cut at a character
						_, size := utf8.DecodeLastRuneInString(name)
						name = name[:len(name)-size]
					}
				}
				return do[api.OverrideCVRResult](ctx, e, http.MethodPost, "/v1/overrides/import-cvr", api.OverrideImportCVR{YAML: text, Kind: e.Str("kind"), Name: name, Scope: e.Str("scope"), DryRun: dry(e)})
			},
			Human: func(w io.Writer, v any) {
				r := v.(api.OverrideCVRResult)
				humanOverrideChange(w, r.OverrideChange)
				for _, rs := range r.RuleSets {
					fmt.Fprintf(w, "  + rule list %s\n", rs.Name)
				}
				for _, sk := range r.Skipped {
					fmt.Fprintf(w, "  skipped %s: %s\n", sk.Item, sk.Reason)
				}
			},
		},
		{
			Noun: "group", Verb: "select", Summary: "pick the member a select group uses (live, persisted)", DryRun: true,
			Flags: []FlagSpec{
				{Name: "group", Kind: KindString, Required: true, Usage: "group name"},
				{Name: "member", Kind: KindString, Required: true, Usage: "node, group or DIRECT"},
			},
			Example: `linker group select --group Proxy --member "HK 01"`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/groups/select", api.SelectRequest{Group: e.Str("group"), Member: e.Str("member"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "sub", Verb: "list", Summary: "list subscriptions: nodes, data used and left, expiry, last update and errors (URLs masked)", Aliases: []string{"subscription list"},
			Run: get[[]api.SubscriptionInfo]("/v1/subscriptions"),
			Human: func(w io.Writer, v any) {
				for _, s := range v.([]api.SubscriptionInfo) {
					line := fmt.Sprintf("%-16s %4d nodes", s.Name, s.Nodes)
					if u := s.Usage; u != nil {
						if u.Total > 0 {
							line += fmt.Sprintf(" · %s of %s used", bytes(u.Used), bytes(u.Total))
						}
						if u.DaysLeft != nil {
							line += fmt.Sprintf(" · expires %s (%d days)", u.Expire[:10], *u.DaysLeft)
						}
						if u.Alert != "" {
							line += " · " + strings.ToUpper(u.Alert)
						}
					}
					if s.Interval == "" {
						line += " · manual"
					} else {
						line += " · every " + strings.TrimSuffix(strings.TrimSuffix(s.Interval, "0s"), "0m")
					}
					if s.LastError != "" {
						line += fmt.Sprintf(" · failing (%d in a row): %s", s.Failures, s.LastError)
					}
					fmt.Fprintln(w, line)
				}
			},
		},
		{
			Noun: "sub", Verb: "set", DryRun: true, Aliases: []string{"subscription set"},
			Summary: "change a subscription: update interval, filter/exclude regexes, renames and flags; nodes renamed keep their place in groups, rules and selections",
			Flags:   subEditFlags(),
			Example: `linker sub set --name airport --exclude "剩余|到期" --rename "^【.*?】=>" --flag`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				req, err := subEdit(e)
				if err != nil {
					return nil, err
				}
				req.DryRun = dry(e)
				return do[api.Change](ctx, e, http.MethodPost, "/v1/subscriptions/set", req)
			},
			Human: humanChange,
		},
		{
			Noun: "sub", Verb: "preview", Aliases: []string{"subscription preview"},
			Summary: "show how a change to filter, exclude, renames or flags would name and filter the cached nodes, without saving",
			Flags:   subEditFlags(),
			Example: `linker sub preview --name airport --filter "港|日本"`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				req, err := subEdit(e)
				if err != nil {
					return nil, err
				}
				return do[api.SubscriptionPreview](ctx, e, http.MethodPost, "/v1/subscriptions/preview", req)
			},
			Human: func(w io.Writer, v any) {
				p := v.(api.SubscriptionPreview)
				for _, n := range p.Nodes {
					mark := "+"
					if !n.Kept {
						mark = "-"
					}
					if n.Name != n.Original {
						fmt.Fprintf(w, "%s %s  ←  %s\n", mark, n.Name, n.Original)
					} else {
						fmt.Fprintf(w, "%s %s\n", mark, n.Name)
					}
				}
				fmt.Fprintf(w, "%d of %d kept, %d renamed\n", p.Kept, p.Total, p.Renamed)
				for _, f := range p.Follow {
					fmt.Fprintf(w, "follows the rename: %s → %s (%s)\n", f.Name, f.NewName, strings.Join(f.Where, "; "))
				}
				for _, l := range p.Lost {
					fmt.Fprintf(w, "dropped but used: %s (%s)\n", l.Name, strings.Join(l.Where, "; "))
				}
			},
		},
		{
			Noun: "sub", Verb: "add", Summary: "add a subscription (fetched right away unless --no-update)", DryRun: true,
			Aliases: []string{"subscription add"},
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "subscription name"},
				{Name: "url", Kind: KindString, Usage: "subscription URL (base64 links or Clash YAML); - reads it from stdin; required unless --url-file"},
				urlFlags[0],
				{Name: "filter", Kind: KindString, Usage: "keep nodes whose name matches this regex"},
				{Name: "interval", Kind: KindString, Usage: "auto-update interval, e.g. 12h (default: the provider's suggestion, else 24h; 0 for manual)"},
				{Name: "group", Kind: KindString, Usage: "add its nodes to this group (created as select)"},
				{Name: "no-update", Kind: KindBool, Usage: "do not fetch now"},
			},
			Example: `printf '%s\n' "$SUB_URL" | linker sub add --name airport --url - --group Proxy`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				u, err := urlInput(e, true)
				if err != nil {
					return nil, err
				}
				req := api.SubscriptionAdd{
					Subscription: profile.Subscription{Name: e.Str("name"), URL: u, Filter: e.Str("filter"), Interval: e.Str("interval")},
					Group:        e.Str("group"), Update: !e.Bool("no-update"), DryRun: dry(e),
				}
				return do[api.Change](ctx, e, http.MethodPost, "/v1/subscriptions/add", req)
			},
			Human: humanChange,
		},
		{
			Noun: "sub", Verb: "update", Summary: "fetch subscriptions now (all when no --name)", Aliases: []string{"subscription update"},
			Flags: []FlagSpec{{Name: "name", Kind: KindStrings, Usage: "subscription name"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[[]api.SubscriptionUpdateResult](ctx, e, http.MethodPost, "/v1/subscriptions/update", api.NamesRequest{Names: e.Strs("name")})
			},
		},
		{
			Noun: "sub", Verb: "use", DryRun: true, Aliases: []string{"subscription use"},
			Summary: "choose which sources the main group and its automatic group pick lines from: alone, use only this source (manual: the lines added by hand; all: every source); with --on or --off, turn just this source on or off and keep the others",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "subscription name, manual or all"},
				{Name: "on", Kind: KindBool, Usage: "put this source's lines back in use; the other sources stay as they are"},
				{Name: "off", Kind: KindBool, Usage: "leave this source's lines out; the other sources stay as they are (the last source in use cannot be turned off)"},
			},
			Example: "linker sub use --name tapnow --off",
			Run: func(ctx context.Context, e *Env) (any, error) {
				src := e.Str("name")
				switch src {
				case "all":
					src = ""
				case "manual":
					src = "profile"
				default:
					src = "subscription:" + src
				}
				req := api.LinesFromRequest{Source: src, DryRun: dry(e)}
				if on, off := e.Bool("on"), e.Bool("off"); on || off {
					if (on && off) || src == "" {
						return nil, &api.Error{Code: api.CodeBadRequest, Message: "--on and --off take one source and not both", Suggestion: "linker sub use --name <subscription> --off"}
					}
					req.Enabled = &on
				}
				return do[api.Change](ctx, e, http.MethodPost, "/v1/lines/from", req)
			},
			Human: humanChange,
		},
		{
			Noun: "sub", Verb: "remove", Summary: "remove subscriptions", DryRun: true, Aliases: []string{"subscription remove"},
			Flags: []FlagSpec{{Name: "name", Kind: KindStrings, Required: true, Usage: "subscription name"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/subscriptions/remove", api.NamesRequest{Names: e.Strs("name"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "update", Verb: "check",
			Summary: "is a newer Linker released? (Linker also checks by itself every few hours)",
			Flags:   []FlagSpec{{Name: "force", Kind: KindBool, Usage: "ask GitHub now instead of using the last answer"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				path := "/v1/update"
				if e.Bool("force") {
					path += "?force=1"
				}
				return get[api.UpdateInfo](path)(ctx, e)
			},
			Human: func(w io.Writer, v any) {
				u := v.(api.UpdateInfo)
				switch {
				case u.Disabled != "":
					fmt.Fprintf(w, "Linker %s does not update itself: %s\n", u.Current, u.Disabled)
				case u.Error != "":
					fmt.Fprintf(w, "could not check: %s\n", u.Error)
				case u.Downloading && u.Progress != nil && u.Progress.Total > 0:
					fmt.Fprintf(w, "downloading Linker %s: %d%%\n", u.Latest, u.Progress.Done*100/u.Progress.Total)
				case u.Downloading:
					fmt.Fprintf(w, "downloading Linker %s\n", u.Latest)
				case u.Newer && u.Downloaded:
					fmt.Fprintf(w, "Linker %s is downloaded; `linker update install` installs it and restarts (this is %s)\n", u.Latest, u.Current)
				case u.Newer:
					fmt.Fprintf(w, "Linker %s is out (this is %s): %s\n", u.Latest, u.Current, u.URL)
					if u.DownloadError != "" {
						fmt.Fprintf(w, "the last download failed: %s\n", u.DownloadError)
					}
				default:
					fmt.Fprintf(w, "Linker %s is up to date (latest %s)\n", u.Current, u.Latest)
				}
			},
		},
		{
			Noun: "update", Verb: "download",
			Summary: "download and verify the latest release without installing it (the app installs it on its next update install or restart)",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.UpdateInfo](ctx, e, http.MethodPost, "/v1/update/download", struct{}{})
			},
		},
		{
			Noun: "update", Verb: "install",
			Summary: "download the latest release, verify it, and let the app install it and restart (desktop app only)",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.UpdateInfo](ctx, e, http.MethodPost, "/v1/update/install", struct{}{})
			},
		},
		{
			Noun: "update", Verb: "cancel",
			Summary: "stop the update download under way (its partial file is removed)",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.UpdateInfo](ctx, e, http.MethodPost, "/v1/update/cancel", struct{}{})
			},
		},
		{
			Noun: "tun", Verb: "on", DryRun: true,
			Summary: "enhanced mode on: a virtual network interface takes every app's traffic, including apps that ignore the system proxy (installs the Linker Helper first if needed)",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/tun", api.TUNRequest{Enabled: true, DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "tun", Verb: "off", DryRun: true,
			Summary: "enhanced mode off: back to the system proxy only",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/tun", api.TUNRequest{Enabled: false, DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "site", Verb: "list",
			Summary: "how kinds of sites (AI, streaming, ...), your own sites, rule lists and everything else are routed",
			Run:     get[api.Sites]("/v1/sites"),
			Human: func(w io.Writer, v any) {
				x := v.(api.Sites)
				route := func(r api.SiteRoute) string {
					if r.Policy != "" && r.Route != r.Policy {
						return r.Route + " (" + r.Policy + ")"
					}
					return r.Route
				}
				fmt.Fprintln(w, "categories:")
				for _, c := range x.Categories {
					fmt.Fprintf(w, "  %-10s %s\n", c.ID, route(c.SiteRoute))
				}
				if len(x.Sites) > 0 {
					fmt.Fprintln(w, "sites:")
					for _, st := range x.Sites {
						fmt.Fprintf(w, "  %-28s %s\n", st.Domain, route(st.SiteRoute))
					}
				}
				if len(x.Lists) > 0 {
					fmt.Fprintln(w, "rule lists:")
					for _, l := range x.Lists {
						state := fmt.Sprintf("%d rules", l.Rules)
						if l.Error != "" {
							state = "error: " + l.Error
						} else if l.UpdatedAt.IsZero() {
							state = "not downloaded yet"
						}
						fmt.Fprintf(w, "  %-20s %-22s %s\n", l.Name, route(l.SiteRoute), state)
					}
				}
				fmt.Fprintf(w, "everything else: %s\n", route(x.Final))
			},
		},
		{
			Noun: "site", Verb: "route", DryRun: true,
			Summary: "set how a category, a site, a rule list or everything else goes (one of --category, --domain, --list, --final)",
			Flags: []FlagSpec{
				{Name: "category", Kind: KindString, Usage: "ai, google, streaming, social, telegram, github, microsoft, apple, games, ads or cn", Enum: siteCategories()},
				{Name: "domain", Kind: KindString, Usage: "a site such as openai.com (its subdomains too), or a pasted URL"},
				{Name: "exact", Kind: KindBool, Usage: "with --domain: only this exact name, not subdomains"},
				{Name: "list", Kind: KindString, Usage: "a rule list name from `linker site list`"},
				{Name: "final", Kind: KindBool, Usage: "everything no other rule matches"},
				{Name: "via", Kind: KindString, Required: true, Usage: "proxy (the current line), auto, a country code such as US, node:<name>, direct, reject, or off (remove the rule)"},
				{Name: "for", Kind: KindString, Usage: "temporary: for how long (30m, 2h, 1d); undone by itself, without changing your rules"},
				{Name: "until", Kind: KindString, Usage: "temporary: until this time (RFC 3339, e.g. 2026-12-01T23:59:00+08:00)"},
			},
			Example: "linker site route --category ai --via US",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/sites/route", api.SiteRouteRequest{
					Category: e.Str("category"), Domain: e.Str("domain"), Exact: e.Bool("exact"), List: e.Str("list"),
					Final: e.Bool("final"), Via: e.Str("via"), DryRun: dry(e), Temporary: api.Temporary{For: e.Str("for"), Until: e.Str("until")}})
			},
			Human: humanChange,
		},
		{
			Noun: "rulelist", Verb: "add", DryRun: true,
			Summary: "subscribe to a rule list (Surge RULE-SET or DOMAIN-SET list, Clash rule-provider, sing-box rule set); it updates daily",
			Flags: []FlagSpec{
				{Name: "url", Kind: KindString, Usage: "the list's address; - reads it from stdin; required unless --url-file"},
				urlFlags[0],
				{Name: "name", Kind: KindString, Usage: "default: taken from the address"},
				{Name: "via", Kind: KindString, Default: "proxy", Usage: "where matches go: proxy, auto, a country code, node:<name>, direct or reject"},
				{Name: "interval", Kind: KindString, Usage: "how often to update, e.g. 12h (default 24h)"},
			},
			Example: "linker rulelist add --url https://example.com/OpenAI.list --via US",
			Run: func(ctx context.Context, e *Env) (any, error) {
				u, err := urlInput(e, true)
				if err != nil {
					return nil, err
				}
				return do[api.Change](ctx, e, http.MethodPost, "/v1/rulelists", api.RuleListAdd{
					URL: u, Name: e.Str("name"), Via: e.Str("via"), Interval: e.Str("interval"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "ruleset", Verb: "list", Summary: "rule sets and GeoIP/GeoSite data Linker downloads: source, last update, size, last error",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return get[api.RuleSetList]("/v1/rulesets")(ctx, e)
			},
			Human: humanRuleSets,
		},
		{
			Noun: "ruleset", Verb: "update", DryRun: true,
			Summary: "download rule sets and GeoIP/GeoSite data now (all when no --name); a failed download keeps the copy from before",
			Flags:   []FlagSpec{{Name: "name", Kind: KindStrings, Usage: "a name from `linker ruleset list`: a rule list, AS<number>, geoip-<country> or geosite-<category>"}},
			Example: "linker ruleset update --name geoip-cn --dry-run",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.RuleSetUpdateResult](ctx, e, http.MethodPost, "/v1/rulesets/update", api.RuleSetUpdate{Names: e.Strs("name"), DryRun: dry(e)})
			},
			Human: humanRuleSetUpdate,
		},
		{
			Noun: "rulelist", Verb: "update", Summary: "download rule lists now (all when no --name)",
			Flags: []FlagSpec{{Name: "name", Kind: KindStrings, Usage: "rule list name"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[[]api.RuleListUpdateResult](ctx, e, http.MethodPost, "/v1/rulelists/update", api.NamesRequest{Names: e.Strs("name")})
			},
		},
		{
			Noun: "rulelist", Verb: "remove", Summary: "remove rule lists and their rules", DryRun: true,
			Flags: []FlagSpec{{Name: "name", Kind: KindStrings, Required: true, Usage: "rule list name"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/rulelists/remove", api.NamesRequest{Names: e.Strs("name"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "rule", Verb: "list", Summary: "list rules in match order", Run: get[api.RuleList]("/v1/rules"), Human: humanRules,
		},
		{
			Noun: "rule", Verb: "types", Summary: "list rule types, and the policies and rule sets rules can name",
			Run: get[api.RuleTypes]("/v1/rules/types"), Human: humanRuleTypes,
		},
		{
			Noun: "rule", Verb: "check", Summary: "check a rule's syntax, policy and rule sets without saving it",
			Flags: []FlagSpec{
				{Name: "rule", Kind: KindString, Required: true, Usage: "rule text, e.g. DOMAIN-SUFFIX,openai.com,Proxy"},
				{Name: "index", Kind: KindInt, Default: "-1", Usage: "check it as a replacement for this rule"},
			},
			Example: `linker rule check --rule "AND,((DOMAIN-SUFFIX,example.com),(NETWORK,udp)),REJECT"`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				req := api.RuleCheck{Rule: e.Str("rule")}
				if i := e.Int("index"); i >= 0 {
					req.Index = &i
				}
				v, err := do[api.RuleCheckResult](ctx, e, http.MethodPost, "/v1/rules/check", req)
				if err != nil {
					return nil, err
				}
				if res := v.(api.RuleCheckResult); !res.OK {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: res.Error, Suggestion: res.Suggestion}
				}
				return v, nil
			},
			Human: func(w io.Writer, v any) { fmt.Fprintf(w, "ok  %s\n", v.(api.RuleCheckResult).Rule.Line) },
		},
		{
			Noun: "rule", Verb: "set", Summary: "replace the rule at an index (the final MATCH rule can change its policy)", DryRun: true,
			Flags: []FlagSpec{
				{Name: "index", Kind: KindInt, Default: "-1", Usage: "rule index from `linker rule list`"},
				{Name: "rule", Kind: KindString, Required: true, Usage: "new rule text"},
			},
			Example: `linker rule set --index 3 --rule "DOMAIN-SUFFIX,openai.com,US"`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				i := e.Int("index")
				if i < 0 {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "pass --index", Suggestion: "`linker rule list` shows indexes"}
				}
				return do[api.Change](ctx, e, http.MethodPost, "/v1/rules/update", api.RuleUpdate{Index: i, Rule: e.Str("rule"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "rule", Verb: "add", Summary: "append before MATCH, or update the same condition in place; move explicitly to reorder", DryRun: true,
			Flags: []FlagSpec{
				{Name: "rule", Kind: KindString, Required: true, Usage: "TYPE,VALUE,POLICY e.g. PROCESS-NAME,Cursor,US"},
				{Name: "position", Kind: KindInt, Default: "-1", Usage: "new condition insertion index; default -1 = before MATCH; existing conditions keep their place"},
				{Name: "ttl", Kind: KindString, Usage: "temporary: for how long (30m, 2h, 1d); goes before your rules and is undone by itself"},
				{Name: "until", Kind: KindString, Usage: "temporary: until this time (RFC 3339)"},
			},
			Example: `linker rule add --rule "DOMAIN-SUFFIX,anthropic.com,US" --ttl 2h`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/rules/add", api.RuleAdd{Rule: e.Str("rule"), Position: e.Int("position"), DryRun: dry(e),
					Temporary: api.Temporary{For: e.Str("ttl"), Until: e.Str("until")}})
			},
			Human: humanChange,
		},
		{
			Noun: "rule", Verb: "move", Summary: "reorder rules: earlier rules win", DryRun: true,
			Flags: []FlagSpec{
				{Name: "from", Kind: KindInt, Default: "-1", Usage: "current index (from `linker rule list`)"},
				{Name: "to", Kind: KindInt, Default: "-1", Usage: "new index"},
			},
			Example: "linker rule move --from 5 --to 0",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/rules/move", api.RuleMove{From: e.Int("from"), To: e.Int("to"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "rule", Verb: "preview", Summary: "preview a rule edit and known shadowing without writing configuration",
			Flags: []FlagSpec{
				{Name: "kind", Kind: KindString, Default: "add", Enum: []string{"add", "update", "move", "remove", "category"}, Usage: "draft operation"},
				{Name: "rule", Kind: KindString, Usage: "rule text for add or update"},
				{Name: "index", Kind: KindInt, Default: "-1", Usage: "profile rule index for update or remove"},
				{Name: "from", Kind: KindInt, Default: "-1", Usage: "move from this profile rule index"},
				{Name: "to", Kind: KindInt, Default: "-1", Usage: "move to this profile rule index"},
				{Name: "position", Kind: KindInt, Default: "-1", Usage: "new condition insertion index; default before MATCH"},
				{Name: "before-rule", Kind: KindString, Usage: "insert a new condition before this stable rule condition"},
				{Name: "category", Kind: KindString, Usage: "category preset ID from rule types"},
				{Name: "policy", Kind: KindString, Usage: "category policy: DIRECT, REJECT, an existing group or node; off removes it"},
			},
			Example: `linker rule preview --rule "DOMAIN-SUFFIX,example.com,Proxy"`, Run: previewRuleEdit, Human: humanRuleEditPreview,
		},
		{
			Noun: "rule", Verb: "apply", Summary: "apply a reviewed rule preview with a recovery point; reject stale choices", DryRun: true,
			Flags: []FlagSpec{{Name: "preview-id", Kind: KindString, Required: true, Usage: "ID from rule preview"}},
			Run:   applyRuleEdit, Human: humanRuleEditResult,
		},
		{
			Noun: "rule", Verb: "remove", Summary: "remove a rule by its text or index", DryRun: true,
			Flags: []FlagSpec{
				{Name: "rule", Kind: KindString, Usage: "exact rule text"},
				{Name: "index", Kind: KindInt, Default: "-1", Usage: "rule index from `linker rule list`"},
			},
			Run: func(ctx context.Context, e *Env) (any, error) {
				req := api.RuleRemove{Rule: e.Str("rule"), DryRun: dry(e)}
				if i := e.Int("index"); i >= 0 {
					req.Index = &i
				} else if req.Rule == "" {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "pass --rule or --index"}
				}
				return do[api.Change](ctx, e, http.MethodPost, "/v1/rules/remove", req)
			},
			Human: humanChange,
		},
		{
			Noun: "route", Verb: "explain", Summary: "show which rule, group and node a request would use, and why",
			Flags: []FlagSpec{
				{Name: "host", Kind: KindString, Required: true, Usage: "domain or IP"},
				{Name: "port", Kind: KindInt, Usage: "destination port"},
				{Name: "src-port", Kind: KindInt, Usage: "client source port"},
				{Name: "protocol", Kind: KindString, Usage: "sniffed HTTP, HTTPS (TLS) or QUIC"},
				{Name: "network", Kind: KindString, Usage: "tcp or udp", Enum: []string{"tcp", "udp"}},
				{Name: "process", Kind: KindString, Usage: "process name or path"},
				{Name: "user", Kind: KindString, Usage: "browser-profile proxy username"},
				{Name: "ip", Kind: KindStrings, Usage: "resolved IP of host (instead of --resolve)"},
				{Name: "resolve", Kind: KindBool, Usage: "resolve host for IP rules (use the running DNS policy when named resolvers are configured)"},
				{Name: "verbose", Kind: KindBool, Usage: "show every rule checked"},
			},
			Example: "linker route explain --host api.openai.com --process Cursor",
			Run: func(ctx context.Context, e *Env) (any, error) {
				req := api.ExplainRequest{
					Request: route.Request{Host: e.Str("host"), Port: e.Int("port"), Network: e.Str("network"),
						Process: e.Str("process"), User: e.Str("user"), IPs: e.Strs("ip"), SrcPort: e.Int("src-port"), Protocol: e.Str("protocol")},
					Resolve: e.Bool("resolve"), Verbose: e.Bool("verbose"),
				}
				return do[route.Explanation](ctx, e, http.MethodPost, "/v1/route/explain", req)
			},
			Human: humanExplain,
		},
		{
			Noun: "dns", Verb: "show", Summary: "DNS settings: direct, remote and named resolvers, hosts, domain policies",
			Run: func(ctx context.Context, e *Env) (any, error) {
				var cur api.Settings
				if err := call(ctx, e, http.MethodGet, "/v1/settings", nil, &cur); err != nil {
					return nil, err
				}
				return dnsView{Direct: cur.DNSDirect, Remote: cur.DNSRemote, Hosts: cur.DNSHosts, Servers: cur.DNSServers, Policy: cur.DNSPolicy}, nil
			},
			Human: humanDNS,
		},
		{
			Noun: "dns", Verb: "host-set", Summary: "map a name (or *.domain, +.domain) to IP addresses or to another domain", DryRun: true,
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "router.lan, *.dev.test (subdomains) or +.example.com (domain and subdomains)"},
				{Name: "value", Kind: KindStrings, Required: true, Usage: "IP address (repeatable) or one domain"},
			},
			Example: "linker dns host-set --name router.lan --value 192.168.1.1",
			Run: func(ctx context.Context, e *Env) (any, error) {
				// One entry, changed by the daemon: concurrent edits do not
				// undo each other.
				return do[api.Change](ctx, e, http.MethodPost, "/v1/dns/hosts/set", api.DNSHostSet{Name: e.Str("name"), Addresses: profile.HostValue(e.Strs("value")), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "dns", Verb: "host-remove", Summary: "remove a hosts mapping", DryRun: true,
			Flags:   []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "the name as listed by `dns show`"}},
			Example: "linker dns host-remove --name router.lan",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/dns/hosts/remove", api.DNSHostRemove{Name: e.Str("name"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "dns", Verb: "resolver-set", Summary: "add or update a named DNS resolver with its own outbound", DryRun: true,
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "unique resolver name"},
				{Name: "url", Kind: KindString, Required: true, Usage: "DNS URL with an IP literal, e.g. https://1.1.1.1/dns-query"},
				{Name: "via", Kind: KindString, Required: true, Usage: "node, group, DIRECT or REJECT"},
			},
			Example: "linker dns resolver-set --name claude-doh --url https://1.1.1.1/dns-query --via Claude",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return editDNSResolvers(ctx, e, func(servers []profile.DNSServer) ([]profile.DNSServer, error) {
					s := profile.DNSServer{Name: strings.TrimSpace(e.Str("name")), URL: e.Str("url"), Via: e.Str("via")}
					for i, old := range servers {
						if old.Name == s.Name {
							servers[i] = s
							return servers, nil
						}
					}
					return append(servers, s), nil
				})
			},
			Human: humanChange,
		},
		{
			Noun: "dns", Verb: "resolver-remove", Summary: "remove a named DNS resolver that no policy uses", DryRun: true,
			Flags:   []FlagSpec{{Name: "name", Kind: KindString, Required: true, Usage: "the resolver name from `dns show`"}},
			Example: "linker dns resolver-remove --name claude-doh",
			Run: func(ctx context.Context, e *Env) (any, error) {
				name := strings.TrimSpace(e.Str("name")) // as resolver-set stores it
				return editDNSResolvers(ctx, e, func(servers []profile.DNSServer) ([]profile.DNSServer, error) {
					for i, s := range servers {
						if s.Name == name {
							return slices.Delete(servers, i, i+1), nil
						}
					}
					return nil, &api.Error{Code: api.CodeNotFound, Message: fmt.Sprintf("no DNS resolver %q", name), Suggestion: "run `linker dns show`"}
				})
			},
			Human: humanChange,
		},
		{
			Noun: "dns", Verb: "policy-add", Summary: "send queries for a domain suffix, RULE-SET:<name> or GEOSITE:<category> to a DNS server", DryRun: true,
			Flags: []FlagSpec{
				{Name: "match", Kind: KindString, Required: true, Usage: "corp.example.com, RULE-SET:<name> or GEOSITE:<category>"},
				{Name: "server", Kind: KindString, Usage: "address, system, direct or remote (instead of --resolver)"},
				{Name: "resolver", Kind: KindString, Usage: "named DNS resolver (instead of --server)"},
			},
			Example: "linker dns policy-add --match corp.example.com --server 10.0.0.53",
			Run: func(ctx context.Context, e *Env) (any, error) {
				if (e.Str("server") == "") == (e.Str("resolver") == "") {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "use exactly one of --server or --resolver"}
				}
				return editDNSPolicies(ctx, e, e.Str("resolver") != "", func(s *api.Settings) error {
					pol := profile.DNSPolicy{Match: profile.NormalizeDNSMatch(e.Str("match")), Server: e.Str("server"), Resolver: e.Str("resolver")}
					for i, p := range s.DNSPolicy {
						if p.Match == pol.Match {
							s.DNSPolicy[i] = pol // replace in place, keeping the order
							return nil
						}
					}
					s.DNSPolicy = append(s.DNSPolicy, pol)
					return nil
				})
			},
			Human: humanChange,
		},
		{
			Noun: "dns", Verb: "policy-remove", Summary: "remove a per-domain DNS server", DryRun: true,
			Flags:   []FlagSpec{{Name: "match", Kind: KindString, Required: true, Usage: "the match as listed by `dns show`"}},
			Example: "linker dns policy-remove --match corp.example.com",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return editDNSPolicies(ctx, e, false, func(s *api.Settings) error {
					m := profile.NormalizeDNSMatch(e.Str("match"))
					for i, p := range s.DNSPolicy {
						if p.Match == m {
							s.DNSPolicy = append(s.DNSPolicy[:i:i], s.DNSPolicy[i+1:]...)
							return nil
						}
					}
					return &api.Error{Code: api.CodeNotFound, Message: fmt.Sprintf("no dns policy for %q", m), Suggestion: "run `linker dns show`"}
				})
			},
			Human: humanChange,
		},
		{
			Noun: "dns", Verb: "query", Summary: "show which DNS server answers a name, what it answers and whether it is a fake IP",
			Flags: []FlagSpec{
				{Name: "name", Kind: KindString, Required: true, Usage: "domain to look up"},
				{Name: "type", Kind: KindString, Default: "A", Usage: "query type: A, AAAA, ..."},
			},
			Example: "linker dns query --name router.lan",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.DNSQueryResult](ctx, e, http.MethodPost, "/v1/dns/query", api.DNSQuery{Name: e.Str("name"), Type: e.Str("type")})
			},
			Human: humanDNSQuery,
		},
		{
			Noun: "profile", Verb: "backup", Summary: "export a configuration file (0600), without credentials or URLs unless explicitly included", DryRun: true,
			Flags: []FlagSpec{{Name: "file", Kind: KindString, Usage: "new export path (default: timestamped filename); never stdout"}, {Name: "include-secrets", Kind: KindBool, Usage: "include credentials and URLs in an unencrypted sensitive file"}, {Name: "backup", Kind: KindString, Usage: "export a stored recovery point instead of current config"}},
			Run:   exportProfileBackup,
			Human: func(w io.Writer, v any) {
				r := v.(map[string]any)
				fmt.Fprintf(w, "backup file: %s (includes_secrets=%v, dry_run=%v)\n", r["file"], r["includes_secrets"], r["dry_run"])
				if warn, ok := r["warning"]; ok {
					fmt.Fprintln(w, warn)
				}
			},
		},
		{
			Noun: "profile", Verb: "list-backups", Aliases: []string{"profile backups"}, Summary: "list the last ten local full recovery points; no credential contents",
			Run: get[api.BackupList]("/v1/profile/backups"),
			Human: func(w io.Writer, v any) {
				for _, b := range v.(api.BackupList).Backups {
					fmt.Fprintf(w, "%s  %s  %s\n", b.ID, b.CreatedAt.Local().Format(time.RFC3339), b.Reason)
				}
			},
		},
		{
			Noun: "profile", Verb: "checkpoint", Summary: "save a recovery point of the configuration now, before a change you may want to undo (Linker keeps the latest ten)",
			Flags:   []FlagSpec{{Name: "reason", Kind: KindString, Usage: "why, shown in profile list-backups"}},
			Example: `linker profile checkpoint --reason "before routing ChatGPT through US"`,
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[backup.Info](ctx, e, http.MethodPost, "/v1/profile/checkpoint", api.Checkpoint{Reason: e.Str("reason")})
			},
		},
		{
			Noun: "profile", Verb: "restore", Summary: "preview a file or recovery point; apply only a previously reviewed preview", DryRun: true,
			Flags: []FlagSpec{{Name: "file", Kind: KindString, Usage: "backup file to preview"}, {Name: "backup", Kind: KindString, Usage: "local recovery-point ID to preview"}, {Name: "apply", Kind: KindBool, Usage: "apply the reviewed preview, saving a full recovery point first"}, {Name: "preview", Kind: KindString, Usage: "preview ID from the first restore call; expires after ten minutes"}, {Name: "expect-revision", Kind: KindString, Usage: "with --backup: refuse unless the profile is still at this revision (undoing one change without undoing later ones)"}, {Name: "expect-base", Kind: KindString, Usage: "also require unchanged group choices and modules (undo_base from rule apply)"}},
			Run:   restoreProfileBackup, Human: humanRestoreBackup,
		},
		{
			Noun: "profile", Verb: "get", Aliases: []string{"profile show"}, Summary: "print the profile YAML and its revision (secrets hidden unless --secrets)",
			Flags: []FlagSpec{{Name: "secrets", Kind: KindBool, Usage: "include node passwords, UUIDs, keys and subscription URLs"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				path := "/v1/profile"
				if e.Bool("secrets") {
					path += "?secrets=true"
				}
				return do[api.Profile](ctx, e, http.MethodGet, path, nil)
			},
			Human: func(w io.Writer, v any) {
				p := v.(api.Profile)
				fmt.Fprintf(w, "# revision %s\n", p.Revision)
				if p.SecretsHidden {
					fmt.Fprintln(w, "# secrets are hidden (***); profile put keeps the saved ones. --secrets shows them")
				}
				fmt.Fprint(w, p.YAML)
			},
		},
		{
			Noun: "profile", Verb: "detect", Summary: "find other proxy applications' local configurations (metadata only, read-only)",
			Run: get[api.ProfileDetection]("/v1/profile/detect"), Human: humanDetectedProfiles,
		},
		{
			Noun: "profile", Verb: "migrate", Summary: "import a detected configuration ID, saving a recovery point first", DryRun: true,
			Flags: []FlagSpec{{Name: "from", Kind: KindString, Required: true, Usage: "configuration ID from profile detect; paths are not accepted"}, {Name: "preview", Kind: KindString, Usage: "optional preview ID from an earlier dry run; verifies the source has not changed"}, {Name: "override", Kind: KindStrings, Usage: "take this setting from the config instead of keeping this computer's: mode, test_url, dns.direct, dns.hosts, dns.policy or fake_ip_filter (repeatable or comma-separated; listed in the result's settings)", Enum: profile.LocalKeys}},
			Run:   migrateProfile, Human: humanMigratedProfile,
		},
		{
			Noun: "profile", Verb: "set", Summary: "replace the profile from a YAML file", DryRun: true,
			Flags: []FlagSpec{
				{Name: "file", Kind: KindString, Required: true, Usage: "profile YAML, - for stdin"},
				{Name: "revision", Kind: KindString, Usage: "fail unless the current revision matches (from `profile get`)"},
			},
			Run: func(ctx context.Context, e *Env) (any, error) {
				text, err := readInput(e, "file", "")
				if err != nil {
					return nil, err
				}
				return do[api.Change](ctx, e, http.MethodPut, "/v1/profile", api.Profile{YAML: text, Revision: e.Str("revision"), DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "profile", Verb: "check", Summary: "validate the current profile, or a YAML file",
			Flags: []FlagSpec{{Name: "file", Kind: KindString, Usage: "profile YAML to check instead, - for stdin"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				text := ""
				if e.Str("file") != "" {
					var err error
					if text, err = readInput(e, "file", ""); err != nil {
						return nil, err
					}
				}
				return do[api.Change](ctx, e, http.MethodPost, "/v1/profile/check", api.Profile{YAML: text})
			},
			Human: humanChange,
		},
		{
			Noun: "profile", Verb: "compile", Summary: "print the sing-box config the profile compiles to (contains secrets); load-balance groups use Linker's own outbound type linker-load-balance, which only Linker's embedded core runs",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[json.RawMessage](ctx, e, http.MethodGet, "/v1/profile/compiled", nil)
			},
		},
		{
			Noun: "profile", Verb: "import-surge", DryRun: true,
			Summary: "replace proxies, groups and rules with a converted Surge config; this computer's settings (mode, test URL, DNS, listen, ...) are kept unless --override names them",
			Flags:   []FlagSpec{{Name: "file", Kind: KindString, Required: true, Usage: "Surge .conf, - for stdin"}, {Name: "override", Kind: KindStrings, Usage: "take this setting from the config instead of keeping this computer's: mode, test_url, dns.direct, dns.hosts, dns.policy or fake_ip_filter (repeatable or comma-separated; listed in the result's settings)", Enum: profile.LocalKeys}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				text, err := readInput(e, "file", "")
				if err != nil {
					return nil, err
				}
				return do[api.SurgeImportResult](ctx, e, http.MethodPost, "/v1/profile/import-surge", api.SurgeImport{Conf: text, DryRun: dry(e), Override: overrides(e)})
			},
			Human: func(w io.Writer, v any) {
				r := v.(api.SurgeImportResult)
				humanChange(w, r.Change)
				fmt.Fprintf(w, "%d proxies, %d groups, %d rules\n", r.Proxies, r.Groups, r.Rules)
				for _, d := range r.Dropped {
					fmt.Fprintf(w, "dropped %s: %s\n", d.Item, d.Reason)
				}
				humanImportSettings(w, r.Settings)
			},
		},
		{
			Noun: "profile", Verb: "import-clash", DryRun: true,
			Summary: "replace proxies, groups and rules with a converted Clash/mihomo config; this computer's settings (mode, test URL, DNS, listen, ...) are kept unless --override names them",
			Flags:   []FlagSpec{{Name: "file", Kind: KindString, Required: true, Usage: "Clash YAML, - for stdin"}, {Name: "override", Kind: KindStrings, Usage: "take this setting from the config instead of keeping this computer's: mode, test_url, dns.direct, dns.hosts, dns.policy or fake_ip_filter (repeatable or comma-separated; listed in the result's settings)", Enum: profile.LocalKeys}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				text, err := readInput(e, "file", "")
				if err != nil {
					return nil, err
				}
				return do[api.ClashImportResult](ctx, e, http.MethodPost, "/v1/profile/import-clash", api.ClashImport{YAML: text, DryRun: dry(e), Override: overrides(e)})
			},
			Human: func(w io.Writer, v any) {
				r := v.(api.ClashImportResult)
				humanChange(w, r.Change)
				fmt.Fprintf(w, "%d proxies, %d groups, %d rules\n", r.Proxies, r.Groups, r.Rules)
				for _, d := range r.Dropped {
					fmt.Fprintf(w, "dropped %s: %s\n", d.Item, d.Reason)
				}
				humanImportSettings(w, r.Settings)
			},
		},
		{
			Noun: "sysproxy", Verb: "enable", Summary: "point the OS HTTP/HTTPS/SOCKS proxy at Linker (macOS, Windows)", DryRun: true,
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/system-proxy", api.SystemProxyRequest{Enabled: true, DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "sysproxy", Verb: "disable", Summary: "turn the OS proxy off", DryRun: true,
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.Change](ctx, e, http.MethodPost, "/v1/system-proxy", api.SystemProxyRequest{Enabled: false, DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "schema", Summary: "describe every command, flag and exit code as JSON (--command or --noun for part of it, --brief for names and summaries only)", Local: true,
			Flags: []FlagSpec{
				{Name: "command", Kind: KindString, Usage: "only this command, e.g. \"node test\""},
				{Name: "noun", Kind: KindString, Usage: "only this noun's commands, e.g. node"},
				{Name: "brief", Kind: KindBool, Usage: "names and summaries only: a small index to pick a command from"},
			},
			Example: `linker schema --brief; linker schema --command "node test"`,
			Run:     schemaRun,
		},
	}
	commands = append(commands, webdavCommands()...)
	addIfExists()
	addExamples()
}

// SchemaVersion is the version of linker schema's shape. It changes only
// when a field is removed or changes meaning; new fields keep it.
const SchemaVersion = 1

func schemaRun(ctx context.Context, e *Env) (any, error) {
	cmds := commands
	if c := strings.TrimSpace(e.Str("command")); c != "" {
		cmd, rest := find(strings.Fields(c))
		if cmd == nil || len(rest) > 0 {
			return nil, &api.Error{Code: api.CodeNotFound, Message: fmt.Sprintf("no command %q", c), Suggestion: "`linker schema --brief` lists the commands"}
		}
		cmds = []*Command{cmd}
	} else if n := strings.TrimSpace(e.Str("noun")); n != "" {
		cmds = nounCommands(n)
		for _, c := range commands {
			if c.Verb == "" && c.Noun == n {
				cmds = append(cmds, c)
			}
		}
		if len(cmds) == 0 {
			return nil, &api.Error{Code: api.CodeNotFound, Message: fmt.Sprintf("no noun %q", n), Suggestion: "`linker schema --brief` lists the commands"}
		}
	}
	out := map[string]any{
		"schema_version": SchemaVersion,
		"exit_codes": map[string]int{
			"ok": ExitOK, "internal": ExitInternal, "usage": ExitUsage, "not_found": ExitNotFound,
			"auth": ExitAuth, "invalid_or_conflict": ExitInvalid, "unavailable": ExitUnavailable,
			"unsupported": ExitUnsupported, "dry_run_ok": ExitDryRun,
		},
	}
	if e.Bool("brief") {
		type brief struct {
			Noun    string `json:"noun"`
			Verb    string `json:"verb,omitempty"`
			Summary string `json:"summary"`
			DryRun  bool   `json:"dry_run,omitempty"`
		}
		var list []brief
		for _, c := range cmds {
			list = append(list, brief{c.Noun, c.Verb, c.Summary, c.DryRun})
		}
		out["commands"] = list
		return out, nil
	}
	out["commands"] = cmds
	// Rule types are what rule commands take; leave them out of a part
	// that has none.
	if len(cmds) == len(commands) || slices.ContainsFunc(cmds, func(c *Command) bool { return c.Noun == "rule" }) {
		out["rule_types"] = profile.RuleTypes
	}
	return out, nil
}

// siteCategories are the ids site route --category takes.
func siteCategories() []string {
	var out []string
	for _, c := range daemon.SiteCategories {
		out = append(out, c.ID)
	}
	return out
}

func bytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// humanTailscale prints the built-in tailnet's status for a person.
func humanTailscale(w io.Writer, v any) {
	st := v.(api.TailscaleStatus)
	if !st.Configured {
		fmt.Fprintln(w, "no tailnet is set up: add a tailscale block to the profile (docs/profile.md, Tailnet)")
		return
	}
	state := st.State
	if state == "" {
		state = "not running"
	}
	fmt.Fprintf(w, "policy %s  state %s  joined %t  key saved %t\n", st.Policy, state, st.Joined, st.KeySaved)
	if st.AuthURL != "" {
		fmt.Fprintf(w, "login page: %s\n", st.AuthURL)
	}
	if st.Error != "" {
		fmt.Fprintf(w, "error: %s\n", st.Error)
	}
	if st.ExternalClient != "" {
		fmt.Fprintf(w, "a Tailscale app is connected on this computer (%s); enhanced mode is refused until you disconnect it in its menu (quitting the app is not enough)\n", st.ExternalClient)
	}
	if st.Self != nil {
		fmt.Fprintf(w, "self  %-20s %s\n", st.Self.Name(), strings.Join(st.Self.IPs, ", "))
	}
	for _, p := range st.Peers {
		online := "offline"
		if p.Online {
			online = "online"
		}
		marks := []string{online}
		if p.ExitNodeOption {
			marks = append(marks, "exit node")
		}
		if p.CanReceiveFiles {
			marks = append(marks, "files")
		}
		fmt.Fprintf(w, "peer  %-20s %-40s %s\n", p.Name(), strings.Join(p.IPs, ", "), strings.Join(marks, ", "))
	}
	switch {
	case st.ExitNode != nil:
		fmt.Fprintf(w, "exit node: %s (wanted %s, from %s)\n", st.ExitNode.Name(), st.ExitNodeWant, st.ExitNodeFrom)
	case st.ExitNodeWant != "":
		fmt.Fprintf(w, "exit node: none in use (wanted %s, from %s): %s\n", st.ExitNodeWant, st.ExitNodeFrom, st.ExitNodeError)
	default:
		fmt.Fprintln(w, "exit node: none")
	}
	if st.TaildropDir != "" {
		fmt.Fprintf(w, "taildrop folder: %s\n", st.TaildropDir)
	}
	if st.TaildropError != "" {
		fmt.Fprintf(w, "taildrop: %s\n", st.TaildropError)
	}
}

// progressReader counts what a streamed file has sent and, on a terminal,
// says so on standard error now and then.
type progressReader struct {
	r     io.Reader
	total int64
	sent  int64
	last  time.Time
	w     io.Writer
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.sent += int64(n)
	if p.w != nil && time.Since(p.last) >= time.Second {
		p.last = time.Now()
		fmt.Fprintf(p.w, "\rsending %s of %s", bytes(p.sent), bytes(p.total))
	}
	return n, err
}

func (p *progressReader) done() {
	if p.w != nil && p.sent > 0 {
		fmt.Fprintln(p.w)
	}
}

func humanStatus(w io.Writer, v any) {
	s := v.(api.Status)
	state := "stopped"
	if s.Running {
		state = "running"
	}
	fmt.Fprintf(w, "linker %s · %s %s · core %s\n", s.Version, s.Core, s.CoreVersion, state)
	fmt.Fprintf(w, "mode %s · proxy %s · %d nodes · revision %s\n", s.Mode, s.Listen, s.Nodes, s.Revision)
	if s.SystemProxy != nil {
		sp := "off"
		if s.SystemProxy.Enabled {
			sp = "on → " + s.SystemProxy.Server
		}
		fmt.Fprintf(w, "system proxy %s\n", sp)
	}
	for _, g := range s.Groups {
		now := g.Selected
		if g.Now != "" && g.Now != g.Selected {
			now += " → " + g.Now
		}
		fmt.Fprintf(w, "  %-16s %-9s %s\n", g.Name, g.Type, now)
	}
	if s.LastError != "" {
		fmt.Fprintln(w, "last error:", s.LastError)
	}
}

// modes are the outbound modes (profile mode, netpolicy mode).
var modes = []string{"rule", "global", "direct"}

func humanNodes(w io.Writer, v any) {
	list := v.(api.NodeList)
	missing := 0
	for _, n := range list.Nodes {
		mark := ""
		if n.MissingCredentials {
			mark = "  [missing credentials]"
			missing++
		}
		fmt.Fprintf(w, "%-28s %-12s %s:%d  %s%s\n", n.Name, n.Type, n.Server, n.Port, n.Source, mark)
	}
	if missing > 0 {
		fmt.Fprintln(w, "missing credentials: restored without a password or key; it refuses connections until you import its share link again (linker node import --url -)")
	}
	if list.Truncated {
		fmt.Fprintf(w, "… %d more (%d match; raise --limit or narrow with --q)\n", list.Total-len(list.Nodes), list.Total)
	}
}

// nodeSource maps node list --source to the API's source id: manual is
// the lines added by hand, a bare name is that subscription.
func nodeSource(v string) string {
	switch {
	case v == "" || v == "all":
		return ""
	case v == "manual" || v == "profile" || strings.HasPrefix(v, "subscription:"):
		if v == "manual" {
			return "profile"
		}
		return v
	default:
		return "subscription:" + v
	}
}

func humanGroups(w io.Writer, v any) {
	for _, g := range v.([]core.GroupState) {
		members := g.Members
		if len(g.Scores) > 0 {
			members = nil
			for _, m := range g.Members {
				sc, ok := g.Scores[m]
				members = append(members, m+" "+humanScore(sc, ok))
			}
		}
		fmt.Fprintf(w, "%s (%s) → %s\n    %s\n", g.Name, g.Type, g.Selected, strings.Join(members, " · "))
		if sw := g.LastSwitch; sw != nil && sw.From == "" {
			fmt.Fprintf(w, "    first chose %s at %s: %s\n", sw.To, sw.At.Local().Format("15:04"), sw.Reason)
		} else if sw != nil {
			fmt.Fprintf(w, "    last switch %s: %s → %s, %s\n", sw.At.Local().Format("15:04"), sw.From, sw.To, sw.Reason)
		}
		if g.SiteMoves > 0 {
			fmt.Fprintf(w, "    %d site(s) moved to a faster line for them in the last hour\n", g.SiteMoves)
		}
	}
}

// humanScore is a smart group member's score: why it is down first;
// "just started" rather than a rate from too few results; no latency
// when nothing got through.
func humanScore(sc core.MemberScore, ok bool) string {
	switch {
	case !ok || sc.Samples == 0:
		return "(not tested)"
	case sc.Down && sc.DownReason == "failures":
		return fmt.Sprintf("%d, down: %d connection failures in a row", sc.Score, sc.Failures)
	case sc.Down && sc.DownReason == "check":
		return fmt.Sprintf("%d, down: health check failed", sc.Score)
	case sc.Down:
		return fmt.Sprintf("%d, down", sc.Score)
	}
	var parts []string
	if sc.Few {
		parts = append(parts, "just started")
	} else {
		parts = append(parts, fmt.Sprintf("%.0f%%", 100*sc.SuccessRate))
	}
	if sc.LatencyMS > 0 {
		parts = append(parts, fmt.Sprintf("%d ms", sc.LatencyMS))
	}
	return fmt.Sprintf("%d (%s)", sc.Score, strings.Join(parts, ", "))
}

func humanGroupProbe(w io.Writer, v any) {
	p := v.(api.GroupProbe)
	prefix := ""
	if p.DryRun {
		prefix = "[dry-run] "
	}
	fmt.Fprintf(w, "%s%s through %s (%s, scored as %s)\n", prefix, p.Dest, p.Group, p.Kind, p.Key)
	if p.Pick != "" {
		fmt.Fprintf(w, "Auto uses %s: %s\n", p.Pick, p.PickReason)
	} else {
		fmt.Fprintf(w, "Auto has no member for it yet: %s\n", p.PickReason)
	}
	switch {
	case p.DryRun:
	case p.Fastest == "":
		fmt.Fprintln(w, "every member failed")
	case p.Fastest == p.Pick:
		fmt.Fprintf(w, "fastest: %s (Auto agrees)\n", p.Fastest)
	default:
		fmt.Fprintf(w, "fastest: %s (Auto uses %s)\n", p.Fastest, p.Pick)
	}
	for _, m := range p.Members {
		mark := " "
		if m.Member == p.Pick {
			mark = "*"
		}
		state := ""
		if m.Down {
			state = "  down for it"
		}
		switch {
		case p.DryRun:
			fmt.Fprintf(w, "%s %-28s  score %3d%s\n", mark, m.Member, m.Score, state)
		case m.Error != "":
			fmt.Fprintf(w, "%s %-28s  ✗ %s  (score %d%s)\n", mark, m.Member, m.Error, m.Score, state)
		default:
			fmt.Fprintf(w, "%s %-28s %5d ms  (score %d%s)\n", mark, m.Member, m.MS, m.Score, state)
		}
	}
}

func humanTest(w io.Writer, v any) {
	r := v.(api.TestResult)
	for _, d := range r.Results {
		if d.Error != "" {
			fmt.Fprintf(w, "%-28s  ✗ %s\n", d.Name, d.Error)
		} else {
			fmt.Fprintf(w, "%-28s %5d ms\n", d.Name, d.MS)
		}
	}
}

func humanRules(w io.Writer, v any) {
	for i, r := range v.(api.RuleList).Rules {
		switch {
		case r.Error != "":
			fmt.Fprintf(w, "%3d  %s  (error: %s)\n", i, r.Line, r.Error)
		case r.Source == api.RuleSourceDevice:
			fmt.Fprintf(w, "%3d  %s  (device)\n", i, r.Line)
		default:
			fmt.Fprintf(w, "%3d  %s\n", i, r.Line)
		}
	}
}

func humanRuleTypes(w io.Writer, v any) {
	rt := v.(api.RuleTypes)
	for _, t := range rt.Types {
		ex := t.Example
		if t.NoResolve {
			ex += "  [no-resolve]"
		}
		fmt.Fprintf(w, "%-15s %-9s %s\n", t.Type, t.Kind, ex)
	}
	fmt.Fprintf(w, "\npolicies:  %s\n", strings.Join(rt.Policies, ", "))
	if len(rt.RuleSets) > 0 {
		fmt.Fprintf(w, "rule sets: %s\n", strings.Join(rt.RuleSets, ", "))
	}
}

// exportWritten is `node export --output`: the result (content included)
// and where it went.
type exportWritten struct {
	export.Result
	Output string `json:"output"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// writeFileMode writes data atomically with mode (0600 for exports with
// secrets).
func writeFileMode(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	err := os.WriteFile(tmp, data, mode)
	if err == nil {
		err = os.Chmod(tmp, mode)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp) // no half-written file left behind
	}
	return err
}

// dnsView is `dns show`.
type dnsView struct {
	Direct  []string                     `json:"direct"`
	Remote  []string                     `json:"remote"`
	Hosts   map[string]profile.HostValue `json:"hosts"`
	Servers []profile.DNSServer          `json:"servers,omitempty"`
	Policy  []profile.DNSPolicy          `json:"policy"`
}

func humanDNS(w io.Writer, v any) {
	d := v.(dnsView)
	fmt.Fprintf(w, "direct  %s\n", strings.Join(d.Direct, " "))
	fmt.Fprintf(w, "remote  %s\n", strings.Join(d.Remote, " "))
	names := make([]string, 0, len(d.Hosts))
	for n := range d.Hosts {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(w, "host    %s → %s\n", n, strings.Join(d.Hosts[n], " "))
	}
	for _, s := range d.Servers {
		fmt.Fprintf(w, "resolver %s → %s via %s\n", s.Name, s.URL, s.Via)
	}
	for _, p := range d.Policy {
		if p.Resolver != "" {
			fmt.Fprintf(w, "policy  %s → resolver %s\n", p.Match, p.Resolver)
		} else {
			fmt.Fprintf(w, "policy  %s → %s\n", p.Match, p.Server)
		}
	}
}

func editDNSResolvers(ctx context.Context, e *Env, edit func([]profile.DNSServer) ([]profile.DNSServer, error)) (any, error) {
	var cur api.Settings
	if err := call(ctx, e, http.MethodGet, "/v1/settings", nil, &cur); err != nil {
		return nil, err
	}
	if cur.ProfileRevision == "" {
		return nil, namedDNSUnsupported()
	}
	next, err := edit(cur.DNSServers)
	if err != nil {
		return nil, err
	}
	return do[api.Change](ctx, e, http.MethodPatch, "/v1/settings", api.SettingsPatch{ProfileRevision: cur.ProfileRevision, DNSServers: &next, DryRun: dry(e)})
}

func namedDNSUnsupported() *api.Error {
	return &api.Error{Code: api.CodeUnsupported, Message: "this daemon does not support named DNS resolver edits", Suggestion: "update the Linker daemon before editing named DNS"}
}

func editDNSPolicies(ctx context.Context, e *Env, named bool, edit func(*api.Settings) error) (any, error) {
	var cur api.Settings
	if err := call(ctx, e, http.MethodGet, "/v1/settings", nil, &cur); err != nil {
		return nil, err
	}
	if named && cur.ProfileRevision == "" {
		return nil, namedDNSUnsupported()
	}
	if cur.DNSPolicy == nil {
		cur.DNSPolicy = []profile.DNSPolicy{}
	}
	if err := edit(&cur); err != nil {
		return nil, err
	}
	return do[api.Change](ctx, e, http.MethodPatch, "/v1/settings", api.SettingsPatch{ProfileRevision: cur.ProfileRevision, DNSPolicy: &cur.DNSPolicy, DryRun: dry(e)})
}

func humanDNSQuery(w io.Writer, v any) {
	r := v.(api.DNSQueryResult)
	server := r.Server
	if r.Address != "" && r.Address != r.Server {
		server += " (" + r.Address + ")"
	}
	if r.Via != "" {
		server += " via " + r.Via
	}
	fmt.Fprintf(w, "query   %s %s\n", r.Name, r.Type)
	fmt.Fprintf(w, "server  %s\n", server)
	if r.Match != "" {
		fmt.Fprintf(w, "match   %s\n", r.Match)
	}
	fmt.Fprintf(w, "why     %s\n", r.Reason)
	switch {
	case r.Live && len(r.Answers) == 0:
		fmt.Fprintf(w, "answer  none (%s)\n", r.Rcode)
	case r.Live:
		for i, a := range r.Answers {
			label := "answer "
			if i > 0 {
				label = "       "
			}
			fmt.Fprintf(w, "%s %s %s ttl %d\n", label, a.Type, a.Data, a.TTL)
		}
	case len(r.Hosts) > 0:
		fmt.Fprintf(w, "answer  %s (dns.hosts)\n", strings.Join(r.Hosts, " "))
	}
	if r.FakeIP {
		fmt.Fprintln(w, "fake ip yes: apps get an address Linker maps back to the name")
	} else {
		fmt.Fprintln(w, "fake ip no")
	}
	if r.LiveError != "" {
		fmt.Fprintf(w, "note    %s\n", r.LiveError)
	}
	for _, u := range r.Uncertain {
		fmt.Fprintf(w, "note    not checked offline: %s\n", u)
	}
}

func humanExplain(w io.Writer, v any) {
	ex := v.(route.Explanation)
	if ex.Rule != "" {
		fmt.Fprintf(w, "rule   %s\n", ex.Rule)
	} else {
		fmt.Fprintf(w, "mode   %s\n", ex.Mode)
	}
	fmt.Fprintf(w, "route  %s\n", strings.Join(ex.Chain, " → "))
	if len(ex.Via) > 0 {
		fmt.Fprintf(w, "via    %s → %s\n", strings.Join(ex.Via, " → "), ex.Node)
	}
	for _, u := range ex.Uncertain {
		fmt.Fprintf(w, "note   rule %d %q not evaluated: %s\n", u.Index, u.Rule, u.Note)
	}
	for _, s := range ex.Steps {
		fmt.Fprintf(w, "  %3d %-9s %s\n", s.Index, s.Result, s.Rule)
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// subEditFlags are the flags of sub set and sub preview.
func subEditFlags() []FlagSpec {
	return []FlagSpec{
		{Name: "name", Kind: KindString, Required: true, Usage: "subscription name"},
		{Name: "interval", Kind: KindString, Usage: "auto-update interval, e.g. 12h; 0 for manual"},
		{Name: "filter", Kind: KindString, Usage: `keep only nodes whose name matches this regex ("" for all)`},
		{Name: "exclude", Kind: KindString, Usage: `drop nodes whose name matches this regex ("" for none)`},
		{Name: "rename", Kind: KindStrings, Usage: "rename nodes: PATTERN=>REPLACEMENT (regex; $1 for groups), in order; replaces the current renames"},
		{Name: "no-rename", Kind: KindBool, Usage: "remove all renames"},
		{Name: "flag", Kind: KindBool, Usage: "put the country's flag before node names"},
		{Name: "no-flag", Kind: KindBool, Usage: "stop adding flags"},
	}
}

// subEdit builds a SubscriptionSet from the flags given.
func subEdit(e *Env) (api.SubscriptionSet, error) {
	req := api.SubscriptionSet{Name: e.Str("name")}
	for _, k := range []string{"interval", "filter", "exclude"} {
		if e.Has(k) {
			v := e.Str(k)
			switch k {
			case "interval":
				req.Interval = &v
			case "filter":
				req.Filter = &v
			case "exclude":
				req.Exclude = &v
			}
		}
	}
	if e.Has("rename") || e.Bool("no-rename") {
		rules := []profile.RenameRule{}
		for _, r := range e.Strs("rename") {
			pat, rep, ok := strings.Cut(r, "=>")
			if !ok || pat == "" {
				return req, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("rename %q: want PATTERN=>REPLACEMENT", r)}
			}
			rules = append(rules, profile.RenameRule{Pattern: pat, Replace: rep})
		}
		req.Rename = &rules
	}
	switch {
	case e.Bool("flag"):
		t := true
		req.Flag = &t
	case e.Bool("no-flag"):
		f := false
		req.Flag = &f
	}
	return req, nil
}

func humanNotifications(w io.Writer, v any) {
	n := v.(api.Notifications)
	var on []string
	for _, c := range api.NoteCategories {
		state := "off"
		if n.Settings[c] {
			state = "on"
		}
		on = append(on, c+" "+state)
	}
	fmt.Fprintf(w, "notifications: %s\n", strings.Join(on, ", "))
	for _, x := range n.Recent {
		fmt.Fprintf(w, "%4d  %s  %-12s %s\n", x.ID, x.Time.Local().Format("01-02 15:04"), x.Category, x.Text)
	}
}

func humanTemp(w io.Writer, v any) {
	rs := v.(api.TempRules).Rules
	if len(rs) == 0 {
		fmt.Fprintln(w, "no temporary rules")
		return
	}
	for _, r := range rs {
		left := time.Until(r.Expires).Round(time.Minute)
		fmt.Fprintf(w, "%s  %s  ends %s (in %s)\n", r.ID, r.Text, r.Expires.Local().Format("Jan 2 15:04"), left)
	}
}

// moduleResult is a preview and what applying it did (--yes).
type moduleResult struct {
	Preview api.ModulePreview `json:"preview"`
	Change  *api.Change       `json:"change,omitempty"`
}

func humanModules(w io.Writer, v any) {
	ms := v.(api.ModuleList).Modules
	if len(ms) == 0 {
		fmt.Fprintln(w, "no modules")
		return
	}
	for i, m := range ms {
		state := "off"
		if m.Enabled {
			state = "on"
		}
		fmt.Fprintf(w, "%d. %s [%s]  %d rules", i+1, m.Name, state, len(m.Rules))
		if m.Hosts+m.DNSPolicy > 0 {
			fmt.Fprintf(w, ", %d hosts, %d DNS servers", m.Hosts, m.DNSPolicy)
		}
		fmt.Fprintf(w, " · %s", m.Source)
		if m.Remote {
			fmt.Fprintf(w, " every %s", m.Interval)
		}
		fmt.Fprintln(w)
		if len(m.LeftOut) > 0 {
			fmt.Fprintf(w, "   %d rules not used now (a rule list not subscribed?)\n", len(m.LeftOut))
		}
		if m.LastError != "" {
			fmt.Fprintf(w, "   error: %s\n", m.LastError)
		}
		if u := m.Update; u != nil {
			fmt.Fprintf(w, "   newer version: +%d -%d rules; look: linker module update --name %q; apply: linker module apply --preview %s\n", len(u.RulesAdded), len(u.RulesRemoved), m.Name, u.PreviewID)
		}
	}
}

func humanModulePreview(w io.Writer, pv api.ModulePreview) {
	if pv.Unchanged {
		fmt.Fprintf(w, "%s: no newer version\n", pv.Name)
		return
	}
	fmt.Fprintf(w, "%s (%s): %d rules, %d hosts, %d DNS servers\n", pv.Name, pv.Kind, pv.Rules, pv.Hosts, pv.DNSPolicy)
	if len(pv.Sites) > 0 {
		more := ""
		if pv.SitesMore > 0 {
			more = fmt.Sprintf(" and %d more", pv.SitesMore)
		}
		fmt.Fprintf(w, "routes: %s%s\n", strings.Join(pv.Sites, ", "), more)
	}
	if len(pv.Overrides) > 0 {
		fmt.Fprintf(w, "decides instead of your routes for: %s\n", strings.Join(pv.Overrides, ", "))
	}
	for _, r := range pv.RulesAdded {
		fmt.Fprintf(w, "+ %s\n", r)
	}
	for _, r := range pv.RulesRemoved {
		fmt.Fprintf(w, "- %s\n", r)
	}
	if len(pv.HostsChanged) > 0 {
		fmt.Fprintf(w, "hosts changed: %s\n", strings.Join(pv.HostsChanged, ", "))
	}
	if len(pv.DNSChanged) > 0 {
		fmt.Fprintf(w, "DNS servers changed: %s\n", strings.Join(pv.DNSChanged, ", "))
	}
	for _, sk := range pv.Skipped {
		where := "[" + sk.Section + "]"
		if sk.Line > 0 {
			where += fmt.Sprintf(" line %d", sk.Line)
		} else if sk.Lines > 0 {
			where += fmt.Sprintf(" (%d lines)", sk.Lines)
		}
		fmt.Fprintf(w, "skipped %s: %s\n", where, sk.Reason)
	}
}

func humanModuleResult(w io.Writer, v any) {
	switch x := v.(type) {
	case api.ModulePreview:
		humanModulePreview(w, x)
		if x.PreviewID != "" {
			fmt.Fprintf(w, "apply: linker module apply --preview %s\n", x.PreviewID)
		}
	case moduleResult:
		humanModulePreview(w, x.Preview)
		if x.Change != nil {
			humanChange(w, *x.Change)
		}
	}
}

func humanAutoBackup(w io.Writer, v any) {
	a := v.(api.AutoBackup)
	if !a.Supported {
		fmt.Fprintln(w, "scheduled backups are not made here")
		return
	}
	state := "off"
	if a.Enabled {
		state = "on"
	}
	only := ""
	if a.OnlyWhenChanged {
		only = ", only when the configuration changed"
	}
	fmt.Fprintf(w, "scheduled backups: %s, every %s, keep %d%s (%d kept now)\n", state, a.Interval, a.Keep, only, a.Backups)
	if a.LastRun != nil {
		fmt.Fprintf(w, "last backup: %s\n", a.LastRun.Local().Format("2006-01-02 15:04"))
	}
	if a.NextRun != nil {
		fmt.Fprintf(w, "next: %s\n", a.NextRun.Local().Format("2006-01-02 15:04"))
	}
	if a.LastError != "" {
		fmt.Fprintf(w, "last attempt failed (%d in a row): %s\n", a.Failures, a.LastError)
	}
}
