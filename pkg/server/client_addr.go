package server

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ParseTrustedProxies reads the addresses and CIDR ranges of the reverse proxies in front of
// the server. A single address stands for itself alone.
func ParseTrustedProxies(entries []string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			addr, addrErr := netip.ParseAddr(entry)
			if addrErr != nil {
				return nil, fmt.Errorf("trusted proxy %q is neither an address nor a CIDR range", entry)
			}
			addr = addr.Unmap()
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if prefix.Addr().Is4In6() {
			// Addresses are unmapped before they are compared, so a mapped range must be too.
			if prefix.Bits() < 96 {
				return nil, fmt.Errorf("trusted proxy %q is a range of IPv4-mapped addresses wider than IPv4", entry)
			}
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// clientAddr is the address a request comes from. A request from anyone but a trusted proxy
// is attributed to its TCP peer: the X-Forwarded-For header of such a request is the sender's
// own claim. From a trusted proxy, the header is read from the right, where the proxies
// appended what they saw: the first address that is not a trusted proxy is the client. Only
// the right-hand entries are believed, up to the first one that is not a trusted proxy; the
// client can write anything to the left of it. An entry that is no address ends the walk, and
// so does a header that is all trusted proxies: the answer is then the leftmost trusted
// address read, or the peer. For a sender outside the trusted ranges the answer is never its own
// choice; one inside them can name any client, so only proxies belong in them.
func clientAddr(r *http.Request, trusted []netip.Prefix) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	client, _ := netip.ParseAddr(host)
	client = client.Unmap()
	if !isTrusted(client, trusted) {
		return client
	}
	var forwarded []string
	for _, line := range r.Header.Values("X-Forwarded-For") {
		for _, entry := range strings.Split(line, ",") {
			forwarded = append(forwarded, strings.TrimSpace(entry))
		}
	}
	for i := len(forwarded) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(forwarded[i])
		if err != nil {
			return client
		}
		client = addr.Unmap()
		if !isTrusted(client, trusted) {
			return client
		}
	}
	return client
}
