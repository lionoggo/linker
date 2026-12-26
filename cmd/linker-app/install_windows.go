package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/wininstall"
)

// ensureInstalled gives the Windows app its fixed install location
// (%LOCALAPPDATA%\Programs\Linker\Linker.exe) with its Start menu
// shortcut and uninstall entry, and returns the installed executable to
// continue as when this process runs from somewhere else (#294). The
// preview build keeps to its own folder and is never installed.
//
// older reports that exe is older than the installed copy, which is then
// started as it is instead of being downgraded (noticeOlderCopy).
func ensureInstalled(exe, home string, preview bool) (to string, older bool, err error) {
	if preview {
		return "", false, nil
	}
	return wininstall.EnsureInstalled(exe, home)
}

// olderCopyNoticeFile in the home marks that the person was told about
// an old copy: the notice is shown once.
const olderCopyNoticeFile = "older-copy-notice"

// noticeOlderCopy tells the person, once, that the shortcut they opened
// (often a taskbar pin made from the first download) starts an older
// copy of Linker, and that the installed one was started instead. The
// installed Linker is already starting; this process quits after OK.
// Started hidden (at login) nobody is looking, so it waits for a start
// the person makes.
func noticeOlderCopy(home, exe string) {
	if startHidden(os.Args[1:]) {
		return
	}
	marker := filepath.Join(home, olderCopyNoticeFile)
	if _, err := os.Stat(marker); err == nil {
		return
	}
	if err := os.WriteFile(marker, []byte(exe+"\n"), 0o600); err != nil {
		log.Printf("install: %v", err)
	}
	const mbIconInformation = 0x40
	messageBox(appName(), i18n.Pick(appLang(),
		"Linker is installed in the Start menu. The shortcut you opened starts an older copy:\n"+exe+"\n\nLinker started the installed one instead. You can pin Linker from the Start menu and delete the old shortcut.",
		"Linker 已安装在「开始」菜单中。你打开的快捷方式启动的是一个旧版本：\n"+exe+"\n\nLinker 已改为启动安装好的版本。可以从「开始」菜单重新固定 Linker，并删除旧的快捷方式。",
		"Linker 已安裝在「開始」功能表中。你開啟的捷徑啟動的是一個舊版本：\n"+exe+"\n\nLinker 已改為啟動安裝好的版本。可以從「開始」功能表重新釘選 Linker，並刪除舊的捷徑。"),
		mbIconInformation|mbSetForegrund)
}

// startInstalled starts the installed Linker with this process's
// arguments, detached, so this one can quit.
func startInstalled(exe string) error {
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Dir = filepath.Dir(exe)
	const detachedProcess = 0x00000008
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | detachedProcess}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// dispatchFinishUpdate runs a downloaded update's finishing role
// (update.FinishWindows), which installUpdate starts: before anything reads
// the home, the instance lock or Wails.
func dispatchFinishUpdate(args []string) (bool, error) {
	if !update.IsFinishArgs(args) {
		return false, nil
	}
	return true, update.FinishWindows(args)
}

// dispatchUninstall runs `--uninstall`, the command the uninstall entry
// starts: it removes the installation and exits without a window or the
// daemon. The preview build is not an installed app and ignores it.
func dispatchUninstall(args []string) (bool, error) {
	if isPreview() || !wininstall.IsUninstallArgs(args) {
		return false, nil
	}
	home, err := appHome()
	if err != nil {
		nativeAlert(appName(), err.Error())
		return true, err
	}
	exe, err := os.Executable()
	if err != nil {
		nativeAlert(appName(), err.Error())
		return true, err
	}
	if err := uninstallApp(exe, home); err != nil {
		log.Printf("uninstall: %v", err)
		nativeAlert(appName(), err.Error())
		return true, err
	}
	return true, nil
}
