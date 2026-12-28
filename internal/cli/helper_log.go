package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/helper"
)

// helperLogOut is `linker helper log`: the ends of the Linker Helper's
// crash.log and helper.log, which are root's on the disk.
type helperLogOut struct {
	Label string `json:"label"`
	core.HelperLogs
}

// dialHelperLogs is the Helper's endpoint; tests replace it.
var dialHelperLogs = func(socket string) core.HelperLogReader { return remote.Dial(socket) }

// helperLog asks the Linker Helper for the ends of its logs, as its owner
// (the only user its endpoint answers, besides root).
func helperLog(ctx context.Context, label string) (any, error) {
	p := helper.PathsFor(label)
	if p.Socket == "" {
		return nil, &api.Error{Code: api.CodeUnsupported, Message: "the Linker Helper runs on macOS and Linux"}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	l, err := dialHelperLogs(p.Socket).HelperLogs(ctx)
	switch {
	case errors.Is(err, core.ErrHelperTooOld):
		return nil, &api.Error{Code: api.CodeUnsupported,
			Message:    "the Linker Helper is older than this Linker and cannot hand over its logs",
			Suggestion: "update Linker: press Update now on Home, or run `linker helper update`; then run this again"}
	case err != nil:
		return nil, &api.Error{Code: api.CodeUnavailable, Retryable: true,
			Message:    "the Linker Helper is not answering: " + err.Error(),
			Suggestion: fmt.Sprintf("`linker helper status` says whether it runs; while it does not, an administrator can read its logs: sudo tail -c 65536 %q", filepath.Join(p.Dir, "crash.log"))}
	}
	return helperLogOut{Label: label, HelperLogs: l}, nil
}

// humanHelperLog prints both logs with what they are, crash.log first.
func humanHelperLog(w io.Writer, v any) {
	o := v.(helperLogOut)
	if o.Dir != "" {
		fmt.Fprintf(w, "Linker Helper folder: %s\n", o.Dir)
	}
	if o.Crash == "" {
		fmt.Fprintln(w, "\ncrash.log: none (no crash recorded)")
	} else {
		fmt.Fprintf(w, "\ncrash.log (%s%s):\n", sizeText(o.CrashSize, len(o.Crash)), modText(o.CrashModified))
		fmt.Fprintln(w, strings.TrimRight(o.Crash, "\n"))
	}
	if o.Log == "" {
		fmt.Fprintln(w, "\nhelper.log: none")
		return
	}
	fmt.Fprintf(w, "\nhelper.log, last %d lines (%s%s):\n", strings.Count(strings.TrimRight(o.Log, "\n"), "\n")+1, sizeText(o.LogSize, len(o.Log)), modText(o.LogModified))
	fmt.Fprintln(w, strings.TrimRight(o.Log, "\n"))
}

// sizeText is a log's size, and how much of its end is shown when not all.
func sizeText(size int64, shown int) string {
	if int64(shown) >= size {
		return byteText(size)
	}
	return fmt.Sprintf("%s, its last %s", byteText(size), byteText(int64(shown)))
}

func byteText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

func modText(t *time.Time) string {
	if t == nil {
		return ""
	}
	return ", last written " + t.Local().Format("2006-01-02 15:04:05 MST")
}
