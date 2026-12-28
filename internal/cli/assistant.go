package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/api"
)

func onOffFlag(e *Env, name string) (*bool, error) {
	switch v := e.Str(name); v {
	case "":
		return nil, nil
	case "true", "false":
		b := v == "true"
		return &b, nil
	default:
		return nil, &api.Error{Code: api.CodeBadRequest, Message: "--" + name + " must be true or false"}
	}
}

func setAssistant(ctx context.Context, e *Env) (any, error) {
	req := api.AssistantSettings{DryRun: dry(e)}
	var err error
	if req.Enabled, err = onOffFlag(e, "enabled"); err != nil {
		return nil, err
	}
	if req.LANWeb, err = onOffFlag(e, "lan-web"); err != nil {
		return nil, err
	}
	for name, dst := range map[string]**string{"provider": &req.Provider, "model": &req.Model, "base-url": &req.BaseURL, "effort": &req.Effort} {
		if e.Has(name) {
			v := e.Str(name)
			*dst = &v
		}
	}
	if e.Has("budget") {
		f, err := strconv.ParseFloat(e.Str("budget"), 64)
		if err != nil {
			return nil, &api.Error{Code: api.CodeBadRequest, Message: "--budget takes a number of US dollars, e.g. 5 (0 for none)"}
		}
		req.BudgetUSDMonth = &f
	}
	return do[api.Change](ctx, e, http.MethodPatch, "/v1/assistant", req)
}

func humanAssistant(w io.Writer, v any) {
	a := v.(api.Assistant)
	state := "on"
	if !a.Enabled {
		state = "off"
	}
	fmt.Fprintf(w, "assistant: %s, %s %s", state, a.Provider, a.Model)
	if a.Effort != "" {
		fmt.Fprintf(w, " (effort %s)", a.Effort)
	}
	if a.BaseURL != "" {
		fmt.Fprintf(w, " at %s", a.BaseURL)
	}
	fmt.Fprintln(w)
	if a.Provider != "claude-code" {
		fmt.Fprintf(w, "key: %s", setOrNot(a.KeySet))
		if a.Store != "" {
			fmt.Fprintf(w, " (kept in %s)", a.Store)
		}
		fmt.Fprintln(w)
	}
	if !a.Ready && a.Provider == "claude-code" {
		fmt.Fprintln(w, "not ready: Claude Code (claude) or the linker command was not found")
	} else if !a.Ready {
		fmt.Fprintf(w, "not ready: linker assistant set-key --provider %s --key -\n", a.Provider)
	}
	fmt.Fprintf(w, "this month (%s): %d tokens in, %d out", a.Usage.Month, a.Usage.Input+a.Usage.CacheRead+a.Usage.CacheWrite, a.Usage.Output)
	if a.Usage.CostEstimate > 0 {
		fmt.Fprintf(w, ", about $%.2f", a.Usage.CostEstimate)
	}
	if a.BudgetUSDMonth > 0 {
		fmt.Fprintf(w, " of a $%.2f budget", a.BudgetUSDMonth)
	}
	fmt.Fprintln(w)
	if a.LANWeb {
		fmt.Fprintln(w, "available on the LAN web page")
	}
	for _, d := range a.Delegates {
		fmt.Fprintf(w, "found %s: %s (linker assistant set --provider %s)\n", d.Kind, d.Path, d.Kind)
	}
}

// askResult is what `assistant ask` prints: the turn's events.
type askResult struct {
	Conversation string               `json:"conversation"`
	Events       []api.AssistantEvent `json:"events"`
	Handles      int                  `json:"handles,omitempty"`
}

func askAssistant(ctx context.Context, e *Env) (any, error) {
	text, err := readInput(e, "file", "text")
	if err != nil {
		return nil, err
	}
	var turn api.AssistantTurn
	if err := call(ctx, e, http.MethodPost, "/v1/assistant/conversations", api.AssistantMessage{Text: text, Conversation: e.Str("conversation"), Lang: e.Str("lang")}, &turn); err != nil {
		return nil, err
	}
	res := askResult{Conversation: turn.Conversation, Handles: turn.Handles}
	events := map[int]api.AssistantEvent{}
	var order []int
	after := turn.Seq
	for {
		var c api.AssistantConversation
		path := "/v1/assistant/conversations/" + url.PathEscape(turn.Conversation) + "?wait=25&after=" + strconv.Itoa(after)
		if err := call(ctx, e, http.MethodGet, path, nil, &c); err != nil {
			return nil, err
		}
		done := false
		for _, ev := range c.Events {
			if _, ok := events[ev.ID]; !ok {
				order = append(order, ev.ID)
			}
			events[ev.ID] = ev
			if ev.Type == api.AssistantEventDone {
				done = true
			}
		}
		after = c.Seq
		if done || !c.Running && len(c.Events) == 0 {
			break
		}
	}
	for _, id := range order {
		res.Events = append(res.Events, events[id])
	}
	return res, nil
}

func humanAsk(w io.Writer, v any) {
	r := v.(askResult)
	if r.Handles > 0 {
		fmt.Fprintf(w, "(%d link(s) or key(s) kept on this computer)\n", r.Handles)
	}
	var usage *api.AssistantUsage
	for _, ev := range r.Events {
		switch ev.Type {
		case api.AssistantEventText:
			fmt.Fprintln(w, strings.TrimSpace(ev.Text))
		case api.AssistantEventTool:
			status := ""
			if ev.Tool.Status == "error" {
				status = " (failed)"
			}
			fmt.Fprintf(w, "  · %s%s\n", ev.Tool.Name, status)
		case api.AssistantEventProposal:
			humanProposal(w, *ev.Proposal)
		case api.AssistantEventError:
			fmt.Fprintf(w, "error: %s\n", ev.Message)
		case api.AssistantEventUsage:
			usage = ev.Usage
		}
	}
	if usage != nil && usage.CostEstimate > 0 {
		fmt.Fprintf(w, "(this chat so far: about $%.3f)\n", usage.CostEstimate)
	}
	fmt.Fprintf(w, "conversation %s: continue with --conversation %s\n", r.Conversation, r.Conversation)
}

func humanProposal(w io.Writer, p api.AssistantProposal) {
	mark := "proposed"
	if p.Class == "destructive" {
		mark = "proposed (cuts traffic or removes something)"
	}
	fmt.Fprintf(w, "\n%s: %s [%s]\n", mark, p.Title, p.Status)
	var ch api.Change
	if json.Unmarshal(p.Preview, &ch) == nil {
		for _, c := range ch.Changes {
			fmt.Fprintf(w, "  %s %s %s\n", c.Action, c.Kind, c.Name)
		}
		for _, warn := range ch.Warnings {
			fmt.Fprintf(w, "  warning: %s\n", warn)
		}
	}
	if !p.DryRun {
		fmt.Fprintf(w, "  %s %s\n", p.Tool, string(p.Args))
	}
	if p.Untrusted {
		fmt.Fprintln(w, "  suggested after reading data from your subscriptions or history: check it's what you asked for")
	}
	if p.Status == api.ProposalPending {
		fmt.Fprintf(w, "  apply: linker assistant apply --proposal %s\n  decline: linker assistant reject --proposal %s\n", p.ID, p.ID)
	}
}

func assistantCommands() []*Command {
	return []*Command{
		{
			Noun: "assistant", Verb: "show", Summary: "the built-in AI assistant: provider, model, whether a key is saved (never the key) and this month's use",
			Run: get[api.Assistant]("/v1/assistant"), Human: humanAssistant,
		},
		{
			Noun: "assistant", Verb: "set", DryRun: true,
			Summary: "set up the AI assistant: provider, model, effort, monthly budget (unset flags keep their value)",
			Flags: []FlagSpec{
				{Name: "provider", Kind: KindString, Enum: []string{"anthropic", "openai", "claude-code"}, Usage: "anthropic (Claude), openai (any OpenAI-compatible service: OpenAI, DeepSeek, OpenRouter, Ollama, ...) or claude-code (hand chats to Claude Code on this computer: its own sign-in and plan, no key here)"},
				{Name: "model", Kind: KindString, Usage: "the model's id (default for anthropic: claude-sonnet-5-5); several, separated by commas, are tried in order when the service has no model by the earlier name"},
				{Name: "base-url", Kind: KindString, Usage: "openai only: the service's address, e.g. http://127.0.0.1:11434/v1 for Ollama"},
				{Name: "effort", Kind: KindString, Enum: []string{"", "low", "medium", "high", "xhigh", "max"}, Usage: "anthropic only: how hard the model thinks (default medium)"},
				{Name: "budget", Kind: KindString, Usage: "refuse new questions once this month's estimated cost reaches this many US dollars (0: no budget)"},
				{Name: "enabled", Kind: KindOnOff, Usage: "the assistant is on"},
				{Name: "lan-web", Kind: KindOnOff, Usage: "browsers signed in to the LAN web page may use it (off by default)"},
			},
			Example:  "linker assistant set --provider anthropic --model claude-sonnet-5-5",
			Examples: []string{"linker assistant set --provider openai --base-url http://127.0.0.1:11434/v1 --model qwen3:14b", "linker assistant set --budget 5"},
			Run:      setAssistant, Human: humanChange,
		},
		{
			Noun: "assistant", Verb: "set-key", DryRun: true,
			Summary: "save the model service's API key in the system keychain (with --dry-run: check it with one small call and save nothing)",
			Flags: []FlagSpec{
				{Name: "provider", Kind: KindString, Required: true, Enum: []string{"anthropic", "openai"}, Usage: "which service the key is for"},
				{Name: "key", Kind: KindString, Usage: "- reads the key from stdin (never on the command line)"},
				{Name: "key-file", Kind: KindString, Usage: "read the key from this file's first line"},
			},
			Example: "linker assistant set-key --provider anthropic --key - < key.txt",
			Run: func(ctx context.Context, e *Env) (any, error) {
				var stdinUsed bool
				key, err := secretInput(e, "key", &stdinUsed)
				if err != nil {
					return nil, err
				}
				if key == nil {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "no key given", Suggestion: "pass --key - (stdin) or --key-file <file>"}
				}
				return do[api.Change](ctx, e, http.MethodPost, "/v1/assistant/key", api.AssistantKey{Provider: e.Str("provider"), Key: *key, DryRun: dry(e)})
			},
			Human: humanChange,
		},
		{
			Noun: "assistant", Verb: "remove-key", DryRun: true, Summary: "forget the saved API key",
			Flags: []FlagSpec{{Name: "provider", Kind: KindString, Required: true, Enum: []string{"anthropic", "openai"}, Usage: "which service's key"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				q := url.Values{"provider": {e.Str("provider")}}
				if dry(e) {
					q.Set("dry_run", "true")
				}
				return do[api.Change](ctx, e, http.MethodDelete, "/v1/assistant/key?"+q.Encode(), nil)
			},
			Human: humanChange,
		},
		{
			Noun: "assistant", Verb: "ask",
			Summary: "ask the assistant and wait for its answer; changes it suggests are proposals you apply with `linker assistant apply`",
			Flags: []FlagSpec{
				{Name: "text", Kind: KindString, Usage: "the question or request"},
				{Name: "file", Kind: KindString, Usage: "read it from a file (- for stdin)"},
				{Name: "conversation", Kind: KindString, Usage: "continue this conversation (its id from the last answer or `linker assistant list`)"},
				{Name: "lang", Kind: KindString, Enum: []string{"", "en", "zh", "zh-TW"}, Usage: "answer in this language (default en)"},
			},
			Example: `linker assistant ask --text "why does github.com go through Proxy?"`,
			Run:     askAssistant, Human: humanAsk,
		},
		{
			Noun: "assistant", Verb: "list", Summary: "the assistant's conversations, newest first (kept 30 days, at most 50)",
			Run: get[[]api.AssistantConversationInfo]("/v1/assistant/conversations"),
			Human: func(w io.Writer, v any) {
				list := v.([]api.AssistantConversationInfo)
				if len(list) == 0 {
					fmt.Fprintln(w, "no conversations")
				}
				for _, c := range list {
					extra := ""
					if c.Pending > 0 {
						extra = fmt.Sprintf(" (%d waiting)", c.Pending)
					}
					fmt.Fprintf(w, "%s  %s  %s%s\n", c.ID, c.UpdatedAt.Local().Format("2006-01-02 15:04"), c.Title, extra)
				}
			},
		},
		{
			Noun: "assistant", Verb: "get", Summary: "one conversation with all its steps and proposals",
			Flags: []FlagSpec{{Name: "id", Kind: KindString, Required: true, Usage: "from `linker assistant list`"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				var c api.AssistantConversation
				err := call(ctx, e, http.MethodGet, "/v1/assistant/conversations/"+url.PathEscape(e.Str("id")), nil, &c)
				return askResult{Conversation: c.ID, Events: c.Events}, err
			},
			Human: humanAsk,
		},
		{
			Noun: "assistant", Verb: "remove", DryRun: false, Summary: "delete a conversation (--id all: every one)",
			Flags: []FlagSpec{{Name: "id", Kind: KindString, Required: true, Usage: "from `linker assistant list`, or all"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.AssistantRemoved](ctx, e, http.MethodDelete, "/v1/assistant/conversations/"+url.PathEscape(e.Str("id")), nil)
			},
		},
		{
			Noun: "assistant", Verb: "cancel", Summary: "stop the answer being written in a conversation",
			Flags: []FlagSpec{{Name: "id", Kind: KindString, Required: true, Usage: "the conversation"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[map[string]bool](ctx, e, http.MethodPost, "/v1/assistant/conversations/"+url.PathEscape(e.Str("id"))+"/cancel", nil)
			},
		},
		{
			Noun: "assistant", Verb: "apply", DryRun: true,
			Summary: "apply a change the assistant proposed, exactly as previewed (a recovery point is saved first for profile changes)",
			Flags:   []FlagSpec{{Name: "proposal", Kind: KindString, Required: true, Usage: "the proposal's id (p-…)"}},
			Example: "linker assistant apply --proposal p-0a1b2c3d4e5f",
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.AssistantApplied](ctx, e, http.MethodPost, "/v1/assistant/proposals/"+url.PathEscape(e.Str("proposal"))+"/apply", api.AssistantApply{DryRun: dry(e)})
			},
			Human: func(w io.Writer, v any) {
				a := v.(api.AssistantApplied)
				humanProposal(w, a.Proposal)
				if a.Proposal.BackupID != "" {
					fmt.Fprintf(w, "  undo: linker profile restore --backup %s\n", a.Proposal.BackupID)
				}
			},
		},
		{
			Noun: "assistant", Verb: "reject", Summary: "decline a change the assistant proposed (it is told at your next message)",
			Flags: []FlagSpec{{Name: "proposal", Kind: KindString, Required: true, Usage: "the proposal's id (p-…)"}},
			Run: func(ctx context.Context, e *Env) (any, error) {
				return do[api.AssistantProposal](ctx, e, http.MethodPost, "/v1/assistant/proposals/"+url.PathEscape(e.Str("proposal"))+"/reject", nil)
			},
			Human: func(w io.Writer, v any) { humanProposal(w, v.(api.AssistantProposal)) },
		},
	}
}
