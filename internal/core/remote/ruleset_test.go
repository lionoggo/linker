package remote

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

// updateCore is a core whose UpdateRuleSet is a function.
type updateCore struct {
	identityCore
	update func(ctx context.Context, tag, format string, size int64, body io.Reader) error
}

func (c updateCore) UpdateRuleSet(ctx context.Context, tag, format string, size int64, body io.Reader) error {
	return c.update(ctx, tag, format, size, body)
}

// unread fails the test when the client sends it.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the contents were sent")
	return 0, io.EOF
}

func TestUpdateRuleSetOverTheSocket(t *testing.T) {
	const tag = "set-我的 list&format=source"
	content := strings.Repeat("rules ", 100_000)
	c := serve(t, Handler(updateCore{update: func(_ context.Context, gotTag, format string, size int64, body io.Reader) error {
		b, err := io.ReadAll(body)
		if err != nil || gotTag != tag || format != "binary" || size != int64(len(content)) || string(b) != content {
			return fmt.Errorf("got %q %q, %d of %d bytes: %v", gotTag, format, len(b), size, err)
		}
		return nil
	}}))
	for range 3 { // on one connection
		if err := c.UpdateRuleSet(t.Context(), tag, "binary", int64(len(content)), strings.NewReader(content)); err != nil {
			t.Fatal(err)
		}
	}
}

// Every reason keeps its code across the socket.
func TestUpdateRuleSetErrorsKeepTheirCode(t *testing.T) {
	var answer error
	c := serve(t, Handler(updateCore{update: func(_ context.Context, _, _ string, _ int64, body io.Reader) error {
		_, _ = io.Copy(io.Discard, body)
		return answer
	}}))
	for _, code := range []string{core.RuleSetUnknown, core.RuleSetFixed, core.RuleSetRefused, core.RuleSetTooLarge, core.RuleSetUnconfirmed} {
		answer = fmt.Errorf("wrapped: %w", &core.RuleSetError{Code: code, Detail: "why " + code})
		err := c.UpdateRuleSet(t.Context(), "a", "binary", 3, strings.NewReader("abc"))
		var re *core.RuleSetError
		if !errors.As(err, &re) || re.Code != code || !strings.Contains(re.Detail, "why "+code) {
			t.Errorf("%s arrived as %#v", code, err)
		}
	}
	answer = core.ErrNotRunning
	if err := c.UpdateRuleSet(t.Context(), "a", "binary", 3, strings.NewReader("abc")); !errors.Is(err, core.ErrNotRunning) {
		t.Errorf("not running arrived as %v", err)
	}
}

// A Helper from before the request is told apart from a network error, and
// one that refuses a rule set at once is not sent its contents.
func TestUpdateRuleSetRefusedBeforeTheContents(t *testing.T) {
	old := serve(t, http.NewServeMux())
	if err := old.UpdateRuleSet(t.Context(), "a", "binary", 1<<20, unread{t}); !errors.Is(err, core.ErrRuleSetUpdateUnsupported) {
		t.Errorf("older Helper: %v", err)
	}
	if err := serve(t, Handler(identityCore{})).UpdateRuleSet(t.Context(), "a", "binary", 1<<20, unread{t}); err == nil {
		t.Error("a core that cannot update said it did")
	}
	c := serve(t, Handler(updateCore{update: func(context.Context, string, string, int64, io.Reader) error {
		return &core.RuleSetError{Code: core.RuleSetUnknown, Detail: "no such rule set"}
	}}))
	var re *core.RuleSetError
	if err := c.UpdateRuleSet(t.Context(), "a", "binary", 1<<20, unread{t}); !errors.As(err, &re) || re.Code != core.RuleSetUnknown {
		t.Errorf("unknown set: %v", err)
	}
	if err := c.UpdateRuleSet(t.Context(), "a", "binary", core.MaxInputBytes+1, unread{t}); !errors.As(err, &re) || re.Code != core.RuleSetTooLarge {
		t.Errorf("too large: %v", err)
	}
}

// raw sends head and the start of a body itself and returns the answer's
// status line.
func raw(t *testing.T, c *Client, head, body string) (string, time.Duration) {
	t.Helper()
	conn, err := net.Dial("unix", c.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	start := time.Now()
	fmt.Fprintf(conn, "POST /ruleset/update?tag=a&format=binary HTTP/1.1\r\nHost: h\r\n%s\r\n\r\n%s", head, body)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(line), time.Since(start)
}

func setReceiveTimeout(t *testing.T, d time.Duration) {
	old := ruleSetReceiveTimeout
	ruleSetReceiveTimeout = d
	t.Cleanup(func() { ruleSetReceiveTimeout = old })
}

// A client that stops sending is given up on, and one that is refused gets
// its answer without the rest of its body.
func TestUpdateRuleSetDoesNotWaitForASlowClient(t *testing.T) {
	setReceiveTimeout(t, 200*time.Millisecond)
	failed := make(chan error, 1)
	c := serve(t, Handler(updateCore{update: func(_ context.Context, _, _ string, _ int64, body io.Reader) error {
		_, err := io.Copy(io.Discard, body)
		failed <- err
		return err
	}}))
	if status, took := raw(t, c, "Content-Length: 1000", "abc"); !strings.Contains(status, "500") || took < 200*time.Millisecond || took > 3*time.Second {
		t.Errorf("answered %q after %v", status, took)
	}
	var ne net.Error
	if err := <-failed; !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("the Helper saw %v, want a timeout", err)
	}
	refusing := serve(t, Handler(updateCore{update: func(context.Context, string, string, int64, io.Reader) error { return errors.New("no") }}))
	if status, took := raw(t, refusing, "Content-Length: 1000", "abc"); !strings.Contains(status, "500") || took > time.Second {
		t.Errorf("refused: %q after %v", status, took)
	}
	if status, _ := raw(t, refusing, "Transfer-Encoding: chunked", "3\r\nabc\r\n"); !strings.Contains(status, "500") {
		t.Errorf("without a length: %q", status)
	}
}

// The time to send the contents does not count the time the core takes to
// load them.
func TestUpdateRuleSetWaitsForTheCore(t *testing.T) {
	setReceiveTimeout(t, 100*time.Millisecond)
	c := serve(t, Handler(updateCore{update: func(ctx context.Context, _, _ string, _ int64, body io.Reader) error {
		if _, err := io.Copy(io.Discard, body); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
			return nil
		}
	}}))
	if err := c.UpdateRuleSet(t.Context(), "a", "binary", 3, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
}
