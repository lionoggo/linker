package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/assistant"
)

// assistantEngine is the built-in AI assistant (internal/assistant),
// made on first use.
func (s *Service) assistantEngine() *assistant.Engine {
	s.assistantOnce.Do(func() {
		if s.assistant != nil {
			return
		}
		handler := routes(s)
		s.assistant = assistant.New(assistant.Deps{
			Home: s.home,
			Call: func(ctx context.Context, client, method, path string, in, out any) error {
				return inProcessCall(ctx, handler, client, method, path, in, out)
			},
			Redact:   s.redactForModel,
			Secrets:  s.secretsStore(),
			Remember: s.rememberSecret,
			HTTP:     s.modelHTTP,
			Revision: func() string {
				s.mu.Lock()
				defer s.mu.Unlock()
				return s.rev
			},
			Event: func(code string, args map[string]string, text string) {
				s.events.add("assistant", text, "", nil)
			},
			AnthropicBase: s.assistantBase,
			ProfileWarnings: func() []string {
				s.mu.Lock()
				defer s.mu.Unlock()
				_, res, _, err := s.build(s.prof)
				if err != nil {
					return nil
				}
				return res.Warnings
			},
			ClaudePath: s.claudePath,
			CLIPath: func() string {
				if s.linkerCLI != "" {
					return s.linkerCLI
				}
				return linkerCLI()
			},
		})
	})
	return s.assistant
}

// redactForModel masks what the model will see the way a diagnostics
// report is masked: known secrets (passwords, UUIDs, keys, share links,
// tokens in addresses), every web address down to its host, and node
// server addresses as server#N.
func (s *Service) redactForModel(text string) string {
	s.logState.mu.Lock()
	rep := s.logState.secret
	s.logState.mu.Unlock()
	s.mu.Lock()
	servers := s.serverMaskLocked()
	s.mu.Unlock()
	return servers.Replace(redactLog(text, rep))
}

// modelHTTP is the HTTP client for calls to a model service: through
// Linker's own proxy while the core runs (the person's rules decide the
// route, and some services are blocked directly), except for a service
// on this computer or the LAN (Ollama, LM Studio), and on phones, where
// the app's traffic goes through the VPN anyway.
func (s *Service) modelHTTP(base string) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout, tr.TLSHandshakeTimeout = 90*time.Second, 15*time.Second
	// On a phone the app's own traffic already goes through the VPN.
	if u, err := url.Parse(base); err == nil && !localHost(u.Hostname()) && !s.mobile() {
		s.mu.Lock()
		running := s.core.Running()
		host, port, perr := s.listenHostPort()
		s.mu.Unlock()
		if running && perr == nil {
			pu := &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port))}
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{Transport: tr}
}

// inProcessCall makes one API request to handler without the network,
// as the client package would.
func inProcessCall(ctx context.Context, handler http.Handler, client, method, path string, in, out any) error {
	var body *bytes.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	} else {
		body = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://linker"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set(assistant.ClientHeader, client)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	b := rec.Body.Bytes()
	if rec.Code >= 300 {
		var ae api.Error
		if json.Unmarshal(b, &ae) == nil && ae.Code != "" {
			return &ae
		}
		return &api.Error{Code: api.CodeInternal, Message: fmt.Sprintf("HTTP %d", rec.Code)}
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

// AssistantSet is PATCH /v1/assistant.
func (s *Service) AssistantSet(p api.AssistantSettings) (api.Change, error) {
	changed, err := s.assistantEngine().Set(p)
	if err != nil {
		return api.Change{}, err
	}
	ch := api.Change{DryRun: p.DryRun, Applied: !p.DryRun && changed}
	sum(api.SumAssistantSaved, "assistant settings saved").set(&ch)
	ch.Changed = changed
	return ch, nil
}

// AssistantKey is POST /v1/assistant/key.
func (s *Service) AssistantKey(ctx context.Context, k api.AssistantKey) (api.Change, error) {
	if err := s.assistantEngine().SetKey(ctx, k); err != nil {
		return api.Change{}, err
	}
	if k.DryRun {
		return sum(api.SumAssistantKeyOK, "the %s key works", "provider", k.Provider).change(api.Change{DryRun: true}), nil
	}
	return sum(api.SumAssistantKeySet, "%s key saved", "provider", k.Provider).change(api.Change{Applied: true}), nil
}

// AssistantRemoveKey is DELETE /v1/assistant/key.
func (s *Service) AssistantRemoveKey(provider string, dryRun bool) (api.Change, error) {
	had, err := s.assistantEngine().RemoveKey(provider, dryRun)
	if err != nil {
		return api.Change{}, err
	}
	ch := sum(api.SumAssistantKeyRemoved, "%s key removed", "provider", provider).change(api.Change{DryRun: dryRun, Applied: !dryRun && had})
	ch.Changed = had
	return ch, nil
}

// assistantRoutes adds the /v1/assistant endpoints.
func assistantRoutes(s *Service, h func(pattern string, fn func(r *http.Request) (any, error))) {
	h("GET /v1/assistant", func(r *http.Request) (any, error) {
		st := s.assistantEngine().Status()
		st.Store = s.secretsStore().Info().Kind
		return st, nil
	})
	h("PATCH /v1/assistant", func(r *http.Request) (any, error) {
		var p api.AssistantSettings
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		return s.AssistantSet(p)
	})
	h("POST /v1/assistant/key", func(r *http.Request) (any, error) {
		var k api.AssistantKey
		if err := decode(r, &k); err != nil {
			return nil, err
		}
		return s.AssistantKey(r.Context(), k)
	})
	h("DELETE /v1/assistant/key", func(r *http.Request) (any, error) {
		q := r.URL.Query()
		return s.AssistantRemoveKey(q.Get("provider"), q.Get("dry_run") == "true")
	})
	h("GET /v1/assistant/conversations", func(r *http.Request) (any, error) { return s.assistantEngine().List(), nil })
	h("POST /v1/assistant/conversations", func(r *http.Request) (any, error) {
		var m api.AssistantMessage
		if err := decode(r, &m); err != nil {
			return nil, err
		}
		return s.assistantEngine().Send(m)
	})
	h("GET /v1/assistant/conversations/{id}", func(r *http.Request) (any, error) {
		q := r.URL.Query()
		after, _ := strconv.Atoi(q.Get("after"))
		wait, _ := strconv.Atoi(q.Get("wait"))
		wait = max(0, min(wait, 30))
		return s.assistantEngine().Get(r.Context(), r.PathValue("id"), after, time.Duration(wait)*time.Second)
	})
	h("POST /v1/assistant/conversations/{id}/cancel", func(r *http.Request) (any, error) {
		ok, err := s.assistantEngine().Cancel(r.PathValue("id"))
		return map[string]bool{"cancelled": ok}, err
	})
	h("DELETE /v1/assistant/conversations/{id}", func(r *http.Request) (any, error) {
		n, err := s.assistantEngine().Remove(r.PathValue("id"))
		return api.AssistantRemoved{Removed: n}, err
	})
	h("POST /v1/assistant/conversations/{id}/tool", func(r *http.Request) (any, error) {
		var t api.AssistantTool
		if err := decode(r, &t); err != nil {
			return nil, err
		}
		text, isErr, err := s.assistantEngine().RunTool(r.Context(), r.PathValue("id"), t.Name, t.Args)
		return api.AssistantToolResult{Content: text, IsError: isErr}, err
	})
	h("POST /v1/assistant/proposals/{id}/apply", func(r *http.Request) (any, error) {
		var a api.AssistantApply
		if err := decode(r, &a); err != nil {
			return nil, err
		}
		return s.assistantEngine().Apply(r.Context(), r.PathValue("id"), r.Header.Get(assistant.ClientHeader), a.DryRun)
	})
	h("POST /v1/assistant/proposals/{id}/reject", func(r *http.Request) (any, error) {
		return s.assistantEngine().Reject(r.PathValue("id"))
	})
}

// assistantFromWeb answers a LAN web UI request to the assistant when the
// router does not allow it there (lan_web off), and reports whether it did.
func (s *Service) assistantFromWeb(rw http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/v1/assistant") {
		return false
	}
	if r.URL.Path == "/v1/assistant" && r.Method == http.MethodGet {
		return false // the page shows that it is off here
	}
	if s.assistantEngine().LANWeb() {
		return false
	}
	writeError(rw, reason(errorf(api.CodeBadRequest, "on the router: linker assistant set --lan-web", "the assistant is off for the web page"), api.ReasonAssistantLANOff))
	return true
}

// claudePath finds Claude Code, looked up again at most once a minute
// (it may be installed while Linker runs).
func (s *Service) claudePath() string {
	if s.claudeOverride != nil {
		return s.claudeOverride()
	}
	s.claudeMu.Lock()
	defer s.claudeMu.Unlock()
	if time.Since(s.claudeAt) > time.Minute {
		s.claudeAt, s.claudeFound = time.Now(), assistant.FindClaude()
	}
	return s.claudeFound
}

// linkerCLI is the linker command a delegate starts as its MCP server:
// this program when it is the CLI, else the CLI next to the app (macOS:
// Contents/Resources/linker), else the one the app links into
// ~/.local/bin, else linker on PATH.
func linkerCLI() string {
	name := "linker"
	if runtime.GOOS == "windows" {
		name = "linker.exe"
	}
	exe, err := os.Executable()
	if err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		if filepath.Base(exe) == name {
			return exe
		}
		dir := filepath.Dir(exe)
		for _, p := range []string{filepath.Join(dir, name), filepath.Join(dir, "..", "Resources", name)} {
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				return p
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".local", "bin", name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}
