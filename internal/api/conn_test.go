package api

import (
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

// The connection failure codes are the core's.
func TestConnReasonsAreTheCores(t *testing.T) {
	for api, c := range map[string]string{
		ReasonConnTimeout: core.ReasonConnTimeout, ReasonConnRefused: core.ReasonConnRefused, ReasonConnDNS: core.ReasonConnDNS,
		ReasonConnTLS: core.ReasonConnTLS, ReasonConnClosed: core.ReasonConnClosed, ReasonConnUnreachable: core.ReasonConnUnreachable,
		ReasonConnFailed: core.ReasonConnFailed, ReasonConnIPv6Off: core.ReasonConnIPv6Off,
	} {
		if api != c {
			t.Errorf("%s != %s", api, c)
		}
	}
}
