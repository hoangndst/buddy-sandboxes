package egressgateway

import (
	"net"
	"testing"
)

func TestValidatePublicIPBlocksSpecialRanges(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.1",
		"169.254.169.254",
		"100.64.0.1",
		"192.0.0.1",
		"192.0.2.1",
		"198.18.0.1",
		"198.51.100.1",
		"203.0.113.1",
		"240.0.0.1",
		"64:ff9b::1",
		"64:ff9b:1::1",
		"100::1",
		"2001:db8::1",
		"::1",
		"fe80::1",
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("failed to parse IP %q", raw)
		}
		if err := ValidatePublicIP(ip); err == nil {
			t.Errorf("expected ValidatePublicIP(%s) to fail", raw)
		}
	}

	allowed := []string{
		"1.1.1.1",
		"8.8.8.8",
		"140.82.121.4",
	}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("failed to parse IP %q", raw)
		}
		if err := ValidatePublicIP(ip); err != nil {
			t.Errorf("expected ValidatePublicIP(%s) to succeed, got %v", raw, err)
		}
	}
}
