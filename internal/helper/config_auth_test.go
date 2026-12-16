package helper

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core/remote"
)

type testConfigPeer struct {
	name   string
	closes atomic.Int32
}

func (p *testConfigPeer) close() {
	if p.closes.Add(1) != 1 {
		panic("peer closed more than once")
	}
}
func authenticatedTestContext(t *testing.T, name string) (context.Context, *configAuth, *testConfigPeer) {
	t.Helper()
	auth := newConfigAuth()
	peer := &testConfigPeer{name: name}
	if err := auth.complete(peer); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(auth.close)
	return context.WithValue(context.Background(), configAuthKey{}, auth), auth, peer
}
func TestConfigAuthRejectsPendingFailedMissingAndClosedBeforeIO(t *testing.T) {
	for _, operation := range []string{"check", "start"} {
		for _, kind := range []string{"missing", "nil", "pending", "failed", "closed", "canceled"} {
			t.Run(operation+"/"+kind, func(t *testing.T) {
				ctx := context.Background()
				auth := newConfigAuth()
				defer auth.close()
				switch kind {
				case "missing":
				case "nil":
					ctx = context.WithValue(ctx, configAuthKey{}, (*configAuth)(nil))
				case "pending":
					ctx = context.WithValue(ctx, configAuthKey{}, auth)
				case "failed":
					auth.fail()
					ctx = context.WithValue(ctx, configAuthKey{}, auth)
				case "closed":
					if err := auth.complete(&testConfigPeer{}); err != nil {
						t.Fatal(err)
					}
					auth.close()
					ctx = context.WithValue(ctx, configAuthKey{}, auth)
				case "canceled":
					ctx, _, _ = authenticatedTestContext(t, "canceled")
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					cancel()
				}
				var ioCalls atomic.Int32
				f := &filtered{home: t.TempDir(), dir: t.TempDir(), flush: func() {}, Core: &fakeCore{}, requireConfigAuth: true, prepare: func(context.Context, []byte) (preparedConfig, error) { ioCalls.Add(1); return preparedConfig{}, nil }}
				var err error
				if operation == "check" {
					err = f.CheckContext(ctx, []byte(`{}`))
				} else {
					err = f.StartContext(ctx, []byte(`{}`))
				}
				if err == nil || ioCalls.Load() != 0 {
					t.Fatalf("unauthenticated input reached preparation: err=%v calls=%d", err, ioCalls.Load())
				}
				if err = f.Check([]byte(`{}`)); err == nil {
					t.Fatal("legacy Core call bypassed required identity")
				}
			})
		}
	}
}
func TestConfigAuthCompletionAndLeaseOwnership(t *testing.T) {
	auth := newConfigAuth()
	peer := &testConfigPeer{name: "owner"}
	if err := auth.complete(peer); err != nil {
		t.Fatal(err)
	}
	other := &testConfigPeer{name: "replacement"}
	if err := auth.complete(other); err == nil || other.closes.Load() != 1 {
		t.Fatal("identity could be replaced or rejection leaked")
	}
	ctx, release, err := leaseConfigContext(context.WithValue(context.Background(), configAuthKey{}, auth), true)
	if err != nil {
		t.Fatal(err)
	}
	auth.close()
	auth.close()
	if peer.closes.Load() != 0 {
		t.Fatal("connection close invalidated an active lease")
	}
	if _, err := leaseConfigContextResult(auth); err == nil {
		t.Fatal("closed connection issued a new lease")
	}
	if got, err := configPeerFromContext(ctx); err != nil || got != peer {
		t.Fatal("active lease lost its peer", err)
	}
	release()
	release()
	if peer.closes.Load() != 1 {
		t.Fatal("last lease did not close the peer exactly once")
	}
	if _, err := configPeerFromContext(ctx); err == nil {
		t.Fatal("released lease remained usable")
	}
	late := &testConfigPeer{}
	if err := auth.complete(late); err == nil || late.closes.Load() != 1 {
		t.Fatal("late completion leaked a resource")
	}
	var zero configAuth
	bad := &testConfigPeer{}
	if err := zero.complete(bad); err == nil || bad.closes.Load() != 1 {
		t.Fatal("zero-value state acquired authority")
	}
	var nilPeer *testConfigPeer
	if err := newConfigAuth().complete(nilPeer); err == nil {
		t.Fatal("typed nil peer authenticated")
	}
}
func leaseConfigContextResult(auth *configAuth) (func(), error) {
	_, release, err := leaseConfigContext(context.WithValue(context.Background(), configAuthKey{}, auth), true)
	return release, err
}

func TestConfigAuthCloseRacesCompletionAndLeases(t *testing.T) {
	for i := 0; i < 100; i++ {
		auth := newConfigAuth()
		peer := &testConfigPeer{}
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); <-start; _ = auth.complete(peer) }()
		go func() { defer wg.Done(); <-start; auth.close() }()
		go func() {
			defer wg.Done()
			<-start
			if lease, err := auth.acquire(); err == nil {
				lease.close()
			}
		}()
		close(start)
		wg.Wait()
		auth.close()
		if peer.closes.Load() != 1 {
			t.Fatal("race leaked peer")
		}
	}
}

func TestConfigRequestsKeepDistinctConnectionIdentities(t *testing.T) {
	ctxA, _, peerA := authenticatedTestContext(t, "A")
	ctxB, _, peerB := authenticatedTestContext(t, "B")
	var calls atomic.Int32
	f := &filtered{home: t.TempDir(), dir: t.TempDir(), flush: func() {}, Core: &fakeCore{}, requireConfigAuth: true, prepare: func(ctx context.Context, data []byte) (preparedConfig, error) {
		peer, err := configPeerFromContext(ctx)
		if err != nil {
			return preparedConfig{}, err
		}
		if peer.(*testConfigPeer).name != string(data) {
			return preparedConfig{}, errors.New("connection identities crossed")
		}
		calls.Add(1)
		return preparedConfig{data: []byte(`{}`)}, nil
	}}
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); errs <- f.CheckContext(ctxA, []byte("A")) }()
		go func() { defer wg.Done(); errs <- f.StartContext(ctxB, []byte("B")) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 40 || peerA.closes.Load() != 0 || peerB.closes.Load() != 0 {
		t.Fatal("lost requests or connection ownership")
	}
}

func TestConfigCancellationDoesNotCloseInFlightPreparation(t *testing.T) {
	for _, operation := range []string{"check", "start"} {
		t.Run(operation, func(t *testing.T) {
			ctx, auth, peer := authenticatedTestContext(t, "owner")
			ctx, cancel := context.WithCancel(ctx)
			entered, proceed := make(chan struct{}), make(chan struct{})
			var once sync.Once
			resume := func() { once.Do(func() { close(proceed) }) }
			defer resume()
			var cleaned atomic.Int32
			f := &filtered{home: t.TempDir(), dir: t.TempDir(), flush: func() {}, Core: &fakeCore{}, requireConfigAuth: true, prepare: func(ctx context.Context, _ []byte) (preparedConfig, error) {
				close(entered)
				<-proceed
				if got, err := configPeerFromContext(ctx); err != nil || got != peer || peer.closes.Load() != 0 {
					return preparedConfig{}, errors.New("active preparation lost peer")
				}
				return preparedConfig{data: []byte(`{}`), release: func() error { cleaned.Add(1); return nil }}, nil
			}}
			done := make(chan error, 1)
			go func() {
				if operation == "check" {
					done <- f.CheckContext(ctx, []byte(`{}`))
				} else {
					done <- f.StartContext(ctx, []byte(`{}`))
				}
			}()
			<-entered
			cancel()
			auth.close()
			if peer.closes.Load() != 0 {
				t.Fatal("cancellation prematurely closed the peer")
			}
			resume()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled preparation dispatched: %v", err)
			}
			if peer.closes.Load() != 1 || cleaned.Load() != 1 || f.Core.Running() {
				t.Fatal("canceled work leaked inputs/peer or activated core")
			}
		})
	}
}

func TestConfigPolicyAndPreparationReceiveSameBorrowedIdentity(t *testing.T) {
	ctx, _, peer := authenticatedTestContext(t, "owner")
	var policyCalls, prepCalls int
	f := &filtered{home: t.TempDir(), dir: t.TempDir(), flush: func() {}, Core: &fakeCore{}, requireConfigAuth: true, authorizeConfig: func(ctx context.Context, _ []byte) error {
		got, err := configPeerFromContext(ctx)
		if err != nil || got != peer {
			return errConfigAuth
		}
		policyCalls++
		return nil
	}, prepare: func(ctx context.Context, _ []byte) (preparedConfig, error) {
		got, err := configPeerFromContext(ctx)
		if err != nil || got != peer {
			return preparedConfig{}, errConfigAuth
		}
		prepCalls++
		return preparedConfig{data: []byte(`{}`)}, nil
	}}
	if err := f.CheckContext(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.StartContext(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if policyCalls != 2 || prepCalls != 2 {
		t.Fatal("Check/Start did not independently authorize and prepare")
	}
	f.authorizeConfig = func(context.Context, []byte) error { return errors.New("policy denied") }
	if err := f.CheckContext(ctx, nil); err == nil || prepCalls != 2 {
		t.Fatal("policy denial reached file preparation")
	}
}

type testConfigListener struct {
	net.Listener
	last chan *configAuthConn
	peer *testConfigPeer
}

func (l *testConfigListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	wrapped := newConfigAuthConn(c)
	if l.peer != nil {
		_ = wrapped.auth.complete(l.peer)
	}
	l.last <- wrapped
	return wrapped, nil
}
func TestConfigHTTPConnContextAndServerClose(t *testing.T) {
	entered, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	resume := func() { once.Do(func() { close(proceed) }) }
	peer := &testConfigPeer{name: "trusted transport"}
	var observed string
	f := &filtered{home: t.TempDir(), dir: t.TempDir(), flush: func() {}, Core: &fakeCore{}, requireConfigAuth: true, prepare: func(ctx context.Context, _ []byte) (preparedConfig, error) {
		identity, err := configPeerFromContext(ctx)
		if err != nil {
			return preparedConfig{}, err
		}
		observed = identity.(*testConfigPeer).name
		close(entered)
		<-proceed
		if peer.closes.Load() != 0 {
			return preparedConfig{}, errors.New("server shutdown closed in-flight identity")
		}
		return preparedConfig{data: []byte(`{}`)}, nil
	}}
	server := httptest.NewUnstartedServer(remote.Handler(f))
	listener := &testConfigListener{Listener: server.Listener, last: make(chan *configAuthConn, 1), peer: peer}
	server.Listener = listener
	server.Config.ConnContext = configConnContext
	server.Start()
	defer func() { resume(); server.Close() }()
	// The body is the existing N-1 wire shape. A caller-supplied identity/header
	// has no authority; the only usable peer comes from the accepted connection.
	body := fmt.Sprintf(`{"Config":%q,"OwnerSID":"forged"}`, base64.StdEncoding.EncodeToString([]byte(`{}`)))
	req, _ := http.NewRequest("POST", server.URL+"/check", bytes.NewBufferString(body))
	req.Header.Set("X-Owner-SID", "forged")
	done := make(chan error, 1)
	go func() {
		resp, err := server.Client().Do(req)
		if resp != nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("HTTP context did not reach preparation")
	}
	conn := <-listener.last
	_ = server.Config.Close() // cancels HTTP ctx and closes the connection
	if peer.closes.Load() != 0 {
		t.Fatal("server close prematurely destroyed a borrowed peer")
	}
	resume()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not finish")
	}
	// The handler can finish after the client sees the closed socket.
	deadline := time.Now().Add(5 * time.Second)
	for peer.closes.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if observed != "trusted transport" || peer.closes.Load() != 1 {
		t.Fatal("wrong identity or leaked resource")
	}
	_ = conn.Close()
}

func TestConfigHTTPRejectsMissingAndPendingIdentityBeforePreparation(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(fmt.Sprint(pending), func(t *testing.T) {
			var calls atomic.Int32
			f := &filtered{home: t.TempDir(), dir: t.TempDir(), flush: func() {}, Core: &fakeCore{}, requireConfigAuth: true, prepare: func(context.Context, []byte) (preparedConfig, error) { calls.Add(1); return preparedConfig{}, nil }}
			server := httptest.NewUnstartedServer(remote.Handler(f))
			server.Config.ConnContext = configConnContext
			if pending {
				server.Listener = &testConfigListener{Listener: server.Listener, last: make(chan *configAuthConn, 2)}
			}
			server.Start()
			defer server.Close()
			for _, path := range []string{"/check", "/start"} {
				resp, err := server.Client().Post(server.URL+path, "application/json", bytes.NewBufferString(`{"Config":"e30=","OwnerSID":"forged"}`))
				if err != nil {
					t.Fatal(err)
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode != 500 {
					t.Fatal("unverified HTTP connection allowed config")
				}
			}
			if calls.Load() != 0 {
				t.Fatal("unverified HTTP connection reached file preparation")
			}
		})
	}
}

func TestConfigCanceledQueuedRequestDoesNotPrepare(t *testing.T) {
	ctx, auth, peer := authenticatedTestContext(t, "queued")
	ctx, cancel := context.WithCancel(ctx)
	var calls atomic.Int32
	f := &filtered{home: t.TempDir(), dir: t.TempDir(), flush: func() {}, Core: &fakeCore{}, requireConfigAuth: true, prepare: func(context.Context, []byte) (preparedConfig, error) { calls.Add(1); return preparedConfig{}, nil }}
	f.mu.Lock()
	var unlock sync.Once
	release := func() { unlock.Do(f.mu.Unlock) }
	defer release()
	done := make(chan error, 1)
	go func() { done <- f.CheckContext(ctx, nil) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		auth.mu.Lock()
		refs := auth.refs
		auth.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("request did not borrow its identity")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	auth.close()
	if peer.closes.Load() != 0 {
		t.Fatal("queued operation lost its resource before returning")
	}
	release()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("canceled queued request proceeded", err)
	}
	if calls.Load() != 0 || peer.closes.Load() != 1 {
		t.Fatal("queued cancellation reached I/O or leaked identity")
	}
}

type heldConfigCore struct {
	fakeCore
	mode             string
	entered, proceed chan struct{}
	peer             *testConfigPeer
}

func (c *heldConfigCore) hold() error {
	close(c.entered)
	<-c.proceed
	if c.peer.closes.Load() != 0 {
		return errors.New("legacy core call lost borrowed identity")
	}
	return nil
}
func (c *heldConfigCore) Check([]byte) error {
	if c.mode == "check" {
		return c.hold()
	}
	return nil
}
func (c *heldConfigCore) Start([]byte) error {
	if c.mode == "start" {
		return c.hold()
	}
	return nil
}
func TestConfigLeaseCoversNonCancelableCoreCalls(t *testing.T) {
	for _, mode := range []string{"check", "start"} {
		t.Run(mode, func(t *testing.T) {
			ctx, auth, peer := authenticatedTestContext(t, "core")
			ctx, cancel := context.WithCancel(ctx)
			c := &heldConfigCore{mode: mode, entered: make(chan struct{}), proceed: make(chan struct{}), peer: peer}
			var once sync.Once
			resume := func() { once.Do(func() { close(c.proceed) }) }
			defer resume()
			f := &filtered{home: t.TempDir(), dir: t.TempDir(), flush: func() {}, Core: c, requireConfigAuth: true, prepare: func(context.Context, []byte) (preparedConfig, error) { return preparedConfig{data: []byte(`{}`)}, nil }}
			done := make(chan error, 1)
			go func() {
				if mode == "check" {
					done <- f.CheckContext(ctx, nil)
				} else {
					done <- f.StartContext(ctx, nil)
				}
			}()
			<-c.entered
			cancel()
			auth.close()
			if peer.closes.Load() != 0 {
				t.Fatal("connection close invalidated in-flight Core operation")
			}
			resume()
			err := <-done
			if mode == "check" && !errors.Is(err, context.Canceled) {
				t.Fatal("read-only check lost cancellation", err)
			}
			if mode == "start" && err != nil {
				t.Fatal("completed activation misreported as a canceled transaction", err)
			}
			if peer.closes.Load() != 1 {
				t.Fatal("Core completion did not release last reference")
			}
		})
	}
}

func TestExplicitPendingConnectionCannotFallBackToLegacyPolicy(t *testing.T) {
	auth := newConfigAuth()
	defer auth.close()
	ctx := context.WithValue(context.Background(), configAuthKey{}, auth)
	f := &filtered{home: t.TempDir(), dir: t.TempDir(), flush: func() {}, Core: &fakeCore{}, prepare: func(context.Context, []byte) (preparedConfig, error) {
		t.Fatal("pending peer fell back to legacy preparation")
		return preparedConfig{}, nil
	}}
	if err := f.CheckContext(ctx, nil); err == nil {
		t.Fatal("pending peer fell back to legacy policy")
	}
}

func TestConfigCancellationDuringPolicyDoesNotReachPreparation(t *testing.T) {
	ctx, _, _ := authenticatedTestContext(t, "policy")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	f := &filtered{Core: &fakeCore{}, home: t.TempDir(), dir: t.TempDir(), flush: func() {}, requireConfigAuth: true, authorizeConfig: func(context.Context, []byte) error { cancel(); return nil }, prepare: func(context.Context, []byte) (preparedConfig, error) {
		t.Fatal("canceled policy reached preparation")
		return preparedConfig{}, nil
	}}
	if err := f.CheckContext(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("policy cancellation ignored", err)
	}
}
