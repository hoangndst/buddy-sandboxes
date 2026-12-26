package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func TestMapConnectorError(t *testing.T) {
	unknown := errors.New("boom")
	tests := []struct {
		name string
		in   error
		want error
	}{
		{"nil", nil, nil},
		{"not found", fmt.Errorf("wrap: %w", connectors.ErrNotFound), store.ErrNotFound},
		{"conflict", fmt.Errorf("wrap: %w", connectors.ErrConflict), store.ErrConflict},
		{"credential in use", fmt.Errorf("wrap: %w", connectors.ErrCredentialInUse), store.ErrConflict},
		{"invalid input", fmt.Errorf("wrap: %w", connectors.ErrInvalidInput), store.ErrInvalidInput},
		{"unknown passthrough", unknown, unknown},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mapConnectorError(tc.in)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("got %v, want nil", got)
				}
				return
			}
			if !errors.Is(got, tc.want) {
				t.Fatalf("errors.Is(%v, %v) = false", got, tc.want)
			}
		})
	}
}
