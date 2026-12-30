// Package validator provides SSRF guard helpers for user-supplied URLs.
package validator

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
)

const InClusterSuffix = ".svc.cluster.local"

var cgnatBlock = mustCIDR("100.64.0.0/10") // RFC 6598 (CGNAT)
var ipv6ULA = mustCIDR("fc00::/7")         // RFC 4193 (ULA)

// Amazon VPC Lattice answers its service names with addresses in this link-local range.
var latticeBlock = mustCIDR("169.254.171.0/24")

var errNonRoutable = fmt.Errorf("URL resolves to a non-routable address; for an in-cluster target, use a *%s hostname", InClusterSuffix)

// ErrLocalAddress is the error DenyLocal refuses an address with.
var ErrLocalAddress = errors.New("local address not allowed")

// ErrBlockedAddress is the error DenyBlocked refuses an address with.
var ErrBlockedAddress = errors.New("private or local address not allowed")

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(fmt.Sprintf("validator: bad CIDR constant %q: %v", s, err))
	}
	return n
}

// IsBlockedIP returns true for RFC 1918, loopback, link-local, CGNAT, and ULA addresses.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsPrivate() || IsLocalIP(ip) {
		return true
	}
	if cgnatBlock.Contains(ip) {
		return true
	}
	if ipv6ULA.Contains(ip) {
		return true
	}
	return false
}

// IsLocalIP returns true for loopback, link-local and unspecified addresses.
func IsLocalIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

// DenyLocal is a net.Dialer Control function that refuses to connect to the addresses of IsLocalIP, except VPC Lattice.
func DenyLocal(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}

	ip := net.IP(ap.Addr().AsSlice())
	if IsLocalIP(ip) && !latticeBlock.Contains(ip) {
		return ErrLocalAddress
	}

	return nil
}

// DenyBlocked is a net.Dialer Control function that refuses to connect to the addresses of IsBlockedIP.
func DenyBlocked(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}

	if IsBlockedIP(net.IP(ap.Addr().AsSlice())) {
		return ErrBlockedAddress
	}

	return nil
}

type ResolveFunc func(host string) ([]net.IP, error)

// ValidateExternalURL rejects URLs targeting internal/non-routable IPs.
// Pass net.LookupIP for resolveHost in production; nil defaults to it.
func ValidateExternalURL(raw string, resolveHost ResolveFunc) error {
	return ValidateExternalURLAllowing(raw, resolveHost, nil)
}

// ValidateExternalURLAllowing is ValidateExternalURL, except that a hostname whose resolved addresses include a blocked one passes when allow returns true for the full answer.
func ValidateExternalURLAllowing(raw string, resolveHost ResolveFunc, allow func([]net.IP) bool) error {
	if raw == "" {
		return nil
	}
	if resolveHost == nil {
		resolveHost = net.LookupIP
	}

	parsed, parseErr := url.Parse(raw)
	scheme := ""
	if parsed != nil {
		scheme = strings.ToLower(parsed.Scheme)
	}
	if parseErr != nil || scheme == "" || (scheme != "http" && scheme != "https") {
		return fmt.Errorf("URL must use http or https scheme")
	}
	if parsed.Host == "" {
		return fmt.Errorf("URL must include a host (e.g. http://prom.example.com:9090)")
	}

	host := parsed.Hostname()

	// dot-prefixed suffix prevents attacker-registered domains matching (DNS rebinding)
	if inClusterName(host) {
		return nil
	}

	_, _, err := hostAddrs(host, func(h string) ([]net.IP, error) {
		ips, err := resolveHost(h)
		if err != nil {
			return nil, fmt.Errorf("hostname did not resolve (%v); set a publicly resolvable hostname or use a *%s hostname for in-cluster targets", err, InClusterSuffix)
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("hostname did not resolve to any addresses; configure DNS or use a *%s hostname for in-cluster targets", InClusterSuffix)
		}
		return ips, nil
	}, allow)
	return err
}

// inClusterName reports whether host is a name under InClusterSuffix. An IP literal is not, whatever its zone ends in.
func inClusterName(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	return strings.HasSuffix(strings.ToLower(host), InClusterSuffix)
}

// hostAddrs returns the addresses a connection to host may use. A refusal is errNonRoutable, with the address that caused it when there is one.
func hostAddrs(host string, resolve ResolveFunc, allow func([]net.IP) bool) ([]net.IP, net.IP, error) {
	if strings.EqualFold(host, "localhost") {
		return nil, nil, errNonRoutable
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		ip := net.IP(addr.AsSlice())
		if IsBlockedIP(ip) {
			return nil, ip, errNonRoutable
		}
		return []net.IP{ip}, nil, nil
	}

	// DNS: check every resolved A/AAAA record against deny-set
	ips, err := resolve(host)
	if err != nil {
		return nil, nil, err
	}
	for _, ip := range ips {
		if IsBlockedIP(ip) {
			if allow != nil && allow(ips) {
				return ips, nil, nil
			}
			return nil, ip, errNonRoutable
		}
	}
	return ips, nil, nil
}
