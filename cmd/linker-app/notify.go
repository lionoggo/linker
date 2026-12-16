package main

import (
	"fmt"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/notify"
)

// notifier shows Linker's notifications (daemon.Service.Notifications) as
// system notifications while the window is not in front; in front, the
// window shows them as toasts itself. Clicking one opens its page.
//
// macOS asks the person before an app may notify. Linker asks only when
// they turn a kind of notification on in Settings (authorize), or when a
// notification is about to be shown for the first time: never at launch.
type notifier struct {
	svc   *daemon.Service
	ns    *notifications.NotificationService
	front func() bool // the window shows and has the focus
	lang  i18n.Lang

	mu    sync.Mutex
	since int64
	asked bool // permission was asked for in this run
}

// appNotifier is the running notifier, for the app's own API route.
var appNotifier *notifier

func newNotifier(ns *notifications.NotificationService, svc *daemon.Service, front func() bool, show func(page string)) *notifier {
	n := &notifier{svc: svc, ns: ns, front: front, lang: systemLang()}
	// Only what happens from now on.
	for _, x := range svc.Notifications(0).Recent {
		n.since = x.ID
	}
	ns.OnNotificationResponse(func(r notifications.NotificationResult) {
		if r.Error != nil {
			return
		}
		page, _ := r.Response.UserInfo["page"].(string)
		application.InvokeAsync(func() { show(page) })
	})
	go func() {
		for range time.Tick(2 * time.Second) {
			n.poll()
		}
	}()
	return n
}

func (n *notifier) poll() {
	n.mu.Lock()
	since := n.since
	n.mu.Unlock()
	recent := n.svc.Notifications(since).Recent
	if len(recent) == 0 {
		return
	}
	front := n.front()
	for _, x := range recent {
		n.mu.Lock()
		n.since = x.ID
		n.mu.Unlock()
		if !front {
			n.send(x)
		}
	}
}

func (n *notifier) send(x api.Notification) {
	if !n.permitted(false) {
		return
	}
	title, body := notify.Text(x, n.lang)
	_ = n.ns.SendNotification(notifications.NotificationOptions{
		ID:       fmt.Sprintf("linker-%d", x.ID),
		Title:    title,
		Body:     body,
		ThreadID: x.Category,
		Data:     map[string]any{"page": x.Page},
	})
}

// permitted says whether the app may notify, asking the person when it has
// not asked in this run (or always, when ask).
func (n *notifier) permitted(ask bool) bool {
	if ok, err := n.ns.CheckNotificationAuthorization(); err == nil && ok {
		return true
	}
	n.mu.Lock()
	asked := n.asked
	n.asked = true
	n.mu.Unlock()
	if asked && !ask {
		return false
	}
	ok, err := n.ns.RequestNotificationAuthorization()
	return err == nil && ok
}

// authorize asks for permission now: the person just turned a kind of
// notification on.
func (n *notifier) authorize() bool { return n.permitted(true) }
