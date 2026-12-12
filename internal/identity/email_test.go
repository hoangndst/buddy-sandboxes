package identity

import (
	"errors"
	"testing"
)

func TestNormalizeAndValidateEmail(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"Alice@Example.COM", "alice@example.com"},
		{"  bob+dev@sub.domain.org ", "bob+dev@sub.domain.org"},
	} {
		got, err := NormalizeAndValidateEmail(tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("NormalizeAndValidateEmail(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
		}
	}

	for _, invalid := range []string{
		"",
		"   ",
		"not-an-email",
		"Alice <alice@example.com>",
		"alice@localhost",
		"alice@.example.com",
		"alice@example.com.",
		"alice\nbob@example.com",
	} {
		if _, err := NormalizeAndValidateEmail(invalid); !errors.Is(err, ErrInvalidEmail) {
			t.Errorf("NormalizeAndValidateEmail(%q) err=%v, want ErrInvalidEmail", invalid, err)
		}
	}
}
