package identity

import (
	"errors"
	"net/mail"
	"strings"
	"unicode"
)

var ErrInvalidEmail = errors.New("invalid email address")

// NormalizeAndValidateEmail trims, lowercases, and validates an email address.
func NormalizeAndValidateEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 254 || strings.IndexFunc(trimmed, unicode.IsControl) >= 0 || strings.ContainsAny(trimmed, " \t\r\n<>") {
		return "", ErrInvalidEmail
	}
	parsed, err := mail.ParseAddress(trimmed)
	if err != nil || parsed.Name != "" {
		return "", ErrInvalidEmail
	}
	normalized := strings.ToLower(strings.TrimSpace(parsed.Address))
	local, domain, ok := strings.Cut(normalized, "@")
	if !ok || local == "" || domain == "" || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", ErrInvalidEmail
	}
	return normalized, nil
}
