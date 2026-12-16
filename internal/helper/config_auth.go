package helper

import (
	"context"
	"errors"
	"net"
	"reflect"
	"sync"
	"sync/atomic"
)

var errConfigAuth = errors.New("helper: authenticated connection required for config operations")

// A peer is supplied only by a trusted accepted-connection authenticator, never
// by request JSON. Its implementation/identity is platform-specific. This PR
// supplies the lifecycle, not native Windows token authentication.
// Ownership transfers to complete, including when completion is rejected.
type configPeer interface{ close() }

type configAuth struct {
	mu            sync.Mutex
	ready, closed bool
	peer          configPeer
	refs          int // one connection owner plus each synchronous config operation
}

func newConfigAuth() *configAuth { return &configAuth{refs: 1} }
func nilConfigPeer(peer configPeer) bool {
	if peer == nil {
		return true
	}
	v := reflect.ValueOf(peer)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	}
	return false
}
func (a *configAuth) complete(peer configPeer) error {
	a.mu.Lock()
	if a.closed || a.ready || a.refs < 1 || nilConfigPeer(peer) {
		a.mu.Unlock()
		if !nilConfigPeer(peer) {
			peer.close()
		}
		return errConfigAuth
	}
	a.ready = true
	a.peer = peer
	a.mu.Unlock()
	return nil
}

// Failure is terminal; a connection cannot replace one verified identity with
// another. Pending/failure states are never usable by a config request.
func (a *configAuth) fail() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.ready && !a.closed {
		a.ready = true
	}
}
func (a *configAuth) close() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	if a.refs == 0 {
		a.mu.Unlock()
		return
	}
	peer := a.dropLocked()
	a.mu.Unlock()
	if peer != nil {
		peer.close()
	}
}
func (a *configAuth) dropLocked() configPeer {
	a.refs--
	if a.refs == 0 {
		peer := a.peer
		a.peer = nil
		return peer
	}
	return nil
}
func (a *configAuth) acquire() (*configLease, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || !a.ready || a.peer == nil {
		return nil, errConfigAuth
	}
	a.refs++
	return &configLease{auth: a, peer: a.peer}, nil
}

type configLease struct {
	auth     *configAuth
	peer     configPeer // immutable while this lease is held
	once     sync.Once
	released atomic.Bool
}

func (l *configLease) close() {
	l.once.Do(func() {
		l.released.Store(true)
		l.auth.mu.Lock()
		peer := l.auth.dropLocked()
		l.auth.mu.Unlock()
		if peer != nil {
			peer.close()
		}
	})
}

type configAuthKey struct{}
type configLeaseKey struct{}

// ConnContext runs before the first read. A future transport may attach a
// pending state here, but must authenticate before exposing bytes to HTTP.
func configConnContext(ctx context.Context, conn net.Conn) context.Context {
	if c, ok := conn.(interface{ configAuthState() *configAuth }); ok {
		return context.WithValue(ctx, configAuthKey{}, c.configAuthState())
	}
	return ctx
}
func leaseConfigContext(ctx context.Context, required bool) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return ctx, nil, err
	}
	auth, present := ctx.Value(configAuthKey{}).(*configAuth)
	if !present && !required {
		return ctx, func() {}, nil
	} // existing Unix peer checks
	if auth == nil {
		return ctx, nil, errConfigAuth
	}
	lease, err := auth.acquire()
	if err != nil {
		return ctx, nil, err
	}
	return context.WithValue(ctx, configLeaseKey{}, lease), lease.close, nil
}

// Borrow only during the synchronous Check/Start policy/preparation call. Do
// not retain the peer, close it, or put it in process-wide Helper options.
func configPeerFromContext(ctx context.Context) (configPeer, error) {
	lease, ok := ctx.Value(configLeaseKey{}).(*configLease)
	if !ok || lease == nil || lease.released.Load() {
		return nil, errConfigAuth
	}
	return lease.peer, nil
}

// Future native authenticators embed this carrier and complete/fail its state
// on a locked thread before their first Read returns any HTTP bytes. Wrapping
// a connection alone does not authenticate it. The default transports are not
// switched to this carrier in this PR.
type configAuthConn struct {
	net.Conn
	auth     *configAuth
	once     sync.Once
	closeErr error
}

func newConfigAuthConn(c net.Conn) *configAuthConn {
	return &configAuthConn{Conn: c, auth: newConfigAuth()}
}
func (c *configAuthConn) configAuthState() *configAuth { return c.auth }
func (c *configAuthConn) Close() error {
	c.once.Do(func() { c.closeErr = c.Conn.Close(); c.auth.close() })
	return c.closeErr
}
