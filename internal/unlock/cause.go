package unlock

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/url"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// Cause sorts the error of a failed check into one of the api.UnlockCause
// words: where the request broke down. It reads the error's types and,
// for errors that only carry text (sing-box's own, or the Linker Helper's
// answers), a few fixed phrases in the text. The text itself never leaves
// this function: it can hold the node's address or the service's URL.
//
// The order matters: a failed name lookup mentions the dial it was for,
// and a DNS-over-TLS failure mentions TLS, so DNS is decided before
// connections and TLS text.
func Cause(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, core.ErrNotRunning) {
		return api.UnlockCauseCore
	}
	// An http.Client error starts with the method and URL: read only
	// what went wrong, so words in a URL cannot steer the cause.
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		err = ue.Err
	}
	text := strings.ToLower(err.Error())
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(text, w) {
				return true
			}
		}
		return false
	}
	// The Linker Helper runs the core but cannot make the check: one too
	// old for checks, or one that did not pass them on to its core
	// (#315). Updating Linker restarts its Helper with the fix.
	if has("cannot check services", "too old to check services") {
		return api.UnlockCauseHelper
	}
	// Text only: the Helper's answers, and the core's unknown outbound
	// (`outbound "NAME" not found`; matched by its ends, not the name).
	if has("core is not running", "linker helper") ||
		strings.HasPrefix(text, `outbound "`) && strings.HasSuffix(text, `" not found`) {
		return api.UnlockCauseCore
	}
	if strings.HasPrefix(text, "probe:") {
		return api.UnlockCauseRequest // core.ValidateProbe refused it
	}
	var (
		unknownCA   x509.UnknownAuthorityError
		badHost     x509.HostnameError
		badCert     x509.CertificateInvalidError
		verify      *tls.CertificateVerificationError
		alert       tls.AlertError
		recordError tls.RecordHeaderError
	)
	if errors.As(err, &unknownCA) || errors.As(err, &badHost) || errors.As(err, &badCert) ||
		errors.As(err, &verify) || errors.As(err, &alert) || errors.As(err, &recordError) {
		return api.UnlockCauseTLS
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) || has("lookup ", "no such host", "dns", "exchange4", "exchange6", "rcode") {
		return api.UnlockCauseDNS
	}
	if has("tls:", "x509:", "certificate", "handshake", "reality", "utls") {
		return api.UnlockCauseTLS
	}
	if has("connection refused", "actively refused", "network is unreachable", "no route to host", "host is unreachable",
		"missing default interface", "no available network interface", "connectex", "can't assign requested address",
		"cannot assign requested address", "network is down", "address family not supported", "a socket operation was attempted") {
		return api.UnlockCauseConnect
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) ||
		has("connection reset", "connection was reset", "forcibly closed", "broken pipe", "eof", "use of closed",
			"connection aborted", "connection was aborted", "established connection was", "closed pipe", "pipe is being closed",
			"wsarecv", "wsasend") {
		return api.UnlockCauseClosed
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return api.UnlockCauseConnect
	}
	if has("malformed http", "http:", "server response", "bad status", "unexpected status") {
		return api.UnlockCauseHTTP
	}
	return api.UnlockCauseOther
}
