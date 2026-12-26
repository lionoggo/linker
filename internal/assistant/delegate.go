package assistant

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/mcp"
)

// ProviderClaudeCode hands the conversation to a local Claude Code (the
// person's own login and plan). It runs with no built-in tools (no shell,
// no files) and only Linker's tools, served by `linker mcp --propose`:
// the same tool policy, masking and proposals as the built-in assistant.
const ProviderClaudeCode = "claude-code"

// Codex is not offered yet: its shell cannot be switched off from the
// command line, and with a shell it could change Linker through the CLI
// without a proposal.

// builtinTools are Claude Code's own tools, all denied by name: Claude
// Code gets Linker's tools and nothing else, without relying on one
// setting alone.
var builtinTools = []string{
	"Agent", "Task", "AskUserQuestion", "Bash", "PowerShell", "REPL", "Monitor", "Workflow",
	"Read", "Write", "Edit", "NotebookEdit", "Glob", "Grep", "LSP", "WebFetch", "WebSearch",
	"Skill", "TodoWrite", "TaskCreate", "TaskGet", "TaskList", "TaskUpdate", "TaskStop", "TaskOutput",
	"CronCreate", "CronDelete", "CronList", "RemoteTrigger", "ScheduleWakeup",
	"EnterWorktree", "EnterPlanMode", "ExitPlanMode", "SendMessage", "PushNotification", "CodeHost",
}

// delegateArgs is how Claude Code is started for one turn. Its built-in
// tools are turned off three ways: --tools "" (not on Windows, where an
// empty argument is the kind of thing a launcher can drop), a deny rule
// for each by name, and the dontAsk mode, which refuses any call not
// allowed; only mcp__linker is allowed. No argument is empty.
func delegateArgs(goos, cfgPath, promptPath, model, session string) []string {
	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
	if goos != "windows" {
		args = append(args, "--tools", "")
	}
	args = append(args, "--disallowedTools")
	args = append(args, builtinTools...)
	args = append(args, "--allowedTools", "mcp__linker", "--permission-mode", "dontAsk",
		"--strict-mcp-config", "--mcp-config", cfgPath, "--append-system-prompt-file", promptPath)
	if model != "" && model != "default" {
		args = append(args, "--model", model)
	}
	if session != "" {
		args = append(args, "--resume", session)
	}
	return args
}

// isShim says p is a Windows script (claude.cmd from npm): it would run
// through cmd.exe, whose quoting Linker does not trust with these
// arguments.
func isShim(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return ext == ".cmd" || ext == ".bat" || ext == ".ps1"
}

// DelegateTurnLimit is the longest one answer from Claude Code may take.
var DelegateTurnLimit = 15 * time.Minute

func isDelegate(provider string) bool { return provider == ProviderClaudeCode }

func knownProvider(p string) bool {
	return p == ProviderAnthropic || p == ProviderOpenAI || p == ProviderClaudeCode
}

// delegatePrompt is appended to Claude Code's own system prompt.
func delegatePrompt() string {
	return "You are answering inside Linker's own chat window, not in a terminal. You have no shell and no files: only the tools of the MCP server \"linker\" " +
		"(named mcp__linker__<tool>). Everything below describes them.\n\n" + systemPrompt()
}

// ProposeInstructions are the MCP server instructions of `linker mcp --propose`.
const ProposeInstructions = "Linker's tools for its built-in chat. Read tools answer as usual (secrets are masked). A tool that changes something does not change it: " +
	"Linker checks it with a dry run and shows the person a card; the answer is {\"proposal\": ..., \"status\": \"pending\"}. The person applies it in Linker. " +
	"Say in one sentence what the card does; never claim it is done."

// ToolDefs are the tools `linker mcp --propose` offers: every tool but
// the ones never offered, without the arguments that unmask answers or dry_run.
func ToolDefs() []mcp.ToolDef {
	var out []mcp.ToolDef
	for _, t := range mcp.Tools() {
		c := Class(t)
		if c == ClassNever {
			continue
		}
		ann := map[string]any{"readOnlyHint": c == ClassRead}
		if c == ClassDestructive {
			ann["destructiveHint"] = true
		}
		desc := t.Description()
		if c == ClassChange || c == ClassDestructive {
			desc += " (In this chat it is a proposal: the person applies it in Linker.)"
		}
		out = append(out, mcp.ToolDef{Name: t.Name(), Description: desc, InputSchema: toolSchema(t), Annotations: ann})
	}
	return out
}

// RunTool runs one tool for a delegate's `linker mcp --propose`, under the
// built-in assistant's rules (read tools run, changes become proposals),
// in the conversation's running turn. Outside a turn it is refused: only
// a turn the person started may use the tools.
func (e *Engine) RunTool(ctx context.Context, convID, name string, args json.RawMessage) (string, bool, error) {
	e.mu.Lock()
	e.loadLocked()
	c := e.convs[convID]
	if c == nil {
		e.mu.Unlock()
		return "", false, notFound(convID)
	}
	t := c.turn
	if t == nil || !c.running {
		e.mu.Unlock()
		return "", false, apiErr(api.CodeConflict, api.ReasonAssistantDelegate, "ask in Linker's chat", "no answer is being written in this conversation")
	}
	t.toolUses++
	over := t.toolUses > MaxToolCalls
	e.mu.Unlock()
	if over {
		return "not run: too many tool calls in one turn", true, nil
	}
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	r := e.runTool(ctx, t, toolCall{ID: newID("d-"), Name: name, Input: args})
	return r.Content, r.IsError, nil
}

// delegateSessions remembers Claude Code's session per conversation, so
// later turns continue it.
type delegateState struct {
	Session string `json:"session,omitempty"`
}

// runDelegate runs one turn in Claude Code.
func (e *Engine) runDelegate(ctx context.Context, c *conv) string {
	claude, cli := "", ""
	if e.d.ClaudePath != nil {
		claude = e.d.ClaudePath()
	}
	if e.d.CLIPath != nil {
		cli = e.d.CLIPath()
	}
	if claude == "" || cli == "" {
		e.errorEvent(c, apiErr(api.CodeUnavailable, api.ReasonAssistantDelegate, "install Claude Code, or choose another provider", "Claude Code or the linker command was not found"))
		return "error"
	}
	e.mu.Lock()
	text := c.History[len(c.History)-1].Text
	session := c.Delegate.Session
	model := c.Model
	e.mu.Unlock()

	run := filepath.Join(e.dir(), "run")
	work := filepath.Join(run, c.ID)
	if err := os.MkdirAll(work, 0o700); err != nil {
		e.errorEvent(c, apiErr(api.CodeInternal, api.ReasonAssistantDelegate, "try again", "can't prepare Claude Code's folder"))
		return "error"
	}
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"linker": map[string]any{
		"type": "stdio", "command": cli, "args": []string{"--home", e.d.Home, "mcp", "--propose", "--conversation", c.ID},
	}}})
	cfgPath := filepath.Join(run, c.ID+".mcp.json")
	if err := writeFile(cfgPath, cfg); err != nil {
		e.errorEvent(c, apiErr(api.CodeInternal, api.ReasonAssistantDelegate, "try again", "can't prepare Claude Code's settings"))
		return "error"
	}
	// The prompt goes in a file: a long, multi-line argument does not
	// survive cmd.exe (claude.cmd on Windows) intact.
	promptPath := filepath.Join(run, c.ID+".prompt.txt")
	if err := writeFile(promptPath, []byte(delegatePrompt())); err != nil {
		e.errorEvent(c, apiErr(api.CodeInternal, api.ReasonAssistantDelegate, "try again", "can't prepare Claude Code's settings"))
		return "error"
	}
	if isShim(claude) {
		e.errorEvent(c, apiErr(api.CodeUnavailable, api.ReasonAssistantDelegate, "install Claude Code with its own installer (claude.exe)", "Claude Code at %s is a script, which Linker does not run", claude))
		return "error"
	}
	args := delegateArgs(runtime.GOOS, cfgPath, promptPath, model, session)
	// A turn has a deadline, so a stuck Claude Code never holds a slot.
	ctx, cancel := context.WithTimeout(ctx, DelegateTurnLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, claude, args...)
	cmd.Dir = work
	cmd.Stdin = strings.NewReader(text)
	var stderr bytes.Buffer
	cmd.Stderr = &limited{w: &stderr, n: 8 << 10}
	out, err := cmd.StdoutPipe()
	if err != nil {
		e.errorEvent(c, apiErr(api.CodeInternal, api.ReasonAssistantDelegate, "try again", "can't start Claude Code"))
		return "error"
	}
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return "cancelled"
		}
		e.errorEvent(c, apiErr(api.CodeUnavailable, api.ReasonAssistantDelegate, "check that Claude Code runs in a terminal", "can't start Claude Code"))
		return "error"
	}
	res := e.readClaudeStream(c, out)
	// Whatever the reader left (a line too long, a read error) is drained,
	// so Claude Code never blocks on a full pipe and Wait returns.
	_, _ = io.Copy(io.Discard, out)
	werr := cmd.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		e.errorEvent(c, withArgs(apiErr(api.CodeUnavailable, api.ReasonAssistantLimit, "ask again, more narrowly", "Claude Code took longer than %s and was stopped", DelegateTurnLimit), "limit", DelegateTurnLimit.String()))
		return "limit"
	}
	if ctx.Err() != nil {
		return "cancelled"
	}
	e.mu.Lock()
	if res.session != "" {
		c.Delegate.Session = res.session
	}
	c.History = append(c.History, histMsg{Role: "assistant", Text: res.text, Provider: c.Provider})
	e.saveConvLocked(c)
	e.mu.Unlock()
	switch {
	case res.isError:
		msg := res.errText
		if msg == "" {
			msg = "Claude Code stopped with an error"
		}
		e.errorEvent(c, apiErr(api.CodeUnavailable, api.ReasonAssistantDelegate, "run claude in a terminal to check it is signed in", "%s", e.d.Redact(msg)))
		return "error"
	case werr != nil && !res.done:
		tail := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(tail, "\n"); i >= 0 {
			tail = tail[i+1:]
		}
		e.errorEvent(c, apiErr(api.CodeUnavailable, api.ReasonAssistantDelegate, "run claude in a terminal to check it works and is signed in", "Claude Code stopped: %s", e.d.Redact(firstNonEmpty(tail, werr.Error()))))
		return "error"
	}
	return "end"
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

type claudeResult struct {
	session, text, errText string
	isError, done          bool
}

// readClaudeStream reads Claude Code's stream-json output: its session,
// and the text it writes, as text events (tool steps and proposals come
// from the tool calls themselves, through RunTool).
func (e *Engine) readClaudeStream(c *conv, r interface{ Read([]byte) (int, error) }) claudeResult {
	var res claudeResult
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		var ev struct {
			Type      string `json:"type"`
			Subtype   string `json:"subtype"`
			SessionID string `json:"session_id"`
			IsError   bool   `json:"is_error"`
			Result    string `json:"result"`
			Message   struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.SessionID != "" {
			res.session = ev.SessionID
		}
		switch ev.Type {
		case "assistant":
			for _, b := range ev.Message.Content {
				if b.Type != "text" || strings.TrimSpace(b.Text) == "" {
					continue
				}
				if res.text != "" {
					res.text += "\n\n"
				}
				res.text += b.Text
				e.mu.Lock()
				e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventText, Text: b.Text})
				e.mu.Unlock()
			}
		case "result":
			res.done = true
			if ev.IsError || (ev.Subtype != "" && ev.Subtype != "success") {
				res.isError = true
				res.errText = ev.Result
			}
		}
	}
	return res
}

// limited keeps at most n bytes written to it (the end of stderr is
// what says why a program stopped; the start is enough here).
type limited struct {
	mu sync.Mutex
	w  *bytes.Buffer
	n  int
}

func (l *limited) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if room := l.n - l.w.Len(); room > 0 {
		if len(p) > room {
			l.w.Write(p[:room])
		} else {
			l.w.Write(p)
		}
	}
	return len(p), nil
}

// FindClaude looks for the claude command: on PATH, then where its
// installers put it. Empty when there is none.
func FindClaude() string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "windows" {
		return findClaudeWindows(home, filepath.SplitList(os.Getenv("PATH")))
	}
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	for _, p := range []string{
		filepath.Join(home, ".claude", "local", "claude"),
		filepath.Join(home, ".local", "bin", "claude"),
		"/opt/homebrew/bin/claude",
		"/usr/local/bin/claude",
	} {
		if isFile(p) {
			return p
		}
	}
	return ""
}

// findClaudeWindows finds claude.exe, never a script: on PATH, where
// the native installer puts it, or the binary an npm install links
// (next to a claude.cmd on PATH or in the npm folder).
func findClaudeWindows(home string, path []string) string {
	npm := filepath.Join(home, "AppData", "Roaming", "npm")
	for _, dir := range path {
		if p := filepath.Join(dir, "claude.exe"); isFile(p) {
			return p
		}
	}
	if p := filepath.Join(home, ".local", "bin", "claude.exe"); isFile(p) {
		return p
	}
	for _, dir := range append(path, npm) {
		if !isFile(filepath.Join(dir, "claude.cmd")) && dir != npm {
			continue
		}
		pkg := filepath.Join(dir, "node_modules", "@anthropic-ai")
		for _, pattern := range []string{
			filepath.Join(pkg, "claude-code", "bin", "claude.exe"),
			filepath.Join(pkg, "claude-code*", "claude.exe"),
			filepath.Join(pkg, "claude-code*", "bin", "claude.exe"),
			filepath.Join(pkg, "claude-code", "node_modules", "@anthropic-ai", "*", "claude.exe"),
		} {
			if m, _ := filepath.Glob(pattern); len(m) > 0 {
				return m[0]
			}
		}
	}
	return ""
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}
