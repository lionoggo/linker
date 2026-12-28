package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/instance"
)

// claimInstance makes this the one Linker for home before anything binds
// a port: it takes the home's instance lock (held until this process
// ends, see internal/instance). When another Linker holds it:
//   - it answers: it shows its window (with this launch's links) and this
//     one exits (exit true);
//   - it is quitting: wait for it;
//   - it is ours but does not answer: ask, end it, and start;
//   - it is the CLI daemon, or not this Linker at all: say so and exit.
//
// Unexpected errors (a read-only folder) never stop Linker from starting:
// they are logged and Wails' own single-instance check still applies.
func claimInstance(home string, args []string) (lock *instance.Lock, exit bool) {
	l, h, err := instance.Acquire(home)
	if err == nil {
		return l, false
	}
	if !errors.Is(err, instance.ErrHeld) {
		log.Printf("instance lock: %v", err)
		return nil, false
	}
	t := instanceTexts(appLang())
	self, _ := os.Executable()
	shown := false
	v := instance.Decide(h, instance.Probe{
		Answers: func() bool {
			answered, ok := askToShow(home, args)
			shown = ok
			return answered
		},
		Alive: instance.Alive, Exe: instance.ExeOf, Self: self,
	})
	log.Printf("instance lock held by process %d: %v", h.PID, v)
	switch v {
	case instance.Forward:
		if !shown {
			// A Linker that answers but has no window: the CLI daemon.
			nativeAlert(t.title, fmt.Sprintf(t.cliRunning, h.PID))
		}
		return nil, true
	case instance.Gone:
		if l, err := instance.WaitFree(home, 3*time.Second); err == nil {
			return l, false
		}
	case instance.Hung:
		// It may be quitting (an update, a restart, Quit): give it time.
		if l, err := instance.WaitFree(home, 10*time.Second); err == nil {
			return l, false
		}
		if answered, _ := askToShow(home, args); answered {
			return nil, true // it came back
		}
		if !nativeConfirm(t.title, fmt.Sprintf(t.hung, h.PID), t.end, t.cancel) {
			return nil, true
		}
		// Decide checked it is this Linker's executable; End checks the
		// user. Nothing else is ever ended.
		if err := instance.End(h.PID, 3*time.Second); err != nil {
			nativeAlert(t.title, fmt.Sprintf(t.endFailed, h.PID, err))
			return nil, true
		}
		log.Printf("instance: ended unresponsive Linker (process %d)", h.PID)
		if l, err := instance.WaitFree(home, 10*time.Second); err == nil {
			return l, false
		}
	case instance.Foreign:
		nativeAlert(t.title, fmt.Sprintf(t.foreign, h.PID, home))
		return nil, true
	}
	nativeAlert(t.title, fmt.Sprintf(t.stillHeld, h.PID))
	return nil, true
}

// askToShow asks the Linker that serves home's API to show its window and
// handle args (links). answered: something answered; shown: it is an app
// that did.
func askToShow(home string, args []string) (answered, shown bool) {
	c, err := client.New(home)
	if err != nil {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err = c.Do(ctx, http.MethodPost, "/v1/app/show", api.AppShowRequest{Args: args}, nil)
	if err == nil {
		return true, true
	}
	var ae *api.Error
	if errors.As(err, &ae) && ae.Code == api.CodeUnavailable {
		return false, false
	}
	return true, false
}

type instanceText struct {
	title, hung, end, cancel, endFailed, cliRunning, foreign, stillHeld string
}

func instanceTexts(lang i18n.Lang) instanceText {
	switch lang {
	case i18n.Zh:
		return instanceText{
			title:      appName(),
			hung:       "Linker 已经在运行，但没有响应（进程 %d）。要结束它并重新启动吗？",
			end:        "结束并重新启动",
			cancel:     "取消",
			endFailed:  "无法结束没有响应的 Linker（进程 %d）：%v。请在“活动监视器”里退出它，再打开 Linker。",
			cliRunning: "Linker 的后台已经在命令行里运行（进程 %d）。先退出它（linker daemon），再打开 Linker。",
			foreign:    "另一个程序（进程 %d）正在使用 Linker 的数据文件夹 %s。退出它之后再打开 Linker。",
			stillHeld:  "另一个 Linker（进程 %d）还没有退出。等它退出后再打开 Linker。",
		}
	case i18n.ZhTW:
		return instanceText{
			title:      appName(),
			hung:       "Linker 已經在執行，但沒有回應（處理程序 %d）。要結束它並重新啟動嗎？",
			end:        "結束並重新啟動",
			cancel:     "取消",
			endFailed:  "無法結束沒有回應的 Linker（處理程序 %d）：%v。請在「活動監視器」或「工作管理員」裡結束它，再開啟 Linker。",
			cliRunning: "Linker 的背景程式已經在命令列裡執行（處理程序 %d）。先結束它（linker daemon），再開啟 Linker。",
			foreign:    "另一個程式（處理程序 %d）正在使用 Linker 的資料夾 %s。結束它之後再開啟 Linker。",
			stillHeld:  "另一個 Linker（處理程序 %d）還沒有結束。等它結束後再開啟 Linker。",
		}
	}
	return instanceText{
		title:      appName(),
		hung:       "Linker is already running but not responding (process %d). End it and start again?",
		end:        "End and Restart",
		cancel:     "Cancel",
		endFailed:  "Could not end the Linker that is not responding (process %d): %v. Quit it in Activity Monitor or Task Manager, then open Linker again.",
		cliRunning: "Linker's daemon is already running from the command line (process %d). Quit it (linker daemon) first, then open Linker.",
		foreign:    "Another program (process %d) is using Linker's data folder %s. Quit it, then open Linker again.",
		stillHeld:  "Another Linker (process %d) has not quit yet. Open Linker again once it has.",
	}
}
