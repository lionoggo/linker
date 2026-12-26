package unlock_test

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"syscall"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/unlock"
)

// Cause sorts errors as Go, sing-box and the Linker Helper word them,
// whatever address or URL they carry, into fixed words only.
func TestCause(t *testing.T) {
	get := func(err error) error {
		return &url.Error{Op: "Get", URL: "https://dns.handshake.example/eof?tls=x509", Err: err}
	}
	dial := func(err error) error { return &net.OpError{Op: "dial", Net: "tcp", Err: err} }
	cases := []struct {
		err  error
		want string
	}{
		{core.ErrNotRunning, api.UnlockCauseCore},
		{get(errors.New("read tcp 127.0.0.1:50000->127.0.0.1:443: wsarecv: An established connection was aborted by the software in your host machine.")), api.UnlockCauseClosed},
		{get(errors.New("write tcp 127.0.0.1:50000->127.0.0.1:443: wsasend: An existing connection was forcibly closed by the remote host.")), api.UnlockCauseClosed},
		{fmt.Errorf("outbound %q not found", "HK 01"), api.UnlockCauseCore},
		{errors.New(`outbound "lookup dns" not found`), api.UnlockCauseCore}, // the name does not steer it
		{errors.New("Linker Helper: dial unix /var/run/linker.sock: connect: no such file or directory"), api.UnlockCauseCore},
		{errors.New("probe: https only"), api.UnlockCauseRequest},
		// #315: the Helper's core wrapper did not pass checks on, or the
		// Helper predates them.
		{errors.New("core cannot check services"), api.UnlockCauseHelper},
		{errors.New("the Linker Helper is too old to check services; install it again"), api.UnlockCauseHelper},
		{get(&net.DNSError{Err: "no such host", Name: "node.example.net"}), api.UnlockCauseDNS},
		{get(errors.New("lookup node.example.net: (exchange6: dhcp: fetch DNS servers: missing default interface | exchange4: ...)")), api.UnlockCauseDNS},
		{get(x509.UnknownAuthorityError{}), api.UnlockCauseTLS},
		{get(&tls.CertificateVerificationError{Err: errors.New("x")}), api.UnlockCauseTLS},
		{get(tls.AlertError(40)), api.UnlockCauseTLS},
		{get(errors.New("tls: first record does not look like a TLS handshake")), api.UnlockCauseTLS},
		{get(dial(os.NewSyscallError("connect", syscall.ECONNREFUSED))), api.UnlockCauseConnect},
		{get(errors.New("dial tcp 203.0.113.9:443: connectex: No connection could be made because the target machine actively refused it.")), api.UnlockCauseConnect},
		{get(errors.New("no available network interface")), api.UnlockCauseConnect},
		{get(dial(errors.New("something new"))), api.UnlockCauseConnect},
		{get(io.EOF), api.UnlockCauseClosed},
		{get(io.ErrUnexpectedEOF), api.UnlockCauseClosed},
		{get(errors.New("read tcp 127.0.0.1:5->203.0.113.9:443: wsarecv: An existing connection was forcibly closed by the remote host.")), api.UnlockCauseClosed},
		{get(errors.New("read: connection reset by peer")), api.UnlockCauseClosed},
		{get(errors.New(`net/http: HTTP/1.x transport connection broken: malformed HTTP response "\x00"`)), api.UnlockCauseHTTP},
		{get(errors.New("something new")), api.UnlockCauseOther},
		{nil, ""},
	}
	for _, c := range cases {
		if got := unlock.Cause(c.err); got != c.want {
			t.Errorf("Cause(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
