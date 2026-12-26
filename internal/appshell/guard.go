package appshell

import (
	"bufio"
	"io"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// The guardian relaunches the desktop app when it ends without quitting:
// a panic in any goroutine (sing-box runs in process), a fatal runtime
// error, a kill. It is a small process the app starts once it is up,
// reading a pipe from the app. Every deliberate end of the app goes
// through exitApp, which writes "q" to the pipe first; the guardian then
// exits. When the pipe closes without "q", the app died: the guardian
// starts it again, unless the app ran for less than GuardMinUp, so a
// Linker that dies while starting does not start over and over. The next
// start resumes the core and repairs a system proxy left pointing at the
// dead port (daemon.Service.Resume).

// GuardMinUp is how long the app must have run for a death to relaunch it.
const GuardMinUp = 60 * time.Second

// GuardScript is the guardian on macOS and Linux, for /bin/sh -c: about
// a megabyte, and it loads nothing of the app. Its arguments are the
// least uptime in seconds, then the command that relaunches the app.
const GuardScript = `start=$(date +%s)
IFS= read -r line
[ "$line" = q ] && exit 0
[ $(( $(date +%s) - start )) -ge "$1" ] || exit 0
shift
exec "$@"`

// GuardCommand returns the /bin/sh guardian that runs relaunch.
func GuardCommand(minUp time.Duration, relaunch []string) *exec.Cmd {
	args := append([]string{"-c", GuardScript, "linker-guard", strconv.Itoa(int(minUp / time.Second))}, relaunch...)
	return exec.Command("/bin/sh", args...)
}

// RunGuard is the guardian written in Go, for Windows, which has no
// /bin/sh: it reads r until "q" or its end, and calls relaunch when the
// end came first and minUp had passed.
func RunGuard(r io.Reader, minUp time.Duration, relaunch func() error) error {
	start := time.Now()
	line, _ := bufio.NewReader(r).ReadString('\n')
	if line == "q\n" || line == "q" || time.Since(start) < minUp {
		return nil
	}
	return relaunch()
}

// Guard is the app's end of the guardian's pipe.
type Guard struct {
	mu sync.Mutex
	w  io.WriteCloser
}

// StartGuard starts cmd as the guardian, with its standard input the
// guardian's pipe. The caller sets cmd up to outlive the app.
func StartGuard(cmd *exec.Cmd) (*Guard, error) {
	w, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { _ = cmd.Wait() }()
	return &Guard{w: w}, nil
}

// Disarm tells the guardian the app is quitting on purpose. It does not
// block, and a nil Guard does nothing.
func (g *Guard) Disarm() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.w == nil {
		return
	}
	_, _ = io.WriteString(g.w, "q\n")
	_ = g.w.Close()
	g.w = nil
}

// Guardian keeps the app's guardian over the app's life: armed once it is
// up, disarmed when a quit begins, and armed again when that quit is given
// up (the network could not be restored, and the person keeps the app open).
// The zero value has none.
type Guardian struct {
	mu    sync.Mutex
	start func() (*Guard, error)
	g     *Guard
	want  bool
}

// Arm starts a guardian with start and remembers it for Rearm.
func (k *Guardian) Arm(start func() (*Guard, error)) error {
	k.mu.Lock()
	k.start = start
	k.mu.Unlock()
	return k.Rearm()
}

// Rearm starts a guardian again after Disarm. Without an earlier Arm, or
// with one running, it does nothing.
func (k *Guardian) Rearm() error {
	k.mu.Lock()
	start := k.start
	if start == nil || k.g != nil {
		k.mu.Unlock()
		return nil
	}
	k.want = true
	k.mu.Unlock()
	// Starting a process takes a moment: not under the lock, which Disarm
	// takes on the UI thread.
	g, err := start()
	if err != nil {
		return err
	}
	k.mu.Lock()
	keep := k.want && k.g == nil
	if keep {
		k.g = g
	}
	k.mu.Unlock()
	if !keep {
		g.Disarm() // a quit began meanwhile
	}
	return nil
}

// Disarm tells the guardian, if any, that the app ends on purpose.
func (k *Guardian) Disarm() {
	k.mu.Lock()
	g := k.g
	k.g, k.want = nil, false
	k.mu.Unlock()
	g.Disarm()
}
