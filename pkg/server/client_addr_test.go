package server

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParseTrustedProxies(t *testing.T) {
	got, err := ParseTrustedProxies([]string{"172.16.0.0/12", " 10.1.2.3 ", "2001:db8::1", "::ffff:192.0.2.9", "192.0.2.77/24", "::ffff:172.16.0.0/108", ""})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"172.16.0.0/12", "10.1.2.3/32", "2001:db8::1/128", "192.0.2.9/32", "192.0.2.0/24", "172.16.0.0/12"}
	var gotStrings []string
	for _, prefix := range got {
		gotStrings = append(gotStrings, prefix.String())
	}
	if diff := cmp.Diff(want, gotStrings); diff != "" {
		t.Errorf("prefixes (-want +got):\n%s", diff)
	}

	if got, err := ParseTrustedProxies(nil); err != nil || len(got) != 0 {
		t.Errorf("no entries = %v, %v, want none", got, err)
	}
	for _, bad := range []string{"proxy.local", "10.0.0.0/33", "10.0.0.1/x", "::ffff:10.0.0.0/64"} {
		if _, err := ParseTrustedProxies([]string{"10.0.0.1", bad}); err == nil || !strings.Contains(err.Error(), bad) {
			t.Errorf("%q: error = %v, want one naming the entry", bad, err)
		}
	}
}

func TestClientAddr(t *testing.T) {
	trusted, err := ParseTrustedProxies([]string{"172.16.0.0/12", "2001:db8:ff::/48"})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		peer    string
		headers []string
		trusted []netip.Prefix
		want    string
	}{
		{"no proxies configured ignores the header", "172.18.0.2:1234", []string{"198.51.100.7"}, nil, "172.18.0.2"},
		{"untrusted peer with a spoofed header", "203.0.113.5:1234", []string{"198.51.100.7"}, trusted, "203.0.113.5"},
		{"trusted peer without a header", "172.18.0.2:1234", nil, trusted, "172.18.0.2"},
		{"trusted peer with an empty header", "172.18.0.2:1234", []string{""}, trusted, "172.18.0.2"},
		{"client behind a proxy", "172.18.0.2:1234", []string{"198.51.100.7"}, trusted, "198.51.100.7"},
		{"spoofed entry left of the client", "172.18.0.2:1234", []string{"6.6.6.6, 198.51.100.7"}, trusted, "198.51.100.7"},
		{"spoofed entries around a proxy hop", "172.18.0.2:1234", []string{"6.6.6.6, 198.51.100.7, 172.19.0.3"}, trusted, "198.51.100.7"},
		{"a spoofed trusted address left of the client", "172.18.0.2:1234", []string{"172.20.0.9, 198.51.100.7"}, trusted, "198.51.100.7"},
		{"garbage left of the client", "172.18.0.2:1234", []string{"nonsense, 198.51.100.7"}, trusted, "198.51.100.7"},
		{"garbage right of the client", "172.18.0.2:1234", []string{"198.51.100.7, nonsense"}, trusted, "172.18.0.2"},
		{"garbage after a trusted hop", "172.18.0.2:1234", []string{"6.6.6.6, nonsense, 172.19.0.3"}, trusted, "172.19.0.3"},
		{"only trusted entries give the leftmost", "172.18.0.2:1234", []string{"172.20.0.9, 172.19.0.3"}, trusted, "172.20.0.9"},
		{"several header lines are read in order", "172.18.0.2:1234", []string{"6.6.6.6", "198.51.100.7", "172.19.0.3"}, trusted, "198.51.100.7"},
		{"a later header line cannot be skipped", "172.18.0.2:1234", []string{"198.51.100.7", "6.6.6.6"}, trusted, "6.6.6.6"},
		{"spaces around entries", "172.18.0.2:1234", []string{" 198.51.100.7 ,  172.19.0.3 "}, trusted, "198.51.100.7"},
		{"IPv6 client and proxy", "[2001:db8:ff::1]:1234", []string{"2001:db8:1:2::9"}, trusted, "2001:db8:1:2::9"},
		{"IPv4-mapped peer", "[::ffff:172.18.0.2]:1234", []string{"198.51.100.7"}, trusted, "198.51.100.7"},
		{"IPv4-mapped client", "172.18.0.2:1234", []string{"::ffff:198.51.100.7"}, trusted, "198.51.100.7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/login", nil)
			r.RemoteAddr = tt.peer
			for _, line := range tt.headers {
				r.Header.Add("X-Forwarded-For", line)
			}
			if got := clientAddr(r, tt.trusted).String(); got != tt.want {
				t.Errorf("clientAddr = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestClientKeyGroupsIPv6By64(t *testing.T) {
	for addr, want := range map[string]string{
		"192.0.2.1":         "192.0.2.1",
		"2001:db8:1:2:f::9": "2001:db8:1:2::/64",
		"2001:db8:1:2::1":   "2001:db8:1:2::/64",
	} {
		if got := clientKey(netip.MustParseAddr(addr)); got != want {
			t.Errorf("clientKey(%s) = %s, want %s", addr, got, want)
		}
	}
}
