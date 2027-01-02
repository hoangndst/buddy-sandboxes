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
	Arguments       any
	RemarshaledBody []byte
}

func isAllowedMCPMethod(method string) bool {
	switch method {
	case mcpMethodInitialize,
		"ping",
		"tools/list",
		"tools/call",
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
	var toolArgs any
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
		toolArgs = paramsObj["arguments"]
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
		Arguments:       toolArgs,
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

// filterToolsListJSON strictly parses a JSON-RPC response body (rejecting duplicate keys
// at every nesting level and non-object payloads such as batch arrays) and filters
// result.tools[] according to connRules and bindingRules.
// When expectedID is non-empty, the response must carry a matching id or an error is returned.
// When all tools are denied, result.tools is encoded as [].
func filterToolsListJSON(body []byte, expectedID string, connRules, bindingRules []ToolRule) ([]byte, bool, error) {
	val, err := decodeStrictJSONValue(body)
	if err != nil {
		return nil, false, err
	}
	top, ok := val.(map[string]any)
	if !ok {
		return nil, false, fmt.Errorf("%w: response must be a JSON object", errInvalidJSONRPC)
	}

	if expectedID != "" {
		idVal, hasID := top["id"]
		if !hasID {
			return nil, false, fmt.Errorf("%w: response missing id", errInvalidJSONRPC)
		}
		encodedID, err := json.Marshal(idVal)
		if err != nil {
			return nil, false, fmt.Errorf("%w: invalid response id", errInvalidJSONRPC)
		}
		if string(encodedID) != expectedID {
			return nil, false, fmt.Errorf("%w: response id mismatch", errInvalidJSONRPC)
		}
	}

	didFilter := false
	if rawResult, hasResult := top["result"]; hasResult {
		if resultObj, ok := rawResult.(map[string]any); ok {
			if rawTools, hasTools := resultObj["tools"]; hasTools {
				toolsArr, ok := rawTools.([]any)
				if !ok {
					return nil, false, fmt.Errorf("%w: result.tools must be an array", errInvalidJSONRPC)
				}
				filtered := make([]any, 0, len(toolsArr))
				for _, item := range toolsArr {
					toolObj, ok := item.(map[string]any)
					if !ok {
						continue
					}
					name, ok := toolObj["name"].(string)
					if !ok {
						continue
					}
					if ToolVisibleInList(connRules, bindingRules, name) {
						filtered = append(filtered, toolObj)
					}
				}
				resultObj["tools"] = filtered
				top["result"] = resultObj
				didFilter = true
			}
		}
	}

	updatedTop, err := json.Marshal(top)
	if err != nil {
		return nil, false, err
	}
	return updatedTop, didFilter, nil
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
