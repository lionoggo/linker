// Command linker-app is the Linker desktop app (Wails v3). The app is the
// daemon: it runs linkerd in-process, serves the UI and its /v1 API to the
// webview without a network port, and also listens on loopback so the
// `linker` CLI and agents can drive the same instance.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/chenhg5/linker/internal/autostart"
	"github.com/chenhg5/linker/internal/cli"
	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/jumplist"
	"github.com/chenhg5/linker/internal/webui"
)

//go:embed build/tray-template.png
var trayIcon []byte

//go:embed build/icon-256.png
var appIcon []byte

// quitForUpdate quits the app so an update can replace it (set once the
// app exists).
var quitForUpdate = func() {}

func main() {
	if handled, err := dispatchHelper(os.Args[1:]); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	home, err := appHome()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	logFile, err := os.OpenFile(home+"/app.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		log.SetOutput(logFile)
	}

	// Restarted by the app itself: wait for the old Linker to quit.
	if err := waitForPrevious(home); err != nil {
		return err
	}
	webkitSandbox()

	// The app comes first: a second launch (Windows and Linux open
	// linker:// links that way) hands its arguments to the running app and
	// exits inside application.New, before anything below reads the daemon
	// file, binds a port or touches the system proxy. Requests wait for
	// the daemon's handler, set once it runs.
	links := &linkHandler{scheme: linkScheme(), clash: newClashLinks(home)}
	jumps := &jumpRunner{}
	// Before any window: the preview app's own taskbar identity (Windows).
	setAppUserModelID()
	var handler atomic.Pointer[http.Handler]
	assets := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := handler.Load(); h != nil {
			(*h).ServeHTTP(w, r)
			return
		}
		http.Error(w, "Linker is starting", http.StatusServiceUnavailable)
	})
	stop := func() {}
	daemonDone := make(chan error, 1)
	var daemonStarted atomic.Bool
	quitting := &quitController{sessionEnding: systemSessionEnding}
	ns := notifications.New()
	app := application.New(application.Options{
		Name:           appName(),
		Services:       []application.Service{application.NewService(ns)},
		Description:    "Agent-friendly proxy client",
		Icon:           appIcon,
		Assets:         application.AssetOptions{Handler: assets},
		SingleInstance: singleInstance(home, links, jumps),
		ShouldQuit:     quitting.shouldQuit,
		// The macOS glass sidebar (nil elsewhere).
		RawMessageHandler: glassMessage,
		// The GTK and Wayland app id: matches dev.linker.app.desktop, so
		// docks show Linker's name and icon for the window.
		// The window may close and be built again later (lightweight mode),
		// or not exist yet (started silently): the app keeps running with
		// no window. Without a tray, closing the window quits (window.go).
		Linux:   application.LinuxOptions{ApplicationID: autostart.Label, DisableQuitOnLastWindowClosed: true},
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyRegular,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		OnShutdown: func() {
			// Stops the core and restores the system proxy.
			if !daemonStarted.Load() {
				return
			}
			stop()
			// A normal quit recovered the network already; a logout or a
			// "Quit Anyway" did not, and must not hang the app.
			select {
			case err := <-daemonDone:
				if err != nil {
					log.Printf("shutdown network recovery: %v", err)
				}
			case <-time.After(8 * time.Second):
				log.Print("shutdown network recovery: timed out")
			}
		},
	})
	// This is the first launch. Started from a jump list task (Windows
	// taskbar) while Linker was not running: Quit has nothing to quit, so
	// stop here, before the daemon, a port or the system proxy; Open is a
	// normal start (the window shows); a mode is a normal start too, and
	// the mode is switched once the daemon and the tray are up.
	if a, ok := jumplist.Parse(os.Args[1:]); ok {
		switch a.Kind {
		case jumplist.KindQuit:
			log.Printf("jump list: quit, but Linker was not running")
			return nil
		case jumplist.KindMode:
			jumps.handle(a)
		}
	}

	// macOS delivers opened links as an event (also at launch); Windows
	// and Linux pass them as an argument, which Wails reports the same way.
	app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(e *application.ApplicationEvent) {
		if u := e.Context().URL(); links.isLink(u) {
			links.handle(u)
		}
	})

	// One daemon per home: if the CLI's daemon (or another app) is running,
	// say so instead of fighting over the profile.
	if c, err := client.New(home); err == nil {
		var st map[string]any
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := c.Do(ctx, http.MethodGet, "/v1/status", nil, &st)
		cancel()
		if err == nil {
			return errors.New("another Linker daemon is already running for " + home + "; quit it (linker daemon) first")
		}
	}

	exe, _ := os.Executable()
	noUpdates := ""
	if isPreview() {
		noUpdates = "a preview build; it is rebuilt, not updated"
	}
	svc, err := daemon.New(daemon.Config{Home: home, Core: cli.DaemonCore(singbox.New(), helperLabel()), AppExe: exe,
		InstallHelper: installHelper, InstallUpdate: updateInstaller(), NoUpdates: noUpdates})
	if err != nil {
		return err
	}
	// Its own log lines go to app.log and to the Logs page.
	quitting.configure(svc.PrepareQuit, func() { application.InvokeAsync(app.Quit) }, func(err error) {
		message := i18n.Pick(systemLang(),
			"Network recovery did not complete. Keep Linker open and retry after fixing the error below, or quit anyway: the system proxy or DNS may then still point at Linker until it opens again.",
			"网络恢复未完成。可以保持 Linker 打开，处理下方错误后重试；也可以仍然退出，但系统代理或 DNS 可能仍指向 Linker，直到再次打开它。",
			"網路恢復未完成。可以保持 Linker 開啟，處理下方錯誤後重試；也可以仍然結束，但系統代理或 DNS 可能仍指向 Linker，直到再次開啟它。")
		log.Printf("quit cancelled: %v", err)
		lang := systemLang()
		application.InvokeAsync(func() {
			d := app.Dialog.Question().SetTitle(appName()).SetMessage(message + "\n\n" + err.Error())
			keep := d.AddButton(i18n.Pick(lang, "Keep Open", "保持打开", "保持開啟"))
			// The way out when recovery keeps failing (an old Helper, a
			// stuck network service): quit without it, as before.
			d.AddButton(i18n.Pick(lang, "Quit Anyway", "仍然退出", "仍然結束")).OnClick(func() {
				log.Print("quit: the person chose to quit without network recovery")
				quitting.allow()
				app.Quit()
			})
			d.SetDefaultButton(keep).SetCancelButton(keep).Show()
		})
	})
	daemon.CaptureLog(svc)
	if err := daemon.KeepCrashOutput(home); err != nil {
		log.Printf("linker: crash log: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	stop = cancel
	ready := make(chan struct{})
	daemonStarted.Store(true)
	go func() {
		daemonDone <- daemon.Run(ctx, svc, daemon.RunOptions{Addr: apiAddr(), Ready: ready})
	}()
	select {
	case <-ready:
	case err := <-daemonDone:
		cancel()
		return fmt.Errorf("daemon: %w", err)
	}
	installCLI()
	registerLinkScheme()

	api := daemon.InProcessHandler(svc)
	ui := webui.Handler()
	var withApp http.Handler = appRoutes(svc, links, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			api.ServeHTTP(w, r)
			return
		}
		ui.ServeHTTP(w, r)
	}))
	handler.Store(&withApp)

	quitForUpdate = func() {
		time.Sleep(300 * time.Millisecond) // let the API answer first
		quitting.allow()                   // update/restart uses the existing core handoff
		app.Quit()
	}

	win := &mainWindow{app: app, svc: svc, opts: application.WebviewWindowOptions{
		Name:             "main",
		Title:            appName(),
		Width:            1120,
		Height:           740,
		MinWidth:         860,
		MinHeight:        560,
		URL:              "/",
		BackgroundColour: application.NewRGB(255, 255, 255),
		Mac: application.MacWindow{
			TitleBar:                application.MacTitleBarHiddenInset,
			InvisibleTitleBarHeight: 44,
		},
	}}
	// Opened at login, Linker starts silently in the tray (menu bar) unless
	// the person chose to see the window. A silent start in lightweight
	// mode builds no window at all until it is opened.
	hidden := startHidden(os.Args[1:]) && svc.LaunchSilently()
	if !hidden || !svc.LightweightWindow() {
		win.ensure(hidden, "")
	}
	if hidden && !trayShown() {
		// The panel's tray (KDE, Xfce) often comes up after the apps that
		// start at login: wait for it a moment, and if none comes, show
		// the window, the only way in then.
		go func() {
			if !waitForTray(trayWait) {
				log.Printf("no tray after %s: showing the window", trayWait)
				win.show("")
			}
		}()
	}
	if err := svc.RefreshLoginItem(); err != nil {
		log.Printf("launch at login: %v", err)
	}
	show := win.show
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { show("") })

	links.ready(svc, show)
	tm := newTray(app, svc, show)
	jumps.ready(tm.run)
	go setJumpList(tm.lang)
	appNotifier = newNotifier(ns, svc, win.inFront, show)
	return app.Run()
}
