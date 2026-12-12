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

func TestLoadRuntimeConfigRequiresCompleteGitHubSignInSettings(t *testing.T) {
	values := map[string]string{
		"BUDDY_DATABASE_URL":                         "postgres://user:pass@localhost:5432/buddy",
		"BUDDY_CREDENTIAL_ENCRYPTION_KEYS_FILE":      "/etc/buddy/keys.json",
		"BUDDY_CREDENTIAL_ENCRYPTION_ACTIVE_VERSION": "1",
		"EGRESS_GATEWAY_HMAC_SECRET":                 "hmac-secret-material-which-is-long-enough",
		"BUDDY_NAMESPACE_PROVISIONING_ENABLED":       "true",
		"BUDDY_PERSONAL_TENANT_LIMIT":                "100",
		"BUDDY_PROVISIONING_CONCURRENCY":             "4",
		"BUDDY_TENANT_POLICY_VERSION":                "v1",
		"BUDDY_TENANT_POLICY_TEMPLATE":               `{"resourceQuota":{"pods":"10","requests.cpu":"4","requests.memory":"8Gi","limits.cpu":"8","limits.memory":"16Gi","persistentvolumeclaims":"5","requests.storage":"50Gi"},"defaultRequests":{"cpu":"100m","memory":"256Mi"},"defaultLimits":{"cpu":"1","memory":"1Gi"}}`,
		"BUDDY_GITHUB_SIGNIN_ENABLED":                "true",
		"BUDDY_GITHUB_OAUTH_CLIENT_ID":               "oauth-client",
		"BUDDY_GITHUB_OAUTH_CLIENT_SECRET":           "oauth-secret",
		"BUDDY_GITHUB_API_CALLBACK_URL":              "https://api.buddy.example/api/v1/auth/github/callback",
		"BUDDY_GITHUB_UI_CALLBACK_URL":               "https://ui.buddy.example/auth/github/callback",
	}
	getenv := func(key string) string { return values[key] }
	if _, err := loadRuntimeConfig(getenv); err != nil {
		t.Fatalf("complete GitHub sign-in configuration rejected: %v", err)
	}
	values["BUDDY_GITHUB_UI_CALLBACK_ALLOWLIST"] = "https://bsbx.hoangndst.com/auth/github/callback,http://localhost:3000/auth/github/callback,https://buddy-sandboxes-*-hoangndsts-projects.vercel.app/auth/github/callback"
	cfg, err := loadRuntimeConfig(getenv)
	if err != nil {
		t.Fatalf("valid GitHub UI callback allowlist rejected: %v", err)
	}
	if len(cfg.githubUICallbackAllowlist) != 3 {
		t.Fatalf("unexpected allowlist length: %d", len(cfg.githubUICallbackAllowlist))
	}
	values["BUDDY_GITHUB_UI_CALLBACK_ALLOWLIST"] = "https://*.vercel.app/auth/github/callback"
	if _, err := loadRuntimeConfig(getenv); err == nil {
		t.Fatal("broad *.vercel.app wildcard accepted")
	}
	delete(values, "BUDDY_GITHUB_UI_CALLBACK_ALLOWLIST")
	delete(values, "BUDDY_GITHUB_OAUTH_CLIENT_SECRET")
	if _, err := loadRuntimeConfig(getenv); err == nil {
		t.Fatal("incomplete GitHub OAuth credentials accepted")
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
