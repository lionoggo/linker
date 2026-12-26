package helper

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/chenhg5/linker/internal/power"
	"io"
	"log"
	"net"
	"net/http"
	"runtime"
	"strconv"
)

type sleepOwnerKey struct{}

func sleepOwnerContext(ctx context.Context, c net.Conn, uid int) context.Context {
	peer, err := peerUID(c)
	return context.WithValue(ctx, sleepOwnerKey{}, err == nil && peer == uid)
}

// The only privileged request is a boolean. No command, path, PID or
// pmset argument is accepted from the caller. Only the install owner may
// hold it, and only while this Helper really serves the desktop gateway.
func (f *filtered) gatewaySleep(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "darwin" {
		http.NotFound(w, r)
		return
	}
	if owner, _ := r.Context().Value(sleepOwnerKey{}).(bool); !owner {
		http.Error(w, "gateway sleep requires the Helper owner", http.StatusForbidden)
		return
	}
	var q struct {
		Enabled *bool `json:"enabled"`
	}
	d := json.NewDecoder(io.LimitReader(r.Body, 1024))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || q.Enabled == nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "expected only enabled: true or false", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	if !*q.Enabled {
		id, err := strconv.ParseUint(r.Header.Get("Linker-Sleep-Lease"), 10, 64)
		if err != nil || id == 0 {
			f.mu.Unlock()
			http.Error(w, "missing lease identity", http.StatusBadRequest)
			return
		}
		err = f.sleep.ReleaseID(id)
		f.mu.Unlock()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(power.LidState{})
		return
	}
	if !f.gatewayActive || !f.Core.Running() {
		f.mu.Unlock()
		http.Error(w, "gateway is not active", http.StatusConflict)
		return
	}
	l, err := f.sleep.Acquire()
	f.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if detail := l.State().Detail; detail != "" {
		logSleepRecovery(errors.New(detail))
	}
	defer func() {
		if err := l.Close(); err != nil {
			f.sleepError(err)
		}
	}()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Linker-Sleep-Lease", strconv.FormatUint(l.ID(), 10))
	if err = json.NewEncoder(w).Encode(l.State()); err != nil {
		return
	}
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	} else {
		return
	}
	select {
	case <-r.Context().Done():
	case <-l.Done():
	}
}

func (f *filtered) releaseGatewaySleep() error {
	f.gatewayActive = false
	if f.sleep == nil {
		return nil
	}
	return f.sleep.Restore()
}

func (f *filtered) sleepError(err error) {
	// Recovery records remain on disk; do not hide a failed restoration.
	if err != nil && !errors.Is(err, power.ErrUnsupported) {
		logSleepRecovery(err)
	}
}

func logSleepRecovery(err error) { log.Printf("linker helper: sleep recovery incomplete: %v", err) }

func (f *filtered) GatewaySleepState() power.LidState {
	if f.sleep == nil {
		return power.LidState{}
	}
	return f.sleep.State()
}
