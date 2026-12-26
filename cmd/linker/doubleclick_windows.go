package main

import (
	"bufio"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/chenhg5/linker/internal/i18n"
)

var procGetConsoleProcessList = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList")

// ownConsole: this process is the only one in its console, so Windows made
// the console for it: it was double-clicked, not typed in a terminal (the
// shell would be in the list too).
func ownConsole() bool {
	var ids [2]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	return n == 1
}

// explainDoubleClick tells someone who double-clicked the command-line
// tool, looking for the app, what this is and which file they want, and
// waits: the window would otherwise close at once ("it does not open").
func explainDoubleClick(args []string) bool {
	if len(args) > 0 || !ownConsole() {
		return false
	}
	langs, _ := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	fmt.Println(doubleClickText(i18n.Detect(langs)))
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	return true
}
