package egressgateway

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"
)

var (
	ErrRawIPNotAllowed = errors.New("direct IP literals are forbidden")
	blockedSpecialCIDR []*net.IPNet
)

func init() {
	for _, raw := range []string{
		"100.64.0.0/10",   // carrier-grade NAT (RFC 6598)
		"192.0.0.0/24",    // IETF protocol assignments (RFC 6890)
		"192.0.2.0/24",    // TEST-NET-1 (RFC 5737)
		"198.18.0.0/15",   // benchmarking (RFC 2544)
		"198.51.100.0/24", // TEST-NET-2 (RFC 5737)
		"203.0.113.0/24",  // TEST-NET-3 (RFC 5737)
		"240.0.0.0/4",     // reserved for future use (RFC 1112)
		"64:ff9b::/96",    // NAT64 well-known prefix (RFC 6052)
		"64:ff9b:1::/48",  // NAT64 local-use prefix (RFC 8215)
		"100::/64",        // IPv6 discard-only prefix (RFC 6666)
		"2001:db8::/32",   // IPv6 documentation (RFC 3849)
	} {
		_, cidr, err := net.ParseCIDR(raw)
		if err != nil {
			panic("invalid blocked CIDR: " + raw)
		}
		blockedSpecialCIDR = append(blockedSpecialCIDR, cidr)
	}
}

// ValidatePublicIP verifies that an IP address is a routable public address,
// rejecting loopback, private RFC 1918 subnets, cloud metadata, carrier-grade NAT,
// and unspecified or broadcast addresses.
func ValidatePublicIP(ip net.IP) error {
	if ip == nil {
		return errors.New("nil IP address")
	}

	if ip.IsUnspecified() {
		return fmt.Errorf("unspecified IP forbidden: %s", ip)
	}

	ip4 := ip.To4()
	if ip4 != nil && ip4[0] == 0 {
		return fmt.Errorf("0.0.0.0/8 address block forbidden: %s", ip)
	}

	if ip.IsLoopback() {
		return fmt.Errorf("loopback IP forbidden: %s", ip)
	}

	if ip.IsPrivate() {
		return fmt.Errorf("private RFC 1918 IP forbidden: %s", ip)
	}

	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.Equal(net.ParseIP("169.254.169.254")) {
		return fmt.Errorf("link-local or cloud metadata IP forbidden: %s", ip)
	}

	for _, cidr := range blockedSpecialCIDR {
		if cidr.Contains(ip) {
			return fmt.Errorf("special-purpose IP block %s forbidden: %s", cidr, ip)
		}
	}

	if ip.IsMulticast() || ip.Equal(net.ParseIP("255.255.255.255")) {
		return fmt.Errorf("multicast or broadcast IP forbidden: %s", ip)
	}

	return nil
}

// DialPinnedIP resolves a hostname to IPv4, validates all returned addresses against
// SSRF boundaries, and dials the first validated IP directly to prevent DNS rebinding.
func DialPinnedIP(ctx context.Context, host, port string, resolver *net.Resolver) (net.Conn, error) {
	if net.ParseIP(host) != nil {
		return nil, ErrRawIPNotAllowed
	}

	if resolver == nil {
		resolver = net.DefaultResolver
	}

	resolveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	ips, err := resolver.LookupIP(resolveCtx, "ip4", host)
	if err != nil || len(ips) == 0 {
		return nil, fmt.Errorf("dns resolution failed for %s: %w", host, err)
	}

	for _, ip := range ips {
		if err := ValidatePublicIP(ip); err != nil {
			return nil, err
		}
	}

	targetIP := ips[0]
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	return dialer.DialContext(ctx, "tcp", net.JoinHostPort(targetIP.String(), port))
}
