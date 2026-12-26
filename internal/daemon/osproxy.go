package daemon

import (
	"errors"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/sysproxy"
)

// proxyAdmin is err as Linker reports a failed OS proxy change. Where macOS
// lets only an administrator change it (a standard account, or "Require an
// administrator password to access system-wide settings"), the error says so
// (proxyAdminError) instead of carrying networksetup's words.
func proxyAdmin(err error) error {
	if errors.Is(err, sysproxy.ErrAdminRequired) {
		return &proxyAdminError{err: err}
	}
	return err
}

// proxyAdminError: macOS lets only an administrator change the system
// proxy.
type proxyAdminError struct {
	err error
}

func (e *proxyAdminError) Error() string {
	return "macOS lets only an administrator change the system proxy: " + e.err.Error()
}

func (e *proxyAdminError) Unwrap() error { return e.err }

func (e *proxyAdminError) code() string { return api.ReasonSysProxyAdmin }

// proxyReason is the reason code of a system proxy that could not be set,
// for a change that did the rest ("" for any other failure).
func proxyReason(err error) string {
	var admin *proxyAdminError
	if errors.As(err, &admin) {
		return admin.code()
	}
	return ""
}

func (e *proxyAdminError) api() error {
	return reason(actFirst(errorf(api.CodeUnavailable, api.SystemProxySuggestions[api.ReasonSysProxyAdmin], "%v", e)), api.ReasonSysProxyAdmin)
}
