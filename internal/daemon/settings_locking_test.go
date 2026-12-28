package daemon

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/sysproxy"
)

type blockingProxy struct {
	nopProxy
	getStarted     chan struct{}
	getRelease     chan struct{}
	enableStarted  chan struct{}
	enableRelease  chan struct{}
	disableStarted chan struct{}
	disableRelease chan struct{}
}

func (proxy *blockingProxy) Get() (sysproxy.Status, error) {
	if proxy.getStarted != nil {
		proxy.getStarted <- struct{}{}
	}
	if proxy.getRelease != nil {
		<-proxy.getRelease
	}
	return sysproxy.Status{}, nil
}

func (proxy *blockingProxy) Enable(string, int) error {
	if proxy.enableStarted != nil {
		proxy.enableStarted <- struct{}{}
	}
	if proxy.enableRelease != nil {
		<-proxy.enableRelease
	}
	return nil
}

func (proxy *blockingProxy) Disable() error {
	if proxy.disableStarted != nil {
		proxy.disableStarted <- struct{}{}
	}
	if proxy.disableRelease != nil {
		<-proxy.disableRelease
	}
	return nil
}

type blockingRunningCore struct {
	fakeCore
	block   atomic.Bool
	started chan struct{}
	release chan struct{}
}

func (blocking *blockingRunningCore) Running() bool {
	if blocking.block.Load() {
		blocking.started <- struct{}{}
		<-blocking.release
	}
	return blocking.fakeCore.Running()
}

func waitForSignal(t *testing.T, signal <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func assertSettingsReturns(t *testing.T, service *Service, while string) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		_ = service.Settings()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("Settings stayed blocked while %s", while)
	}
}

func waitError(t *testing.T, result <-chan error) {
	t.Helper()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("operation did not finish")
	}
}

func TestStatusProxyReadDoesNotHoldProfileLock(t *testing.T) {
	var coreOn bool
	releaseChannel := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseChannel) }) }
	defer release()
	proxy := &blockingProxy{getStarted: make(chan struct{}, 1), getRelease: releaseChannel}
	service, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &coreOn}, SystemProxy: proxy})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan api.Status, 1)
	go func() { done <- service.Status() }()
	waitForSignal(t, proxy.getStarted, "system proxy status read")
	assertSettingsReturns(t, service, "Status is reading the system proxy")
	release()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Status did not finish")
	}
}

func TestStatusAndLANCoreProbeDoNotHoldProfileLock(t *testing.T) {
	for _, testCase := range []struct {
		name string
		run  func(*Service)
	}{
		{name: "Status", run: func(service *Service) { _ = service.Status() }},
		{name: "LAN", run: func(service *Service) { _, _ = service.LAN(false) }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			coreOn := true
			core := &blockingRunningCore{
				fakeCore: fakeCore{on: &coreOn},
				started:  make(chan struct{}, 1),
				release:  make(chan struct{}),
			}
			service, err := New(Config{Home: t.TempDir(), Core: core, SystemProxy: nopProxy{}})
			if err != nil {
				t.Fatal(err)
			}
			core.block.Store(true)
			var releaseOnce sync.Once
			release := func() {
				core.block.Store(false)
				releaseOnce.Do(func() { close(core.release) })
			}
			defer release()
			done := make(chan struct{}, 1)
			go func() {
				testCase.run(service)
				done <- struct{}{}
			}()
			waitForSignal(t, core.started, "core running probe")
			assertSettingsReturns(t, service, testCase.name+" is probing the core")
			release()
			waitForSignal(t, done, testCase.name)
		})
	}
}

func TestProxyMutationsDoNotHoldProfileLock(t *testing.T) {
	t.Run("SetSystemProxy", func(t *testing.T) {
		coreOn := false
		releaseChannel := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseChannel) }) }
		defer release()
		proxy := &blockingProxy{enableStarted: make(chan struct{}, 1), enableRelease: releaseChannel}
		service, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &coreOn}, SystemProxy: proxy})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := service.SetSystemProxy(api.SystemProxyRequest{Enabled: true})
			done <- err
		}()
		waitForSignal(t, proxy.enableStarted, "system proxy enable")
		assertSettingsReturns(t, service, "SetSystemProxy is enabling the system proxy")
		release()
		waitError(t, done)
	})

	t.Run("Start", func(t *testing.T) {
		coreOn := false
		releaseChannel := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseChannel) }) }
		defer release()
		proxy := &blockingProxy{enableStarted: make(chan struct{}, 1), enableRelease: releaseChannel}
		service, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &coreOn}, SystemProxy: proxy})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := service.Start(api.StartRequest{SystemProxy: true})
			done <- err
		}()
		waitForSignal(t, proxy.enableStarted, "system proxy enable")
		assertSettingsReturns(t, service, "Start is enabling the system proxy")
		release()
		waitError(t, done)
	})

	t.Run("Stop", func(t *testing.T) {
		coreOn := true
		releaseChannel := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseChannel) }) }
		defer release()
		proxy := &blockingProxy{disableStarted: make(chan struct{}, 1), disableRelease: releaseChannel}
		service, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &coreOn}, SystemProxy: proxy})
		if err != nil {
			t.Fatal(err)
		}
		service.mu.Lock()
		service.st.SystemProxy = true
		service.mu.Unlock()
		done := make(chan error, 1)
		go func() {
			_, err := service.Stop()
			done <- err
		}()
		waitForSignal(t, proxy.disableStarted, "system proxy disable")
		assertSettingsReturns(t, service, "Stop is disabling the system proxy")
		release()
		waitError(t, done)
	})

	t.Run("ListenChange", func(t *testing.T) {
		coreOn := false
		releaseChannel := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseChannel) }) }
		defer release()
		proxy := &blockingProxy{enableStarted: make(chan struct{}, 1), enableRelease: releaseChannel}
		service, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &coreOn}, SystemProxy: proxy})
		if err != nil {
			t.Fatal(err)
		}
		service.mu.Lock()
		service.st.SystemProxy = true
		service.mu.Unlock()
		listen := "127.0.0.1:17997"
		done := make(chan error, 1)
		go func() {
			_, err := service.PatchSettings(api.SettingsPatch{Listen: &listen})
			done <- err
		}()
		waitForSignal(t, proxy.enableStarted, "system proxy retarget")
		assertSettingsReturns(t, service, "a listen change is updating the system proxy")
		release()
		waitError(t, done)
	})
}

func TestExplicitDefaultNetworkSettingsDoNotReload(t *testing.T) {
	home := t.TempDir()
	initial := profile.Default()
	initial.Listen = "127.0.0.1:17996"
	initial.IPv6 = ptrTo(true)
	initial.TUNStack = profile.TUNStackMixed
	initial.TUNStrictRoute = ptrTo(true)
	if err := initial.Save(filepath.Join(home, "profile.yaml")); err != nil {
		t.Fatal(err)
	}
	coreOn := false
	var starts int
	service, err := New(Config{Home: home, Core: countingCore{fakeCore: fakeCore{on: &coreOn}, n: &starts}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	profilePath := filepath.Join(home, "profile.yaml")
	before, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	revision, startCount := service.rev, starts

	level := "debug"
	if _, err := service.PatchSettings(api.SettingsPatch{LogLevel: &level}); err != nil {
		t.Fatal(err)
	}
	current := service.Settings()
	if _, err := service.SetSettings(current); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	if service.rev != revision || starts != startCount || !bytes.Equal(before, after) || !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
		t.Fatalf("explicit defaults were normalized on a local-only save: revision %s -> %s, starts %d -> %d",
			revision, service.rev, startCount, starts)
	}
}
