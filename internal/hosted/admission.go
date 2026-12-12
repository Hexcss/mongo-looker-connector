package hosted

import (
	"net/http"
	"net/netip"
	"strings"
)

// Trust a single ingress hop. Cloud Run's front end appends its peer at the
// right edge of X-Forwarded-For. Standalone accepts this only from the reverse
// proxy explicitly configured by the operator. Earlier hops are untrusted.
func (p *proxy) clientAddress(r *http.Request) string {
	remote, _ := netip.ParseAddrPort(r.RemoteAddr)
	peer := remote.Addr().Unmap()
	if p.cloudRunIngress || peer.IsValid() && peer == p.trustedProxy {
		values := r.Header.Values("X-Forwarded-For")
		if len(values) > 0 {
			last := values[len(values)-1]
			if i := strings.LastIndexByte(last, ','); i >= 0 {
				last = last[i+1:]
			}
			if addr, err := netip.ParseAddr(strings.TrimSpace(last)); err == nil && addr.Zone() == "" {
				peer = addr.Unmap()
			}
		}
	}
	// IPv6 privacy addresses from the same local network share an allowance.
	if peer.Is6() {
		return netip.PrefixFrom(peer, 64).Masked().String()
	}
	return peer.String()
}
