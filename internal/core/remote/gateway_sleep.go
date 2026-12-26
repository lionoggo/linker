package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/power"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

func (c *Client) KeepGatewayLid(ctx context.Context) (core.GatewayLidLease, error) {
	ctx, cancel := context.WithCancel(ctx)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://helper/gateway-sleep", bytes.NewBufferString(`{"enabled":true}`))
	if err != nil {
		cancel()
		return nil, err
	}
	// Bound the handshake, not the lifetime of the connection-owned hold.
	timer := time.AfterFunc(5*time.Second, cancel)
	resp, err := c.hc.Do(r)
	if err != nil {
		timer.Stop()
		cancel()
		return nil, err
	}
	var state power.LidState
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		timer.Stop()
		cancel()
		return nil, core.ErrHelperTooOld
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		timer.Stop()
		cancel()
		return nil, fmt.Errorf("gateway sleep: HTTP %d: %s", resp.StatusCode, b)
	}
	err = json.NewDecoder(resp.Body).Decode(&state)
	if !timer.Stop() || err != nil {
		resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("gateway sleep handshake: %v", err)
	}
	id, parseErr := strconv.ParseUint(resp.Header.Get("Linker-Sleep-Lease"), 10, 64)
	if parseErr != nil || id == 0 {
		resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("gateway sleep: missing lease identity")
	}
	l := &sleepLease{id: id, client: c, cancel: cancel, body: resp.Body, done: make(chan struct{}), state: state}
	go func() { _, _ = io.Copy(io.Discard, resp.Body); resp.Body.Close(); close(l.done) }()
	return l, nil
}

type sleepLease struct {
	client *Client
	cancel context.CancelFunc
	body   io.ReadCloser
	done   chan struct{}
	state  power.LidState
	once   sync.Once
	mu     sync.Mutex
	id     uint64
	err    error
}

func (l *sleepLease) State() power.LidState { return l.state }
func (l *sleepLease) Done() <-chan struct{} { return l.done }
func (l *sleepLease) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.once.Do(func() { l.cancel(); l.body.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://helper/gateway-sleep", bytes.NewBufferString(`{"enabled":false}`))
	if err != nil {
		return err
	}
	r.Header.Set("Linker-Sleep-Lease", strconv.FormatUint(l.id, 10))
	resp, err := l.client.hc.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sleep recovery: HTTP %s", resp.Status)
	}
	return nil
}

var _ core.GatewayLidKeeper = (*Client)(nil)

func (c *Client) GatewayPowerHealth(ctx context.Context) (core.GatewayPowerHealth, error) {
	var i infoResp
	err := c.call(ctx, "/info", nil, &i)
	if err == nil {
		c.sleep.Store(&i.Sleep)
	}
	return core.GatewayPowerHealth{Running: i.Running, Identity: i.Linker + "/" + i.Revision + "/" + i.Boot, Sleep: i.Sleep}, err
}

func (c *Client) GatewaySleepState() power.LidState {
	if p := c.sleep.Load(); p != nil {
		return *p
	}
	return power.LidState{}
}
