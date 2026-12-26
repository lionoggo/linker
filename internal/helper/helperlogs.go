package helper

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

// How much of its logs the Helper hands its owner (POST /helper-logs):
// the end of crash.log, and the last lines of helper.log, read from at
// most helperLogRead bytes at its end.
const (
	crashTailMax  = 64 << 10
	logTailLines  = 200
	helperLogRead = 128 << 10
)

// readHelperLogs reads the ends of crash.log and helper.log in dir. A
// file that is missing is left empty: only the macOS Helper the app
// registers writes crash.log, and the Linux Helper logs to the journal.
func readHelperLogs(dir string) core.HelperLogs {
	l := core.HelperLogs{Dir: dir}
	if b, size, mod := readEnd(filepath.Join(dir, "crash.log"), crashTailMax); size > 0 {
		l.Crash, l.CrashSize, l.CrashModified = string(b), size, mod
	}
	if b, size, mod := readEnd(filepath.Join(dir, "helper.log"), helperLogRead); size > 0 {
		l.Log, l.LogSize, l.LogModified = string(lastLines(b, logTailLines, size > helperLogRead)), size, mod
	}
	return l
}

// readEnd reads at most max bytes at the end of the file at path, with
// its size and modification time (size 0 when it is missing or empty).
func readEnd(path string, max int64) ([]byte, int64, *time.Time) {
	// The Helper runs as root: a link in place of a log (its folder is
	// root's alone, so this should never be) is not followed.
	if li, err := os.Lstat(path); err != nil || !li.Mode().IsRegular() {
		return nil, 0, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return nil, 0, nil
	}
	if fi.Size() > max {
		if _, err := f.Seek(fi.Size()-max, io.SeekStart); err != nil {
			return nil, 0, nil
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, max))
	if err != nil {
		return nil, 0, nil
	}
	mod := fi.ModTime().UTC()
	return b, fi.Size(), &mod
}

// lastLines keeps the last n lines of b. cut says b starts inside the
// file, so its first line is partial and is dropped.
func lastLines(b []byte, n int, cut bool) []byte {
	if cut {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	end := len(b)
	if end > 0 && b[end-1] == '\n' {
		end-- // the final newline ends the last line; it does not start one
	}
	for i := end - 1; i >= 0; i-- {
		if b[i] == '\n' {
			if n--; n == 0 {
				return b[i+1:]
			}
		}
	}
	return b
}

// helperLogsHandler serves POST /helper-logs: the ends of the Helper's own
// logs, which are root's on the disk. Only the owner reaches it, as every
// other request: the endpoint checks each connection's peer.
func helperLogsHandler(dir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(readHelperLogs(dir))
	}
}
