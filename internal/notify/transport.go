package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	errDestination = errors.New("notification destination refused")
	dnsLabel       = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// Public routing words only. Tokenized webhook URLs, escaped paths,
	// userinfo, query credentials and fragments are not channel configuration.
	route = regexp.MustCompile(`^(/[a-z][a-z0-9-]{0,23}){0,8}/?$`)
)

func validEndpoint(endpoint string) bool {
	if len(endpoint) > 2048 || strings.ContainsAny(endpoint, "?#%\\") {
		return false
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || !route.MatchString(u.Path) || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		p, err := strconv.ParseUint(port, 10, 16)
		if err != nil || p == 0 {
			return false
		}
	}
	host := strings.ToLower(u.Hostname())
	if addr, err := netip.ParseAddr(host); err == nil {
		return public(addr)
	}
	if len(host) > 253 || !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	// No alternate all-numeric address representations.
	last := host[strings.LastIndexByte(host, '.')+1:]
	return last[0] >= 'a' && last[0] <= 'z'
}

// IsGlobalUnicast deliberately includes a number of non-public networks.
// Only accept allocated global IPv6 unicast, excluding transition mechanisms.
var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	// Azure's host-local platform virtual IP is globally numbered.
	netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func public(addr netip.Addr) bool {
	if addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.Is6() && addr.As16()[0]&0xe0 != 0x20 {
		return false
	}
	for _, prefix := range special {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

type lookupIP func(context.Context, string, string) ([]netip.Addr, error)
type dialIP func(context.Context, string, string) (net.Conn, error)

// Resolve once per attempt, reject mixed answers, then dial a checked literal.
// The HTTP transport still verifies TLS against the original endpoint host.
func dialPublic(lookup lookupIP, dial dialIP) dialIP {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errDestination
		}
		addrs, err := lookup(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(addrs) == 0 {
			return nil, errDestination
		}
		for _, ip := range addrs {
			if !public(ip) {
				return nil, errDestination
			}
		}
		for _, ip := range addrs {
			var c net.Conn
			c, err = dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil || ctx.Err() != nil {
				return c, err
			}
		}
		return nil, err
	}
}

func transport() *http.Transport {
	return &http.Transport{
		DialContext:       dialPublic(net.DefaultResolver.LookupNetIP, (&net.Dialer{}).DialContext),
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10,
	}
}
