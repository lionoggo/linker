package daemon

import (
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// directDNS is Status.DirectDNS: the direct DNS server's health when it
// has fallback servers, read from the core at most every 5 seconds (the
// app asks for the status every second or two, and in enhanced mode the
// core is in the Linker Helper).
func (s *Service) directDNS(running bool) *api.DirectDNS {
	if !running {
		return nil
	}
	r, ok := s.core.(core.DNSHealthReporter)
	if !ok {
		return nil
	}
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	if time.Since(s.dnsAt) >= 5*time.Second {
		h, err := r.DNSHealth()
		if err != nil {
			h = core.DNSHealth{}
		}
		s.dnsHealth, s.dnsAt = h, time.Now()
	}
	h := s.dnsHealth
	if !h.Fallback {
		return nil
	}
	return &api.DirectDNS{Failing: h.Failing, Since: h.Since, Fallbacks: []string{core.FallbackDNS1, core.FallbackDNS2}, FallbackAnswers: h.FallbackAnswers}
}
