// Package contract defines the files exchanged between the runner and an
// agent harness image: a static manifest baked into the image
// (/etc/buddy/harness.json) and a per-execution runtime spec written by the
// runner (/run/buddy/runtime.json).
//
// The runtime spec never carries secret values. Credentials are referenced by
// the name of the environment variable that holds them.
package contract

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SchemaVersion is the current version of both the manifest and runtime spec.
const SchemaVersion = 1

const (
	// DefaultManifestPath is where a harness image declares itself.
	DefaultManifestPath = "/etc/buddy/harness.json"
	// DefaultRuntimeSpecPath is where the runner writes the per-run spec.
	DefaultRuntimeSpecPath = "/run/buddy/runtime.json"
	// EnvRuntimeSpec names the env var pointing a harness at the runtime spec.
	EnvRuntimeSpec = "BUDDY_RUNTIME_SPEC"
)

// Supported harness protocols.
const (
	ProtocolACP    = "acp"
	ProtocolNative = "native"
	ProtocolPTY    = "pty"
)

// Capabilities advertises optional harness features.
type Capabilities struct {
	MCP       bool   `json:"mcp"`
	SkillsDir string `json:"skillsDir,omitempty"`
}

// Manifest describes a harness image.
type Manifest struct {
	SchemaVersion int               `json:"schemaVersion"`
	Name          string            `json:"name"`
	Protocol      string            `json:"protocol"`
	ACPVersion    int               `json:"acpVersion,omitempty"`
	Entrypoint    string            `json:"entrypoint,omitempty"`
	Args          []string          `json:"args,omitempty"`
	StaticEnv     map[string]string `json:"staticEnv,omitempty"`
	EnvAlias      map[string]string `json:"envAlias,omitempty"`
	Capabilities  Capabilities      `json:"capabilities"`
}

// ApplyEnv returns baseEnv with the manifest's StaticEnv and EnvAlias applied
// when the destination key is not already set or empty.
func (m *Manifest) ApplyEnv(baseEnv []string) []string {
	if m == nil || (len(m.StaticEnv) == 0 && len(m.EnvAlias) == 0) {
		return baseEnv
	}
	values := make(map[string]string, len(baseEnv))
	for _, entry := range baseEnv {
		if k, v, ok := strings.Cut(entry, "="); ok {
			values[k] = v
		}
	}
	out := make([]string, len(baseEnv))
	copy(out, baseEnv)
	for k, v := range m.StaticEnv {
		if values[k] == "" {
			out = append(out, k+"="+v)
			values[k] = v
		}
	}
	for dst, src := range m.EnvAlias {
		if values[dst] == "" && values[src] != "" {
			out = append(out, dst+"="+values[src])
			values[dst] = values[src]
		}
	}
	return out
}

// Validate checks the manifest for supported values.
func (m *Manifest) Validate() error {
	if m.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported manifest schemaVersion %d (want %d)", m.SchemaVersion, SchemaVersion)
	}
	if strings.TrimSpace(m.Name) == "" {
		return errors.New("manifest name is required")
	}
	switch m.Protocol {
	case ProtocolACP, ProtocolNative, ProtocolPTY:
	default:
		return fmt.Errorf("unsupported manifest protocol %q", m.Protocol)
	}
	return nil
}

// LoadManifest reads and validates the manifest at path. A missing file is
// not an error: it returns (nil, nil) so images without a manifest keep working.
func LoadManifest(path string) (*Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read manifest %s: %w", path, err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse manifest %s: %w", path, err)
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("manifest %s: %w", path, err)
	}
	return &m, nil
}

// ModelSpec selects the model and names the env var holding its credential.
type ModelSpec struct {
	Provider  string `json:"provider,omitempty"`
	ID        string `json:"id,omitempty"`
	BaseURL   string `json:"baseUrl,omitempty"`
	APIKeyEnv string `json:"apiKeyEnv,omitempty"`
}

// MCPServer describes one MCP endpoint. The header value is read from the
// environment variable named by HeaderEnv; it is never stored in the spec.
type MCPServer struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	HeaderName  string `json:"headerName,omitempty"`
	HeaderEnv   string `json:"headerEnv,omitempty"`
	AutoApprove bool   `json:"autoApprove,omitempty"`
}

// SessionSpec carries session continuation hints.
type SessionSpec struct {
	ResumeID string `json:"resumeId,omitempty"`
}

// RuntimeSpec is the per-execution input handed to a harness.
type RuntimeSpec struct {
	SchemaVersion    int         `json:"schemaVersion"`
	ExecutionID      string      `json:"executionId,omitempty"`
	WorkDir          string      `json:"workDir,omitempty"`
	ApprovalMode     string      `json:"approvalMode,omitempty"`
	Model            ModelSpec   `json:"model"`
	MCPServers       []MCPServer `json:"mcpServers"`
	InstructionsPath string      `json:"instructionsPath,omitempty"`
	SkillsDir        string      `json:"skillsDir,omitempty"`
	Session          SessionSpec `json:"session"`
}

// WriteRuntimeSpecAtomic writes spec to path with mode 0600 using a temp file
// in the same directory followed by a rename, so readers never see a partial file.
func WriteRuntimeSpecAtomic(path string, spec *RuntimeSpec) error {
	if spec == nil {
		return errors.New("runtime spec is nil")
	}
	out := *spec
	out.SchemaVersion = SchemaVersion
	if out.MCPServers == nil {
		out.MCPServers = []MCPServer{}
	}
	raw, err := json.MarshalIndent(&out, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal runtime spec: %w", err)
	}
	raw = append(raw, '\n')

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".runtime-*.json.tmp")
	if err != nil {
		return fmt.Errorf("create temp runtime spec: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("chmod temp runtime spec: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write temp runtime spec: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("sync temp runtime spec: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp runtime spec: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("rename runtime spec: %w", err)
	}
	return nil
}

// LoadRuntimeSpec reads a runtime spec written by WriteRuntimeSpecAtomic.
func LoadRuntimeSpec(path string) (*RuntimeSpec, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read runtime spec %s: %w", path, err)
	}
	var spec RuntimeSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return nil, fmt.Errorf("parse runtime spec %s: %w", path, err)
	}
	if spec.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("unsupported runtime spec schemaVersion %d (want %d)", spec.SchemaVersion, SchemaVersion)
	}
	return &spec, nil
}
