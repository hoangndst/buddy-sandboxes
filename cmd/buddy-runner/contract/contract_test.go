package contract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadManifestMissingFile(t *testing.T) {
	m, err := LoadManifest(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil || m != nil {
		t.Fatalf("expected (nil, nil), got (%v, %v)", m, err)
	}
}

func TestLoadManifestValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "harness.json")
	body := `{"schemaVersion":1,"name":"opencode","protocol":"acp","acpVersion":1,` +
		`"entrypoint":"/usr/local/bin/opencode","capabilities":{"mcp":true,"skillsDir":"/skills"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "opencode" || m.Protocol != ProtocolACP || m.ACPVersion != 1 ||
		m.Entrypoint != "/usr/local/bin/opencode" || !m.Capabilities.MCP || m.Capabilities.SkillsDir != "/skills" {
		t.Fatalf("unexpected manifest: %+v", m)
	}
}

func TestLoadManifestRejectsInvalid(t *testing.T) {
	cases := map[string]string{
		"bad json":       `{`,
		"bad version":    `{"schemaVersion":2,"name":"x","protocol":"acp"}`,
		"missing name":   `{"schemaVersion":1,"protocol":"acp"}`,
		"unknown proto":  `{"schemaVersion":1,"name":"x","protocol":"grpc"}`,
		"missing schema": `{"name":"x","protocol":"pty"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "harness.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if m, err := LoadManifest(path); err == nil || m != nil {
				t.Fatalf("expected error, got (%v, %v)", m, err)
			}
		})
	}
}

func sampleSpec() *RuntimeSpec {
	return &RuntimeSpec{
		ExecutionID:  "exec-1",
		WorkDir:      "/workspace",
		ApprovalMode: "auto",
		Model: ModelSpec{
			Provider:  "openai",
			ID:        "gpt-test",
			BaseURL:   "https://llm.example.test/v1",
			APIKeyEnv: "OPENAI_API_KEY",
		},
		MCPServers: []MCPServer{{
			Name:        "buddy-platform",
			URL:         "https://gw.example.test/mcp",
			HeaderName:  "X-Buddy-Token",
			HeaderEnv:   "BUDDY_PLATFORM_MCP_TOKEN",
			AutoApprove: true,
		}},
		InstructionsPath: "/run/buddy/system-prompt.md",
		SkillsDir:        "/skills",
		Session:          SessionSpec{ResumeID: "sess-9"},
	}
}

func TestRuntimeSpecSerializationHasNoSecrets(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-super-secret-value")
	t.Setenv("BUDDY_PLATFORM_MCP_TOKEN", "tok-super-secret-value")

	path := filepath.Join(t.TempDir(), "runtime.json")
	if err := WriteRuntimeSpecAtomic(path, sampleSpec()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, secret := range []string{"sk-super-secret-value", "tok-super-secret-value"} {
		if strings.Contains(text, secret) {
			t.Fatalf("runtime spec leaked secret %q: %s", secret, text)
		}
	}
	wants := []string{
		`"apiKeyEnv": "OPENAI_API_KEY"`,
		`"headerEnv": "BUDDY_PLATFORM_MCP_TOKEN"`,
		`"schemaVersion": 1`,
	}
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %s in %s", want, text)
		}
	}

	got, err := LoadRuntimeSpec(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.ExecutionID != "exec-1" || got.Session.ResumeID != "sess-9" || len(got.MCPServers) != 1 ||
		got.MCPServers[0].HeaderEnv != "BUDDY_PLATFORM_MCP_TOKEN" || got.Model.APIKeyEnv != "OPENAI_API_KEY" {
		t.Fatalf("round trip mismatch: %+v", got)
	}
}

func TestRuntimeSpecEmptyMCPServersIsArray(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.json")
	if err := WriteRuntimeSpecAtomic(path, &RuntimeSpec{}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"mcpServers": []`) {
		t.Fatalf("expected empty mcpServers array, got %s", raw)
	}
}

func TestWriteRuntimeSpecAtomicPermissionsAndNoTempLeak(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runtime.json")
	// Pre-existing file with loose permissions must be replaced with 0600.
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteRuntimeSpecAtomic(path, sampleSpec()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected mode 0600, got %o", perm)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected only runtime.json in dir, got %d entries", len(entries))
	}
}

func TestWriteRuntimeSpecAtomicErrors(t *testing.T) {
	if err := WriteRuntimeSpecAtomic(filepath.Join(t.TempDir(), "runtime.json"), nil); err == nil {
		t.Fatal("expected error for nil spec")
	}
	if err := WriteRuntimeSpecAtomic(filepath.Join(t.TempDir(), "missing", "runtime.json"), sampleSpec()); err == nil {
		t.Fatal("expected error for missing directory")
	}
}

// TestImageManifestsValidate keeps image manifests and the contract in sync.
func TestImageManifestsValidate(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "images", "agent-*", "harness.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Skip("no image manifests found")
	}
	for _, path := range paths {
		t.Run(filepath.Base(filepath.Dir(path)), func(t *testing.T) {
			m, err := LoadManifest(path)
			if err != nil {
				t.Fatal(err)
			}
			if m == nil {
				t.Fatal("manifest not loaded")
			}
		})
	}
}

func TestManifestApplyEnv(t *testing.T) {
	m := &Manifest{
		SchemaVersion: SchemaVersion,
		Name:          "custom-acp",
		Protocol:      ProtocolACP,
		StaticEnv: map[string]string{
			"HERMES_DISABLE_LAZY_INSTALLS": "1",
			"EXISTING":                     "should-not-override",
		},
		EnvAlias: map[string]string{
			"CUSTOM_BASE_URL": "OPENAI_BASE_URL",
			"CUSTOM_API_KEY":  "OPENAI_API_KEY",
		},
	}
	got := m.ApplyEnv([]string{
		"EXISTING=keep",
		"OPENAI_BASE_URL=http://proxy:8080/v1",
		"OPENAI_API_KEY=secret",
	})
	envMap := map[string]string{}
	for _, entry := range got {
		k, v, ok := splitEnv(entry)
		if ok {
			envMap[k] = v
		}
	}
	if envMap["EXISTING"] != "keep" {
		t.Fatalf("expected EXISTING=keep, got %q", envMap["EXISTING"])
	}
	if envMap["HERMES_DISABLE_LAZY_INSTALLS"] != "1" {
		t.Fatalf("expected HERMES_DISABLE_LAZY_INSTALLS=1, got %q", envMap["HERMES_DISABLE_LAZY_INSTALLS"])
	}
	if envMap["CUSTOM_BASE_URL"] != "http://proxy:8080/v1" || envMap["CUSTOM_API_KEY"] != "secret" {
		t.Fatalf("expected aliases populated, got %v", envMap)
	}
}

func splitEnv(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '=' {
			return s[:i], s[i+1:], true
		}
	}
	return "", "", false
}

// TestWrapperStaticEnvParity ensures each wrapper mirrors its manifest staticEnv
// and envAlias entries for interactive PTY runs that bypass manifest.ApplyEnv.
func TestWrapperStaticEnvParity(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "images", "agent-*", "harness.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Skip("no image manifests found")
	}
	for _, path := range paths {
		dir := filepath.Dir(path)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			m, err := LoadManifest(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(m.StaticEnv) == 0 && len(m.EnvAlias) == 0 {
				return
			}
			wrappers, err := filepath.Glob(filepath.Join(dir, "*-wrapper.sh"))
			if err != nil {
				t.Fatal(err)
			}
			if len(wrappers) != 1 {
				t.Fatalf("expected 1 wrapper script in %s, got %v", dir, wrappers)
			}
			raw, err := os.ReadFile(wrappers[0])
			if err != nil {
				t.Fatal(err)
			}
			script := string(raw)
			for key, val := range m.StaticEnv {
				want := key + `="${` + key + `:-` + val + `}"`
				if !strings.Contains(script, want) {
					t.Errorf("%s missing staticEnv mirror %s", filepath.Base(wrappers[0]), want)
				}
			}
			for dst, src := range m.EnvAlias {
				want := dst + `="${` + dst + `:-$` + src + `}"`
				if !strings.Contains(script, want) {
					t.Errorf("%s missing envAlias mirror %s", filepath.Base(wrappers[0]), want)
				}
			}
		})
	}
}
