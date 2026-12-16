package remote

import (
	"context"
	"errors"
	"io/fs"
	"net/url"
)

// HelperAbsent reports whether err proves that no Helper serves the
// endpoint: its socket or pipe does not exist, or (on Windows) its service
// is not installed. A refused connection is not proof: on macOS a live
// Helper whose listen queue is full refuses connections too. Neither is a
// timeout, nor an error answered by a running Helper.
func HelperAbsent(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, fs.ErrNotExist) || serviceAbsent(err)
}

// Unreachable reports whether err is a failure to get any answer from the
// Helper (it could not be reached, or did not answer in time), rather than
// an answer such as a rejected configuration. The Helper's state is then
// unknown.
func Unreachable(err error) bool {
	var ue *url.Error
	return errors.As(err, &ue) || errors.Is(err, context.DeadlineExceeded)
}
