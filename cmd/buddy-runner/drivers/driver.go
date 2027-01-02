package drivers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
)

// Event types emitted by bidirectional runner drivers.
const (
	EventStatus        = "status"
	EventReasoning     = "reasoning"
	EventMessage       = "message"
	EventPlan          = "plan"
	EventToolCall      = "tool_call"
	EventToolResult    = "tool_result"
	EventFileChange    = "file_change"
	EventSubagent      = "subagent"
	EventUsage         = "usage"
	EventWarning       = "warning"
	EventError         = "error"
	EventInputRequired = "input_required"
	EventInputResponse = "input_response"
	EventLog           = "log"
)

// Control frame types sent from buddy-api to buddy-runner over exec stdin.
const (
	ControlInputResponse = "input_response"
	ControlSteer         = "steer"
	ControlCancel        = "cancel"
	PhaseFailed          = "failed"
)

// Canonical ACP-aligned tool kinds emitted on tool_call and tool_result events.
const (
	ToolKindRead     = "read"
	ToolKindEdit     = "edit"
	ToolKindDelete   = "delete"
	ToolKindMove     = "move"
	ToolKindSearch   = "search"
	ToolKindExecute  = "execute"
	ToolKindThink    = "think"
	ToolKindFetch    = "fetch"
	ToolKindSubagent = "subagent"
	ToolKindOther    = "other"
)

// PlanEntry represents one step inside a canonical plan snapshot event.
type PlanEntry struct {
	Content  string `json:"content"`
	Status   string `json:"status"`
	Priority string `json:"priority,omitempty"`
}

// Event is a normalized event produced by any driver.
// Incremental output chunks (for example long-running tool commands) carry data["delta"] = true.
type Event struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

// RunConfig configures a driver session.
type RunConfig struct {
	Binary       string
	Args         []string
	WorkDir      string
	Env          []string
	SessionID    string
	Model        string
	SystemPrompt string
	SkillsRoots  []string
}

// InputResponse carries a user decision or elicitation answer back to the driver.
type InputResponse struct {
	RequestID string         `json:"request_id"`
	Decision  string         `json:"decision,omitempty"`  // "approve" | "deny"
	OptionID  string         `json:"option_id,omitempty"` // opaque harness option identifier
	Answers   map[string]any `json:"answers,omitempty"`
	Message   string         `json:"message,omitempty"`
}

// ControlFrame represents a JSON line delivered over exec stdin from buddy-api.
type ControlFrame struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id,omitempty"`
	Decision  string         `json:"decision,omitempty"`
	OptionID  string         `json:"option_id,omitempty"`
	Answers   map[string]any `json:"answers,omitempty"`
	Message   string         `json:"message,omitempty"`
}

// ParseControlFrame decodes a single JSON control line.
func ParseControlFrame(line []byte) (ControlFrame, error) {
	var f ControlFrame
	if err := json.Unmarshal(line, &f); err != nil {
		return ControlFrame{}, err
	}
	return f, nil
}

// ForEachLine reads newline-delimited records of arbitrary length without bufio.Scanner's 1 MiB limit.
func ForEachLine(r io.Reader, fn func([]byte)) error {
	if r == nil {
		return nil
	}
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimRight(line, "\r\n")
			fn(line)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// Driver defines the bidirectional contract implemented by every harness driver.
type Driver interface {
	Start(ctx context.Context, cfg RunConfig) error
	SendPrompt(ctx context.Context, prompt string) error
	RespondInput(ctx context.Context, resp InputResponse) error
	Cancel(ctx context.Context) error
	Events() <-chan Event
	SessionID() string
	Close() error
}

// Process abstracts a bidirectional stdio subprocess for testing without spawning real binaries.
type Process interface {
	Stdin() io.WriteCloser
	Stdout() io.ReadCloser
	Stderr() io.ReadCloser
	Wait() error
	Kill() error
}

// ProcessStarter starts a subprocess from binary, args, workDir, and env.
type ProcessStarter func(
	ctx context.Context,
	binary string,
	args []string,
	workDir string,
	env []string,
) (Process, error)

const (
	// EnvPlatformMCPURL is the internal Platform MCP endpoint URL env var.
	EnvPlatformMCPURL = "BUDDY_PLATFORM_MCP_URL"
	// EnvPlatformMCPToken is the raw bmcp_ capability token env var.
	EnvPlatformMCPToken = "BUDDY_PLATFORM_MCP_TOKEN"
	// HeaderPlatformMCPToken is the HTTP header carrying the capability token.
	HeaderPlatformMCPToken = "X-Buddy-Platform-MCP-Token"

	// EnvBrokerURL is the connector gateway base URL env var.
	EnvBrokerURL = "BUDDY_BROKER_URL"
	// EnvBrokerToken is the execution-scoped connector capability token env var.
	EnvBrokerToken = "BUDDY_BROKER_TOKEN"
	// HeaderConnectorToken is the HTTP header carrying the connector capability token.
	HeaderConnectorToken = "X-Buddy-Connector-Token"

	// DefaultConnectorsFile is the secret-free connector index written by buddy-api.
	DefaultConnectorsFile = "/run/buddy/connectors.json"
)

var safeConnectorSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// BoundMCPServer describes a single HTTP MCP server configured for a harness run.
type BoundMCPServer struct {
	Name       string
	URL        string
	HeaderName string
	HeaderEnv  string
	Token      string
}

type connectorIndexEntry struct {
	Slug string `json:"slug"`
	Kind string `json:"kind"`
	Lazy bool   `json:"lazy,omitempty"`
}

// PlatformMCPConfigFromEnv extracts BUDDY_PLATFORM_MCP_URL and BUDDY_PLATFORM_MCP_TOKEN
// from a KEY=VALUE environment slice. Returns empty strings if either value is missing.
func PlatformMCPConfigFromEnv(env []string) (url, token string) {
	for _, entry := range env {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch k {
		case EnvPlatformMCPURL:
			url = strings.TrimSpace(v)
		case EnvPlatformMCPToken:
			token = strings.TrimSpace(v)
		}
	}
	if url == "" || token == "" {
		return "", ""
	}
	return url, token
}

// BrokerConfigFromEnv extracts BUDDY_BROKER_URL and BUDDY_BROKER_TOKEN from a KEY=VALUE
// environment slice. Returns empty strings if either value is missing.
func BrokerConfigFromEnv(env []string) (url, token string) {
	for _, entry := range env {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch k {
		case EnvBrokerURL:
			url = strings.TrimSpace(v)
		case EnvBrokerToken:
			token = strings.TrimSpace(v)
		}
	}
	if url == "" || token == "" {
		return "", ""
	}
	return url, token
}

// BoundMCPServersFromEnv returns the built-in Platform MCP server (when configured)
// followed by any bound kind="mcp" connectors listed in DefaultConnectorsFile.
func BoundMCPServersFromEnv(env []string) []BoundMCPServer {
	return BoundMCPServersFromEnvAndFile(env, DefaultConnectorsFile)
}

// BoundMCPServersFromEnvAndFile behaves like BoundMCPServersFromEnv with an explicit
// connectors index file path. Missing or invalid connector index files are ignored.
func BoundMCPServersFromEnvAndFile(env []string, connectorsPath string) []BoundMCPServer {
	out := make([]BoundMCPServer, 0, 4)
	if mcpURL, mcpToken := PlatformMCPConfigFromEnv(env); mcpURL != "" && mcpToken != "" {
		out = append(out, BoundMCPServer{
			Name:       "buddy-platform",
			URL:        mcpURL,
			HeaderName: HeaderPlatformMCPToken,
			HeaderEnv:  EnvPlatformMCPToken,
			Token:      mcpToken,
		})
	}
	brokerURL, brokerToken := BrokerConfigFromEnv(env)
	if brokerURL == "" || brokerToken == "" || connectorsPath == "" {
		return out
	}
	raw, err := os.ReadFile(connectorsPath)
	if err != nil {
		return out
	}
	var entries []connectorIndexEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return out
	}
	baseURL := strings.TrimRight(brokerURL, "/")
	seen := map[string]bool{"buddy-platform": true}
	for _, e := range entries {
		if !strings.EqualFold(strings.TrimSpace(e.Kind), "mcp") {
			continue
		}
		if e.Lazy {
			continue
		}
		slug := strings.ToLower(strings.TrimSpace(e.Slug))
		if !safeConnectorSlugRe.MatchString(slug) || seen[slug] {
			continue
		}
		seen[slug] = true
		out = append(out, BoundMCPServer{
			Name:       slug,
			URL:        baseURL + "/mcp/" + slug,
			HeaderName: HeaderConnectorToken,
			HeaderEnv:  EnvBrokerToken,
			Token:      brokerToken,
		})
	}
	return out
}
