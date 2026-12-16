package remote

import (
	"errors"

	"golang.org/x/sys/windows"
)

func serviceAbsent(err error) bool {
	return errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST)
}
