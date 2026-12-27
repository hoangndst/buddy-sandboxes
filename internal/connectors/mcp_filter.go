package connectors

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	MaxMCPRequestBodyBytes  = 4 << 20  // 4 MiB
	MaxMCPJSONResponseBytes = 10 << 20 // 10 MiB
	MaxMCPSSEEventBytes     = 2 << 20  // 2 MiB
	maxAuditPathSegmentLen  = 128

	jsonRPCErrorMethodNotAllowed = -32601
	jsonRPCErrorToolDenied       = -32003
)

var (
	errBatchNotSupported = errors.New("batch JSON-RPC requests are not supported")
	errInvalidJSONRPC    = errors.New("invalid JSON-RPC request")
	errDuplicateJSONKey  = errors.New("duplicate JSON object key")
	errSSEEventTooLarge  = errors.New("SSE event exceeds maximum size")
)

type parsedMCPRequest struct {
	Method          string
	ID              json.RawMessage
	CanonicalID     string
	ToolName        string
	RemarshaledBody []byte
}

func isAllowedMCPMethod(method string) bool {
	switch method {
	case "initialize",
		"ping",
		"tools/list",
		"tools/call",
		"resources/list",
		"resources/read",
		"prompts/list",
		"prompts/get",
		"completion/complete":
		return true
	default:
		return strings.HasPrefix(method, "notifications/")
	}
}

// parseAndRemarshalMCPRequest decodes a single JSON-RPC object with strict duplicate-key
// detection at every nesting level and re-marshals it so upstream sees the exact payload inspected.
func parseAndRemarshalMCPRequest(raw []byte) (parsedMCPRequest, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return parsedMCPRequest{}, errInvalidJSONRPC
	}
	if trimmed[0] == '[' {
		return parsedMCPRequest{}, errBatchNotSupported
	}
	if trimmed[0] != '{' {
		return parsedMCPRequest{}, errInvalidJSONRPC
	}

	val, err := decodeStrictJSONValue(trimmed)
	if err != nil {
		return parsedMCPRequest{}, err
	}
	obj, ok := val.(map[string]any)
	if !ok {
		return parsedMCPRequest{}, errInvalidJSONRPC
	}

	methodVal := obj["method"]
	method, ok := methodVal.(string)
	if !ok || method == "" {
		return parsedMCPRequest{}, errInvalidJSONRPC
	}

	var idRaw json.RawMessage
	var canonicalID string
	if idVal, hasID := obj["id"]; hasID {
		encodedID, err := json.Marshal(idVal)
		if err != nil {
			return parsedMCPRequest{}, errInvalidJSONRPC
		}
		idRaw = encodedID
		canonicalID = string(encodedID)
	}

	toolName := ""
	if method == mcpMethodToolsCall {
		paramsVal := obj["params"]
		paramsObj, ok := paramsVal.(map[string]any)
		if !ok {
			return parsedMCPRequest{}, fmt.Errorf("%w: tools/call params must be an object", errInvalidJSONRPC)
		}
		nameVal := paramsObj["name"]
		name, ok := nameVal.(string)
		if !ok || name == "" {
			return parsedMCPRequest{}, fmt.Errorf("%w: tools/call params.name must be a non-empty string", errInvalidJSONRPC)
		}
		toolName = name
	}

	remarshaled, err := json.Marshal(obj)
	if err != nil {
		return parsedMCPRequest{}, errInvalidJSONRPC
	}

	return parsedMCPRequest{
		Method:          method,
		ID:              idRaw,
		CanonicalID:     canonicalID,
		ToolName:        toolName,
		RemarshaledBody: remarshaled,
	}, nil
}

func decodeStrictJSONValue(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	val, err := readStrictJSONToken(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errInvalidJSONRPC
	}
	return val, nil
}

func readStrictJSONToken(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, errInvalidJSONRPC
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		obj := make(map[string]any)
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return nil, errInvalidJSONRPC
			}
			key, ok := keyTok.(string)
			if !ok {
				return nil, errInvalidJSONRPC
			}
			if _, exists := obj[key]; exists {
				return nil, fmt.Errorf("%w: %q", errDuplicateJSONKey, key)
			}
			val, err := readStrictJSONToken(dec)
			if err != nil {
				return nil, err
			}
			obj[key] = val
		}
		endTok, err := dec.Token()
		if err != nil || endTok != json.Delim('}') {
			return nil, errInvalidJSONRPC
		}
		return obj, nil
	case '[':
		arr := make([]any, 0)
		for dec.More() {
			val, err := readStrictJSONToken(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		endTok, err := dec.Token()
		if err != nil || endTok != json.Delim(']') {
			return nil, errInvalidJSONRPC
		}
		return arr, nil
	default:
		return nil, errInvalidJSONRPC
	}
}

func jsonRPCErrorPayload(id json.RawMessage, code int, message string) []byte {
	idOut := id
	if len(idOut) == 0 {
		idOut = json.RawMessage("null")
	}
	payload := struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{
		JSONRPC: "2.0",
		ID:      idOut,
	}
	payload.Error.Code = code
	payload.Error.Message = message
	data, _ := json.Marshal(payload)
	return data
}

// filterToolsListJSON filters result.tools[] in a JSON-RPC tools/list response body.
// If expectedID is non-empty and the response carries an id that does not match, the body
// is returned unchanged. When all tools are denied, result.tools is encoded as [].
func filterToolsListJSON(body []byte, expectedID string, connRules, bindingRules []ToolRule) ([]byte, bool, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return body, false, nil
	}
	if len(top) == 0 {
		return body, false, nil
	}
	if expectedID != "" {
		if rawID, hasID := top["id"]; hasID {
			if canonicalJSONID(rawID) != expectedID {
				return body, false, nil
			}
		}
	}
	rawResult, hasResult := top["result"]
	if !hasResult || len(bytes.TrimSpace(rawResult)) == 0 {
		return body, false, nil
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(rawResult, &result); err != nil || result == nil {
		return body, false, nil
	}
	rawTools, hasTools := result["tools"]
	if !hasTools || len(bytes.TrimSpace(rawTools)) == 0 {
		return body, false, nil
	}
	var tools []json.RawMessage
	if err := json.Unmarshal(rawTools, &tools); err != nil || tools == nil {
		return body, false, nil
	}

	filtered := make([]json.RawMessage, 0, len(tools))
	for _, rawTool := range tools {
		var toolObj map[string]json.RawMessage
		if err := json.Unmarshal(rawTool, &toolObj); err != nil {
			continue
		}
		var name string
		if rawName, ok := toolObj["name"]; ok {
			if err := json.Unmarshal(rawName, &name); err != nil {
				continue
			}
		}
		if EvaluateToolPolicy(connRules, bindingRules, name) {
			filtered = append(filtered, rawTool)
		}
	}

	filteredToolsJSON, err := json.Marshal(filtered)
	if err != nil {
		return nil, false, err
	}
	result["tools"] = filteredToolsJSON
	updatedResult, err := json.Marshal(result)
	if err != nil {
		return nil, false, err
	}
	top["result"] = updatedResult
	updatedTop, err := json.Marshal(top)
	if err != nil {
		return nil, false, err
	}
	return updatedTop, true, nil
}

func canonicalJSONID(raw json.RawMessage) string {
	val, err := decodeStrictJSONValue(raw)
	if err != nil {
		return string(bytes.TrimSpace(raw))
	}
	out, err := json.Marshal(val)
	if err != nil {
		return string(bytes.TrimSpace(raw))
	}
	return string(out)
}

// sanitizeAuditPathSegment strips control characters, replaces '/' and '\\' with '_',
// and truncates the result to at most 128 bytes.
func sanitizeAuditPathSegment(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c < 0x20 || c == 0x7f {
			continue
		}
		if c == '/' || c == '\\' {
			c = '_'
		}
		if b.Len() >= maxAuditPathSegmentLen {
			break
		}
		b.WriteByte(c)
	}
	return b.String()
}

// readSSEEvent reads one SSE event bounded by maxBytes.
// It returns non-data lines verbatim, joined data payloads, whether EOF was reached
// after a trailing event, and any error (including errSSEEventTooLarge).
type sseEvent struct {
	metaLines []string
	dataLines []string
	hasData   bool
	rawLines  []string
}

func readSSEEvent(br *bufio.Reader, maxBytes int, onRead func()) (sseEvent, bool, error) {
	var ev sseEvent
	totalBytes := 0
	for {
		line, err := br.ReadString('\n')
		if onRead != nil && len(line) > 0 {
			onRead()
		}
		if len(line) > 0 {
			totalBytes += len(line)
			if totalBytes > maxBytes {
				return ev, false, errSSEEventTooLarge
			}
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				// Blank line terminates an event if anything was accumulated.
				if len(ev.rawLines) > 0 {
					return ev, false, nil
				}
				if err == io.EOF {
					return ev, true, io.EOF
				}
				continue
			}
			ev.rawLines = append(ev.rawLines, trimmed)
			if strings.HasPrefix(trimmed, "data:") {
				ev.hasData = true
				payload := strings.TrimPrefix(trimmed, "data:")
				payload = strings.TrimPrefix(payload, " ")
				ev.dataLines = append(ev.dataLines, payload)
			} else {
				ev.metaLines = append(ev.metaLines, trimmed)
			}
		}
		if err != nil {
			if err == io.EOF {
				if len(ev.rawLines) > 0 {
					return ev, true, nil
				}
				return ev, false, io.EOF
			}
			return ev, false, err
		}
	}
}

func formatSSEEvent(metaLines []string, data string) []byte {
	var buf bytes.Buffer
	for _, line := range metaLines {
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	for _, line := range strings.Split(data, "\n") {
		buf.WriteString("data: ")
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	buf.WriteByte('\n')
	return buf.Bytes()
}

func formatRawSSEEvent(rawLines []string) []byte {
	var buf bytes.Buffer
	for _, line := range rawLines {
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	buf.WriteByte('\n')
	return buf.Bytes()
}
