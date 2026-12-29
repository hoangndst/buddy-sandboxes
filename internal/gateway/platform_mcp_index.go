package gateway

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
)

const (
	maxConnectorsIndexBytes    = 4096 // 4 KiB
	maxConnectorIndexDescChars = 120
)

// ConnectorIndexEntry is a secret-free summary written into <buddy_connectors> and /run/buddy/connectors.json.
type ConnectorIndexEntry struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"displayName,omitempty"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind"`
	ProxyURL    string `json:"proxyUrl"`
	Lazy        bool   `json:"lazy,omitempty"`
}

func sanitizeConnectorIndexText(s string, maxChars int) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsControl(r) {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		switch r {
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteRune(r)
		}
		lastSpace = r == ' '
	}
	out := strings.TrimSpace(b.String())
	if maxChars > 0 {
		runes := []rune(out)
		if len(runes) > maxChars {
			out = strings.TrimSpace(string(runes[:maxChars])) + "..."
		}
	}
	return out
}

// RenderBuddyConnectorsIndex renders the compact <buddy_connectors> startup block (max 4 KiB)
// assuming the standard read/proxy Platform MCP tools are enabled and HasScheduleWrite is false.
// Returns nil when entries is empty.
func RenderBuddyConnectorsIndex(entries []ConnectorIndexEntry) []byte {
	return RenderBuddyConnectorsIndexWithCaps(entries, PlatformMCPCapabilities{
		HasConnectorsRead: true,
		HasCallConnector:  true,
		HasSearchTools:    true,
		HasCallTool:       true,
		HasScheduleRead:   true,
	})
}

// RenderBuddyConnectorsIndexWithCaps renders the compact <buddy_connectors> startup block (max 4 KiB),
// tailoring the footer strictly to the active Platform MCP capabilities.
// Returns nil when entries is empty.
func RenderBuddyConnectorsIndexWithCaps(entries []ConnectorIndexEntry, caps PlatformMCPCapabilities) []byte {
	if len(entries) == 0 {
		return nil
	}
	const (
		header = "<buddy_connectors>\nBound connectors:\n"
		trunc  = "- ... (truncated; call list_connectors for full list)\n"
	)

	var hasHTTP, hasMCP, hasGit bool
	for _, e := range entries {
		switch e.Kind {
		case "", connectors.KindHTTP:
			hasHTTP = true
		case connectors.KindMCP:
			hasMCP = true
		case connectors.KindGit:
			hasGit = true
		}
	}

	tail := renderConnectorsIndexFooter(hasHTTP, hasMCP, hasGit, caps)

	var b strings.Builder
	b.WriteString(header)
	budget := maxConnectorsIndexBytes - len(tail) - len(trunc)
	for _, e := range entries {
		line := formatConnectorIndexLine(e, caps)
		if b.Len()+len(line) > budget {
			b.WriteString(trunc)
			break
		}
		b.WriteString(line)
	}
	b.WriteString(tail)
	return []byte(b.String())
}

func renderConnectorsIndexFooter(hasHTTP, hasMCP, hasGit bool, caps PlatformMCPCapabilities) string {
	var tailBuf strings.Builder
	if hasHTTP && !caps.HasCallConnector {
		tailBuf.WriteString("For http connectors, send requests to $BUDDY_BROKER_URL/c/<slug> with header X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN.\n")
	}
	if hasMCP && !(caps.HasSearchTools && caps.HasCallTool) {
		tailBuf.WriteString("For mcp connectors, send JSON-RPC requests to $BUDDY_BROKER_URL/mcp/<slug> with header X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN.\n")
	}
	if hasGit {
		tailBuf.WriteString("For git connectors, use Git smart-HTTP against $BUDDY_BROKER_URL/git/<slug> with header X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN.\n")
	}

	activeTools := make([]string, 0, 8)
	if caps.HasConnectorsRead {
		activeTools = append(activeTools, "list_connectors", "describe_connector")
	}
	if hasHTTP && caps.HasCallConnector {
		activeTools = append(activeTools, toolCallConnector)
	}
	if hasMCP && caps.HasSearchTools {
		activeTools = append(activeTools, toolSearchTools)
	}
	if hasMCP && caps.HasCallTool {
		activeTools = append(activeTools, toolCallTool)
	}
	if caps.HasScheduleRead {
		activeTools = append(activeTools, "list_schedules")
	}
	if caps.HasScheduleWrite {
		activeTools = append(activeTools, "create_schedule", "update_schedule", "delete_schedule")
	}
	if len(activeTools) > 0 {
		tailBuf.WriteString("buddy-platform tools: ")
		tailBuf.WriteString(strings.Join(activeTools, ", "))
		tailBuf.WriteString(".\n")
	}
	tailBuf.WriteString("Connectors are for configured external services; public URLs can be accessed directly.\n")
	tailBuf.WriteString("</buddy_connectors>")
	return tailBuf.String()
}

func formatConnectorIndexLine(e ConnectorIndexEntry, caps PlatformMCPCapabilities) string {
	kind := e.Kind
	if kind == "" {
		kind = connectors.KindHTTP
	}
	label := sanitizeConnectorIndexText(e.Description, maxConnectorIndexDescChars)
	if label == "" {
		label = sanitizeConnectorIndexText(e.DisplayName, maxConnectorIndexDescChars)
	}
	if kind == connectors.KindMCP && e.Lazy {
		if label != "" {
			return fmt.Sprintf("- %s (mcp, lazy): %s\n", e.Slug, label)
		}
		return fmt.Sprintf("- %s (mcp, lazy)\n", e.Slug)
	}
	includeURL := true
	urlPart := "$BUDDY_BROKER_URL/c/" + e.Slug
	switch kind {
	case connectors.KindHTTP:
		includeURL = !caps.HasCallConnector
	case connectors.KindMCP:
		includeURL = !(caps.HasSearchTools && caps.HasCallTool)
		urlPart = "$BUDDY_BROKER_URL/mcp/" + e.Slug
	case connectors.KindGit:
		urlPart = "$BUDDY_BROKER_URL/git/" + e.Slug
	}
	if !includeURL {
		if label != "" {
			return fmt.Sprintf("- %s (%s): %s\n", e.Slug, kind, label)
		}
		return fmt.Sprintf("- %s (%s)\n", e.Slug, kind)
	}
	if label != "" {
		return fmt.Sprintf("- %s (%s): %s | url=%s\n", e.Slug, kind, label, urlPart)
	}
	return fmt.Sprintf("- %s (%s) | url=%s\n", e.Slug, kind, urlPart)
}

// AppendBuddyConnectorsIndexWithCaps appends <buddy_connectors> tailored to caps to systemPromptText
// without altering SessionFingerprint.
func AppendBuddyConnectorsIndexWithCaps(systemPromptText []byte, entries []ConnectorIndexEntry, caps PlatformMCPCapabilities) []byte {
	block := RenderBuddyConnectorsIndexWithCaps(entries, caps)
	if len(block) == 0 {
		return systemPromptText
	}
	trimmed := bytes.TrimRight(systemPromptText, "\n")
	if len(trimmed) == 0 {
		return block
	}
	out := make([]byte, 0, len(trimmed)+2+len(block))
	out = append(out, trimmed...)
	out = append(out, '\n', '\n')
	out = append(out, block...)
	return out
}

// AppendBuddyConnectorsIndex appends <buddy_connectors> to systemPromptText without altering SessionFingerprint.
// It uses the legacy default capability set with HasScheduleWrite disabled.
func AppendBuddyConnectorsIndex(systemPromptText []byte, entries []ConnectorIndexEntry) []byte {
	return AppendBuddyConnectorsIndexWithCaps(systemPromptText, entries, PlatformMCPCapabilities{
		HasConnectorsRead: true,
		HasCallConnector:  true,
		HasSearchTools:    true,
		HasCallTool:       true,
		HasScheduleRead:   true,
	})
}
