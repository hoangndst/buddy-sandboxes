package main

import (
	"testing"
	"time"
)

func TestLoadRuntimeConfig(t *testing.T) {
	values := map[string]string{
		"BUDDY_DATABASE_URL":                         "postgres://user:pass@localhost:5432/buddy",
		"BUDDY_CREDENTIAL_ENCRYPTION_KEYS_FILE":      "/etc/buddy/keys.json",
		"BUDDY_CREDENTIAL_ENCRYPTION_ACTIVE_VERSION": "1",
		"EGRESS_GATEWAY_HMAC_SECRET":                 "hmac-secret-material-which-is-long-enough",
	}
	getenv := func(key string) string { return values[key] }
	config, err := loadRuntimeConfig(getenv)
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if config.databaseURL != values["BUDDY_DATABASE_URL"] || config.encryptionKeys != values["BUDDY_CREDENTIAL_ENCRYPTION_KEYS_FILE"] ||
		config.activeKeyVersion != 1 || string(config.hmac) != values["EGRESS_GATEWAY_HMAC_SECRET"] || config.authTokenTTL != 90*24*time.Hour {
		t.Fatalf("unexpected config: %+v", config)
	}
	values["BUDDY_AUTH_TOKEN_TTL"] = "240h"
	configured, err := loadRuntimeConfig(getenv)
	if err != nil || configured.authTokenTTL.String() != "240h0m0s" {
		t.Fatalf("configured token TTL = %v, %v", configured.authTokenTTL, err)
	}

	for key, invalid := range map[string]string{
		"BUDDY_DATABASE_URL":                         "",
		"BUDDY_CREDENTIAL_ENCRYPTION_KEYS_FILE":      "",
		"BUDDY_CREDENTIAL_ENCRYPTION_ACTIVE_VERSION": "bad",
		"EGRESS_GATEWAY_HMAC_SECRET":                 "short",
		"BUDDY_AUTH_TOKEN_TTL":                       "0s",
		"BUDDY_WS_ALLOWED_ORIGINS":                   "https://example.test/path",
	} {
		copyValues := map[string]string{}
		for k, v := range values {
			copyValues[k] = v
		}
		copyValues[key] = invalid
		if _, err := loadRuntimeConfig(func(name string) string { return copyValues[name] }); err == nil {
			t.Errorf("invalid %s accepted", key)
		}
	}
}

func TestParseWSAllowedOrigins(t *testing.T) {
	origins, err := parseWSAllowedOrigins("https://buddy-sandboxes-*-hoangndsts-projects.vercel.app,https://bsbx.hoangndst.com")
	if err != nil {
		t.Fatalf("valid exact and wildcard origins rejected: %v", err)
	}
	if len(origins) != 2 || origins[0] != "https://buddy-sandboxes-*-hoangndsts-projects.vercel.app" || origins[1] != "https://bsbx.hoangndst.com" {
		t.Fatalf("unexpected parsed origins: %#v", origins)
	}
	for _, invalid := range []string{
		"https://*.vercel.app/path",
		"https://*.*.vercel.app",
		"https://user@*.vercel.app",
	} {
		if _, err := parseWSAllowedOrigins(invalid); err == nil {
			t.Errorf("invalid origin pattern %q accepted", invalid)
		}
	}
}

func TestLoadAuthTokenTTL(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
		want  time.Duration
		valid bool
	}{
		{name: "default", valid: true, want: 90 * 24 * time.Hour},
		{name: "configured", value: "240h", valid: true, want: 240 * time.Hour},
		{name: "minimum", value: "1ns", valid: true, want: time.Nanosecond},
		{name: "maximum", value: "8760h", valid: true, want: 365 * 24 * time.Hour},
		{name: "zero", value: "0s"},
		{name: "negative", value: "-1h"},
		{name: "above maximum", value: "8760h1ns"},
		{name: "invalid", value: "later"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadAuthTokenTTL(func(key string) string { return tc.value })
			if (err == nil) != tc.valid {
				t.Fatalf("loadAuthTokenTTL() error = %v, valid = %v", err, tc.valid)
			}
			if err == nil && got != tc.want {
				t.Fatalf("loadAuthTokenTTL() = %s, want %s", got, tc.want)
			}
		})
	}
}
