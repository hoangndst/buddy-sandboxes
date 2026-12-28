package connectors

import (
	"fmt"
	"testing"
)

func TestBrokerTransportCacheLRUEviction(t *testing.T) {
	b := NewBroker(BrokerConfig{})

	for i := 0; i < maxCachedTransports; i++ {
		_ = b.transportForHost(fmt.Sprintf("svc-%d.example.com:443", i))
	}
	if got := len(b.transports); got != maxCachedTransports {
		t.Fatalf("cache size = %d, want %d", got, maxCachedTransports)
	}

	// Touch svc-0 so svc-1 becomes the least recently used entry.
	_ = b.transportForHost("svc-0.example.com:443")

	_ = b.transportForHost("overflow.example.com:443")
	if got := len(b.transports); got != maxCachedTransports {
		t.Fatalf("cache size after eviction = %d, want %d", got, maxCachedTransports)
	}
	if _, ok := b.transports["svc-0.example.com:443"]; !ok {
		t.Fatalf("expected recently used svc-0 to remain in cache")
	}
	if _, ok := b.transports["svc-1.example.com:443"]; ok {
		t.Fatalf("expected least recently used svc-1 to be evicted")
	}
	if _, ok := b.transports["overflow.example.com:443"]; !ok {
		t.Fatalf("expected new overflow host to be inserted")
	}
}
