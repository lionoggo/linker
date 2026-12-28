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
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/appshell"
	"github.com/chenhg5/linker/internal/autostart"
	"github.com/chenhg5/linker/internal/cli"
	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/singbox"
	_ "github.com/chenhg5/linker/internal/core/singbox/srsread" // reads .srs copies for route explain
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/elevation"
	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/instance"
	"github.com/chenhg5/linker/internal/jumplist"
	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/version"
	"github.com/chenhg5/linker/internal/webui"
)

//go:embed build/tray-template.png
var trayIcon []byte

// quitForUpdate quits the app so an update can replace it (set once the
// app exists).
var quitForUpdate = func() {}

// webviewDataPath is WebView2's data folder for this profile. The elevated
// copy uses its own: the instance it replaces may still have WebView2
// children holding the ordinary folder for a moment.
func webviewDataPath(home string) string {
	name := "webview2"
	if elevation.IsElevated() {
		name = "webview2-admin"
	}
	return filepath.Join(home, name)
}

// quitDeadline: a quit that has not finished by then ends the process
// (the core's shutdown waits 8 s at most; this is the backstop).
const quitDeadline = 12 * time.Second

// instanceLock is this Linker's hold on its home (claimInstance), kept for
// the life of the process.
var instanceLock *instance.Lock

func main() {
	// The crash guardian (Windows) is this executable with nothing else.
	if dispatchGuard(os.Args[1:]) {
		return
	}
	// A downloaded update finishing its own install (it replaces the
	// Linker that started it, then exits) needs nothing else.
	if handled, err := dispatchFinishUpdate(os.Args[1:]); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	// The elevated copy consumes its own arguments before anything reads the
	// home, the API address or the instance lock.
	if rest, err := applyElevatedArgs(os.Args[1:]); err != nil {
		log.Fatal(err)
	} else {
		os.Args = append([]string{os.Args[0]}, rest...)
	}
	// Windows elevated mode runs a second core in this process: cli.DaemonCore
	// asks NewCore for it, the same constructor the CLI's daemon uses.
	cli.NewCore = func() core.Core { return singbox.New() }
	// `--uninstall` (the uninstall entry's command) removes the install and
	// exits before a window or the daemon exists (#294).
	if handled, err := dispatchUninstall(os.Args[1:]); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	// The short elevated copy that sets the app block's filters, and the
	// command that removes them by hand.
	if handled, code := dispatchAppBlockApply(os.Args[1:]); handled {
		os.Exit(code)
	}
	if handled, err := dispatchAppBlockClear(os.Args[1:]); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if handled, err := dispatchHelper(os.Args[1:]); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(); err != nil {
		startFailed(err)
		exitApp(1)
	}
	exitApp(0)
}

// logOut is app.log, when it could be opened.
var logOut *os.File

func run() error {
	home, err := appHome()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	loadLangPref(home)
	logFile, err := os.OpenFile(home+"/app.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		log.SetOutput(logFile)
		logOut = logFile
	}
	// Relaunched by an update: its downloaded executable goes once it has
	// exited.
	update.RemoveFinishedUpdate()

	// Windows: the app lives at a fixed install location with a Start menu
	// shortcut and an uninstall entry (#294). Started from a download or an
	// old update file, it installs itself there and continues as that copy.
	// A newer installed copy is started as it is, never downgraded.
	if exe, err := os.Executable(); err == nil {
		if to, older, err := ensureInstalled(exe, home, isPreview()); err != nil {
			log.Printf("install: %v", err)
		} else if to != "" {
			if err := startInstalled(to); err != nil {
				log.Printf("install: start installed Linker: %v", err)
			} else {
				if older {
					noticeOlderCopy(home, exe)
				}
				return nil
			}
		}
	}

	// Restarted by the app itself: wait for the old Linker to quit.
	if err := waitForPrevious(home); err != nil {
		return err
	}
	// One Linker per home, held until this process ends: a Linker that is
	// still quitting (or hung) can never leave a second one fighting it
	// for the ports. A running one is asked to show its window instead.
	lock, exit := claimInstance(home, os.Args[1:])
	if exit {
		return nil
	}
	instanceLock = lock // kept: a collected *os.File would close, and unlock
	// A fatal Go runtime error ends the process without a word: the
	// Windows app has no console, and it is not a crash Windows reports.
	// Keep the traceback in crash.log so diagnostics can show it (#213).
	// Only the Linker that holds the lock writes there: a second launch
	// must not note a start that never was, nor cut the file short.
	if err := daemon.KeepCrashOutput(home); err != nil {
		log.Printf("crash log: %v", err)
	}
	if needWebView2() {
		return nil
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
	stopShortcuts := func() {}
	daemonDone := make(chan error, 1)
	var daemonStarted atomic.Bool
	quitting := &quitController{sessionEnding: systemSessionEnding, leaving: guardian.Disarm, staying: rearmGuard}
	ns := notifications.New()
	// Started silently with "hide the Dock icon when the window is
	// closed" on, the app starts as a menu bar app (no Dock icon): read
	// before the daemon, which comes after the app.
	silent, noDock := daemon.AppStartState(home)
	dock := &appshell.Dock{}
	policy := application.ActivationPolicyRegular
	if dock.Start(noDock, startHidden(os.Args[1:]) && silent) == appshell.DockHide {
		policy = application.ActivationPolicyAccessory
	}
	app := application.New(application.Options{
		Name:           appName(),
		Services:       []application.Service{application.NewService(ns)},
		Description:    "Agent-friendly proxy client",
		Icon:           appIcon,
		Assets:         application.AssetOptions{Handler: assets},
		SingleInstance: singleInstance(home, links, jumps),
		ShouldQuit:     quitting.shouldQuit,
		// Wails ends the process on a panic in one of its callbacks, and in
		// a production build says nothing: keep the reason in app.log.
		PanicHandler: func(p *application.PanicDetails) {
			log.Printf("panic: %v\n%s", p.Error, p.FullStackTrace)
			exitApp(1)
		},
		// The macOS glass sidebar (nil elsewhere).
		RawMessageHandler: glassMessage,
		// The GTK and Wayland app id: matches dev.linker.app.desktop, so
		// docks show Linker's name and icon for the window.
		// The window may close and be built again later (lightweight mode),
		// or not exist yet (started silently): the app keeps running with
		// no window. Without a tray, closing the window quits (window.go).
		Linux: application.LinuxOptions{ApplicationID: autostart.Label, DisableQuitOnLastWindowClosed: true},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
			// Keep WebView2's data beside this Linker's profile, not in the
			// shared %APPDATA% folder: a new elevated copy never collides
			// with the WebView2 of the instance it replaces.
			WebviewUserDataPath: webviewDataPath(home),
		},
		Mac: application.MacOptions{
			ActivationPolicy: policy,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		OnShutdown: func() {
			// A quit from here on is on purpose, even if the cleanup
			// below crashes or hangs.
			guardian.Disarm()
			// Quitting must end: a Linker stuck here would keep the ports
			// (and, until now, let a second Linker start beside it).
			time.AfterFunc(quitDeadline, func() {
				log.Printf("quit: not done after %v; exiting", quitDeadline)
				exitApp(0)
			})
			// Stops the core and restores the system proxy.
			stopShortcuts()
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
	setAppMenu(app)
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
	noUpdates := version.NoSelfUpdate
	if isPreview() {
		noUpdates = "a preview build; it is rebuilt, not updated"
	}
	svc, err := daemon.New(daemon.Config{Home: home, Core: cli.DaemonCore(singbox.New(), helperLabel()), AppExe: exe,
		InstallHelper: installHelper, HelperRegistration: helperRegistrationFunc(), OpenHelperApproval: openHelperApprovalFunc(), InstallUpdate: updateInstaller(), NoUpdates: noUpdates, AppBlock: appBlockFirewall(), Region: startRegion})
	if err != nil {
		return err
	}
	// Its own log lines go to app.log and to the Logs page.
	quitting.configure(svc.PrepareQuit, func() { application.InvokeAsync(app.Quit) }, func(err error) {
		lang := appLang()
		message := i18n.Pick(lang,
			"Network recovery did not complete. Keep Linker open and retry after fixing the error below, or quit anyway: the system proxy or DNS may then still point at Linker until it opens again.",
			"网络恢复未完成。可以保持 Linker 打开，处理下方错误后重试；也可以仍然退出，但系统代理或 DNS 可能仍指向 Linker，直到再次打开它。",
			"網路恢復未完成。可以保持 Linker 開啟，處理下方錯誤後重試；也可以仍然結束，但系統代理或 DNS 可能仍指向 Linker，直到再次開啟它。")
		log.Printf("quit cancelled: %v", err)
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
	if elevation.IsElevated() {
		log.Printf("running as administrator (enhanced mode requested: %v)", elevatedTUN)
	}
	// A second launch that found this Linker by the instance lock.
	svc.SetAppShow(func(args []string) { secondLaunch(links, jumps, args) })

	ctx, cancel := context.WithCancel(context.Background())
	stop = cancel
	ready := make(chan struct{})
	daemonStarted.Store(true)
	go func() {
		daemonDone <- daemon.Run(ctx, svc, daemon.RunOptions{Addr: apiAddr(), Ready: ready, FallbackPort: apiAddr() == defaultAPIAddr()})
	}()
	select {
	case <-ready:
	case err := <-daemonDone:
		cancel()
		return fmt.Errorf("daemon: %w", err)
	}
	// From here, a Linker that dies without quitting is started again.
	armGuard()
	if elevatedTUN && elevation.IsElevated() {
		// The person asked for enhanced mode before the UAC restart; turn it
		// on now that the core can create the interface. A failure is shown
		// as the daemon's last error, and the app keeps running normally.
		log.Printf("enhanced mode after elevation: turning on")
		go func() {
			ch, err := svc.SetTUN(api.TUNRequest{Enabled: true})
			if err != nil {
				log.Printf("enhanced mode after elevation: %v", err)
				return
			}
			log.Printf("enhanced mode after elevation: on (applied=%v changed=%v)", ch.Applied, ch.Changed)
		}()
	} else if elevatedTUN {
		log.Printf("enhanced mode after elevation: skipped, this process is not elevated")
	}
	installCLI()
	registerLinkScheme()

	quitForUpdate = func() {
		// The update (or restart) replaces this Linker once it has ended:
		// the guardian must not start the old one again meanwhile.
		guardian.Disarm()
		time.Sleep(300 * time.Millisecond) // let the API answer first
		quitting.allow()                   // update/restart uses the existing core handoff
		app.Quit()
	}

	win := &mainWindow{app: app, svc: svc, dock: dock, opts: application.WebviewWindowOptions{
		Name:             "main",
		Title:            appName(),
		Width:            defaultWinW,
		Height:           defaultWinH,
		MinWidth:         minWinW,
		MinHeight:        minWinH,
		URL:              "/",
		BackgroundColour: application.NewRGB(255, 255, 255),
		Mac: application.MacWindow{
			TitleBar:                application.MacTitleBarHiddenInset,
			InvisibleTitleBarHeight: 44,
		},
	}}
	// The size, position and maximised state the window was last left at
	// (#292); the default height fits Home's bottom cards on a 1080p
	// screen.
	win.place = newWindowPlace(home, defaultWinW, defaultWinH, minWinW, minWinH)
	// UAC's consent UI needs our window as its owner: make sure one exists,
	// show it, and hand its HWND to the relaunch helper on the UI thread.
	elevationOwner = func() uintptr {
		var hwnd uintptr
		application.InvokeSync(func() {
			w, _ := win.ensure(false, "")
			if w == nil {
				return
			}
			w.Show()
			w.Focus()
			if n := w.NativeWindow(); n != nil {
				hwnd = uintptr(n)
			}
		})
		return hwnd
	}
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
	svc.SetDockHook(win.dockSetting)
	show := win.show
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { show("") })

	menuTray := newTray(app, svc, show)
	shortcuts := newHotkeys(app, svc, win.toggle, menuTray.refresh)
	stopShortcuts = shortcuts.Stop
	api := daemon.InProcessHandler(svc)
	ui := webui.Handler()
	var withApp http.Handler = appRoutes(svc, links, shortcuts, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			api.ServeHTTP(w, r)
			return
		}
		ui.ServeHTTP(w, r)
	}))
	// Files the UI saves (backups, reports) go through the Save dialog.
	var withSave http.Handler = openRoutes(webOpener(app), saveRoutes(app, win, withApp))
	handler.Store(&withSave)

	links.ready(svc, show)
	jumps.ready(menuTray.run)
	go setJumpList(appLang())
	onLangChange = func() {
		menuTray.refresh()
		refreshAppMenu(app)
		setJumpList(appLang())
	}
	appNotifier = newNotifier(ns, svc, win.inFront, show)
	// A UI thread that stops answering (a deadlock such as #212) leaves
	// the app frozen without a word: note where it is stuck in hang.log,
	// which diagnostics include.
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		dog := &appshell.Watchdog{Every: appshell.WatchEvery, Limit: appshell.WatchLimit, Gap: appshell.WatchGap,
			Post: application.InvokeAsync,
			Report: func(stuck time.Duration) {
				err := appshell.WriteHang(filepath.Join(home, "hang.log"), time.Now(), stuck)
				log.Printf("the UI thread has not answered for %s: goroutine stacks written to hang.log (%v)", stuck.Round(time.Second), err)
			}}
		go dog.Run(ctx)
	})
	return app.Run()
}
