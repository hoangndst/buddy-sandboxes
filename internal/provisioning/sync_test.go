package provisioning

import (
	"context"
	"testing"
	"time"
)

func TestPublisherRefreshesReadinessWhenProvisioningDisabled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	refreshed := make(chan struct{}, 1)
	published := make(chan struct{}, 1)
	p := &Publisher{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.run(ctx, false,
			func(context.Context) error { published <- struct{}{}; return nil },
			func(context.Context) error { refreshed <- struct{}{}; cancel(); return nil },
			time.Millisecond, time.Millisecond)
	}()
	select {
	case <-refreshed:
	case <-time.After(time.Second):
		t.Fatal("readiness refresh did not run while provisioning was disabled")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publisher did not stop after cancellation")
	}
	select {
	case <-published:
		t.Fatal("publisher created a Tenant while provisioning was disabled")
	default:
	}
}
