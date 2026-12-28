package remote

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

// tailnetCore is a core with a tailnet of one exit-node peer.
type tailnetCore struct {
	core.Core
	exit    string
	logouts int
}

func (c *tailnetCore) TailnetStatus(context.Context) (core.TailnetStatus, error) {
	return core.TailnetStatus{Policy: "TAILNET", State: core.TailnetRunning, Peers: []core.TailnetPeer{{ID: "n1", DNSName: "exit.tn.test", ExitNodeOption: true}}}, nil
}

func (c *tailnetCore) TailnetSetExitNode(_ context.Context, peer string) error {
	if _, err := core.FindPeer([]core.TailnetPeer{{ID: "n1", DNSName: "exit.tn.test"}}, peer); peer != "" && err != nil {
		return err
	}
	c.exit = peer
	return nil
}

func (c *tailnetCore) TailnetLogout(context.Context) error { c.logouts++; return nil }

func TestTailnetOverTheSocket(t *testing.T) {
	tc := &tailnetCore{}
	c := serve(t, Handler(tc))
	st, err := c.TailnetStatus(t.Context())
	if err != nil || st.State != core.TailnetRunning || len(st.Peers) != 1 || st.Peers[0].Name() != "exit" {
		t.Fatalf("status %+v, %v", st, err)
	}
	if err := c.TailnetSetExitNode(t.Context(), "exit"); err != nil || tc.exit != "exit" {
		t.Fatalf("exit node: %v, %q", err, tc.exit)
	}
	// "No such peer" keeps its kind across the socket.
	err = c.TailnetSetExitNode(t.Context(), "nowhere")
	var pe *core.PeerError
	if !errors.As(err, &pe) || pe.Code != "peer_unknown" || pe.Peer != "nowhere" {
		t.Fatalf("unknown peer: %v", err)
	}
	if err := c.TailnetLogout(t.Context()); err != nil || tc.logouts != 1 {
		t.Fatalf("logout: %v, %d", err, tc.logouts)
	}
}

func TestTailnetUnsupportedCore(t *testing.T) {
	c := serve(t, Handler(histCore{}))
	if _, err := c.TailnetStatus(t.Context()); !errors.Is(err, core.ErrTailnetUnsupported) {
		t.Fatalf("core without a tailnet: %v", err)
	}
}

func TestTailnetOlderHelper(t *testing.T) {
	// A Helper from before the tailnet does not serve the path (404).
	c := serve(t, http.NotFoundHandler())
	if _, err := c.TailnetStatus(t.Context()); !errors.Is(err, core.ErrTailnetUnsupported) {
		t.Fatalf("older Helper: %v", err)
	}
}

func TestWireErrorKeepsKinds(t *testing.T) {
	for _, err := range []error{core.ErrNoTailnet, core.ErrTailnetUnsupported, core.ErrNotRunning} {
		if got := wireError(err).err(); !errors.Is(got, err) {
			t.Errorf("%v came back as %v", err, got)
		}
	}
	if got := wireError(errors.New("boom")).err(); got.Error() != "boom" {
		t.Errorf("plain error: %v", got)
	}
}

// dropCore is a helper-side core with Taildrop and a state store.
type dropCore struct {
	core.Core
	files    map[string]string
	sent     map[string]string
	sentTo   string
	cancel   string
	imported *core.TailnetState
	started  []byte
	startErr error
}

func (c *dropCore) Name() string    { return "drop" }
func (c *dropCore) Version() string { return "1" }
func (c *dropCore) Running() bool   { return c.started != nil }
func (c *dropCore) Start(cfg []byte) error {
	if c.startErr != nil {
		return c.startErr
	}
	c.started = cfg
	return nil
}
func (c *dropCore) SupportsTailnet() bool         { return true }
func (c *dropCore) TaildropDelete(n string) error { delete(c.files, n); return nil }
func (c *dropCore) TaildropCancel(s, n string) error {
	c.cancel = s + "/" + n
	return nil
}

func (c *dropCore) TaildropInbox(context.Context) (core.TaildropInbox, error) {
	var in core.TaildropInbox
	for n, b := range c.files {
		in.Files = append(in.Files, core.TaildropFile{Name: n, Size: int64(len(b)), Sender: "phone"})
	}
	return in, nil
}

func (c *dropCore) TaildropOpen(_ context.Context, n string) (io.ReadCloser, int64, error) {
	b, ok := c.files[n]
	if !ok {
		return nil, 0, os.ErrNotExist
	}
	return io.NopCloser(strings.NewReader(b)), int64(len(b)), nil
}

func (c *dropCore) TaildropSend(_ context.Context, peer, name string, size int64, r io.Reader, _ func(int64)) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if int64(len(b)) != size {
		return errors.New("short")
	}
	c.sentTo, c.sent[name] = peer, string(b)
	return nil
}

func (c *dropCore) StartWithTailnetState(_ context.Context, cfg []byte, st core.TailnetState, forward bool) (string, error) {
	c.imported = &st
	if err := c.Start(cfg); err != nil || !forward {
		return "", err
	}
	return core.ForwardingOn, nil
}
func (c *dropCore) ExportTailnetState(name string) (core.TailnetState, error) {
	return core.TailnetState{Name: name, Generation: 7, Files: map[string][]byte{core.TailnetStateFile: []byte("id")}}, nil
}

func TestTaildropAndStateOverTheSocket(t *testing.T) {
	dc := &dropCore{files: map[string]string{"a.txt": "hello"}, sent: map[string]string{}}
	c := serve(t, Handler(dc))
	if ok, err := c.SupportsTailnetContext(t.Context()); err != nil || !ok {
		t.Fatalf("capability: %v %v", ok, err)
	}
	in, err := c.TaildropInbox(t.Context())
	if err != nil || len(in.Files) != 1 || in.Files[0].Name != "a.txt" {
		t.Fatalf("inbox %+v %v", in, err)
	}
	rc, size, err := c.TaildropOpen(t.Context(), "a.txt")
	if err != nil || size != 5 {
		t.Fatalf("open: %v %d", err, size)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "hello" {
		t.Fatalf("read %q", b)
	}
	if _, _, err := c.TaildropOpen(t.Context(), "nope"); err == nil {
		t.Fatal("open of a missing file")
	}
	var got int64
	if err := c.TaildropSend(t.Context(), "n1", "b.txt", 3, strings.NewReader("abcdef"), func(n int64) { got = n }); err != nil {
		t.Fatal(err)
	}
	if dc.sent["b.txt"] != "abc" || dc.sentTo != "n1" || got != 3 {
		t.Fatalf("sent %v to %q, progress %d", dc.sent, dc.sentTo, got)
	}
	if err := c.TaildropDelete("a.txt"); err != nil || len(dc.files) != 0 {
		t.Fatalf("delete: %v %v", err, dc.files)
	}
	if err := c.TaildropCancel("s1", "c.txt"); err != nil || dc.cancel != "s1/c.txt" {
		t.Fatalf("cancel: %v %q", err, dc.cancel)
	}
	st, err := c.TailnetState(t.Context(), "tailnet")
	if err != nil || st.Generation != 7 || string(st.Files[core.TailnetStateFile]) != "id" {
		t.Fatalf("state: %+v %v", st, err)
	}
	// A failed start (a busy port, retried) keeps the identity for the retry.
	c.SetTailnetState(&core.TailnetState{Name: "tailnet", Generation: 8})
	dc.startErr = errors.New("listen tcp 127.0.0.1:7890: bind: address already in use")
	if err := c.Start([]byte("{}")); err == nil || dc.imported == nil {
		t.Fatalf("failed start: %v %+v", err, dc.imported)
	}
	dc.startErr, dc.imported = nil, nil
	// The identity goes with the next successful start only.
	if err := c.Start([]byte("{}")); err != nil || dc.imported == nil || dc.imported.Generation != 8 {
		t.Fatalf("start with state: %v %+v", err, dc.imported)
	}
	dc.imported = nil
	if err := c.Start([]byte("{}")); err != nil || dc.imported != nil {
		t.Fatalf("state sent twice: %v", err)
	}
	// The desktop gateway's start hands it over too, and still says what
	// became of forwarding.
	c.SetTailnetState(&core.TailnetState{Name: "tailnet", Generation: 9})
	fw, err := c.StartForwarding([]byte("{}"), true)
	if err != nil || fw != core.ForwardingOn || dc.imported == nil || dc.imported.Generation != 9 {
		t.Fatalf("forwarding start with state: %q %v %+v", fw, err, dc.imported)
	}
}

func TestTaildropOlderHelper(t *testing.T) {
	c := serve(t, http.NotFoundHandler())
	if _, _, err := c.TaildropOpen(t.Context(), "a"); !errors.Is(err, core.ErrTailnetUnsupported) {
		t.Fatalf("open: %v", err)
	}
	if _, err := c.TailnetState(t.Context(), "tailnet"); !errors.Is(err, core.ErrTailnetUnsupported) {
		t.Fatalf("state: %v", err)
	}
	if ok, _ := c.SupportsTailnetContext(t.Context()); ok {
		t.Fatal("an older helper supports the tailnet")
	}
}
