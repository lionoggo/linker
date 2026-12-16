package daemon

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// replaceFile renames from over to. On Windows that fails while another
// handle has to open (the core reading a rule set, an antivirus scan):
// retried for up to two seconds, as such handles are short-lived.
func replaceFile(from, to string) error {
	var err error
	for wait := 5 * time.Millisecond; ; wait *= 2 {
		if err = os.Rename(from, to); err == nil || !transientRenameError(err) || wait > time.Second {
			return err
		}
		time.Sleep(wait)
	}
}

func transientRenameError(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	const errorSharingViolation = 32
	return errno == syscall.ERROR_ACCESS_DENIED || errno == errorSharingViolation
}
