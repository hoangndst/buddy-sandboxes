package connectors

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidateKindAndToolRules(t *testing.T) {
	if err := ValidateKind(KindHTTP); err != nil {
		t.Fatalf("expected http valid, got %v", err)
	}
	if err := ValidateKind(KindMCP); err != nil {
		t.Fatalf("expected mcp valid, got %v", err)
	}
	if err := ValidateKind("grpc"); err == nil {
		t.Fatal("expected invalid kind error")
	}

	valid := []ToolRule{
		{Name: "list_issues", Effect: EffectAllow},
		{Name: "get_*", Effect: EffectAllow},
		{Name: "*", Effect: EffectDeny},
	}
	if err := ValidateToolRules(valid); err != nil {
		t.Fatalf("expected valid tool rules, got %v", err)
	}

	invalidCases := []struct {
		name  string
		rules []ToolRule
	}{
		{"empty name", []ToolRule{{Name: "", Effect: EffectAllow}}},
		{"leading space", []ToolRule{{Name: " foo", Effect: EffectAllow}}},
		{"internal space", []ToolRule{{Name: "foo bar", Effect: EffectAllow}}},
		{"control char", []ToolRule{{Name: "foo\x01", Effect: EffectAllow}}},
		{"mid wildcard", []ToolRule{{Name: "get_*_id", Effect: EffectAllow}}},
		{"invalid effect", []ToolRule{{Name: "foo", Effect: "permit"}}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateToolRules(tc.rules); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestEvaluateToolPolicy(t *testing.T) {
	if EvaluateToolPolicy(nil, nil, "list_issues") {
		t.Fatal("empty policies must deny by default")
	}
	connRules := []ToolRule{
		{Name: "get_*", Effect: EffectAllow},
		{Name: "list_*", Effect: EffectAllow},
		{Name: "delete_*", Effect: EffectDeny},
		{Name: "get_secret", Effect: EffectDeny},
	}
	bindRules := []ToolRule{
		{Name: "get_issue", Effect: EffectAllow},
		{Name: "delete_issue", Effect: EffectAllow},
	}
	if !EvaluateToolPolicy(connRules, bindRules, "get_issue") {
		t.Fatal("expected get_issue to be allowed by both")
	}
	if EvaluateToolPolicy(connRules, bindRules, "list_issues") {
		t.Fatal("expected list_issues to be denied by binding")
	}
	if EvaluateToolPolicy(connRules, bindRules, "delete_issue") {
		t.Fatal("expected delete_issue to be denied by connector explicit deny")
	}
	if EvaluateToolPolicy(connRules, connRules, "get_secret") {
		t.Fatal("expected explicit deny to override wildcard allow")
	}
}

func TestParseMCPRequestPath(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp?v=1", nil)
	slug, err := ParseMCPRequestPath(req)
	if err != nil || slug != "linear-mcp" {
		t.Fatalf("expected linear-mcp, got %q err=%v", slug, err)
	}

	badPaths := []string{
		"/mcp/",
		"/mcp/linear/",
		"/mcp/linear/extra",
		"/mcp/a%2fb",
		"/mcp/../x",
		"/mcp/linear#frag",
		"/c/linear/foo",
	}
	for _, p := range badPaths {
		r := httptest.NewRequest(http.MethodPost, "http://example.com"+p, nil)
		r.RequestURI = p
		if _, err := ParseMCPRequestPath(r); err == nil {
			t.Errorf("expected error for path %q", p)
		}
	}
}

func TestIsAllowedMCPMethod(t *testing.T) {
	allowed := []string{
		"initialize",
		"ping",
		"tools/list",
		"tools/call",
		"completion/complete",
		"notifications/initialized",
	}
	for _, method := range allowed {
		if !isAllowedMCPMethod(method) {
			t.Errorf("expected method %q to be allowed", method)
		}
	}

	denied := []string{
		"resources/list",
		"resources/read",
		"prompts/list",
		"prompts/get",
		"sampling/createMessage",
	}
	for _, method := range denied {
		if isAllowedMCPMethod(method) {
			t.Errorf("expected method %q to be denied", method)
		}
	}
}

func TestParseAndRemarshalMCPRequest(t *testing.T) {
	parsed, err := parseAndRemarshalMCPRequest([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_issue","arguments":{"id":"123"}}}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if parsed.Method != "tools/call" || parsed.ToolName != "get_issue" || parsed.CanonicalID != "1" {
		t.Fatalf("unexpected parsed request: %+v", parsed)
	}

	if _, err := parseAndRemarshalMCPRequest([]byte(`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`)); !errors.Is(err, errBatchNotSupported) {
		t.Fatalf("expected batch error, got %v", err)
	}
	if _, err := parseAndRemarshalMCPRequest([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"safe","name":"danger"}}`)); !errors.Is(err, errDuplicateJSONKey) {
		t.Fatalf("expected duplicate key error, got %v", err)
	}
	if _, err := parseAndRemarshalMCPRequest([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"} trailing`)); err == nil {
		t.Fatal("expected trailing garbage error")
	}
}

func TestFilterToolsListJSON(t *testing.T) {
	raw := []byte(`{"jsonrpc":"2.0","id":7,"result":{"tools":[{"name":"get_issue","description":"a"},{"name":"list_issues"},{"name":"delete_issue"},{"name":"admin_wipe"}],"nextCursor":"abc"}}`)
	connRules := []ToolRule{{Name: "get_*", Effect: EffectAllow}, {Name: "list_*", Effect: EffectAllow}}
	bindRules := []ToolRule{{Name: "get_issue", Effect: EffectAllow}, {Name: "list_issues", Effect: EffectAllow}}

	out, filtered, err := filterToolsListJSON(raw, "7", connRules, bindRules)
	if err != nil || !filtered {
		t.Fatalf("filter failed: filtered=%v err=%v", filtered, err)
	}
	var resp struct {
		Result struct {
			Tools      []map[string]any `json:"tools"`
			NextCursor string           `json:"nextCursor"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatalf("unmarshal filtered: %v", err)
	}
	if len(resp.Result.Tools) != 2 || resp.Result.NextCursor != "abc" {
		t.Fatalf("unexpected filtered response: %s", string(out))
	}

	// All denied must emit [] not null.
	outEmpty, filtered, err := filterToolsListJSON(raw, "7", nil, nil)
	if err != nil || !filtered {
		t.Fatalf("filter empty failed: filtered=%v err=%v", filtered, err)
	}
	if !strings.Contains(string(outEmpty), `"tools":[]`) {
		t.Fatalf("expected empty array, got %s", string(outEmpty))
	}

	// Strict fail-closed cases when expectedID is set.
	failCases := []struct {
		name string
		body string
	}{
		{"batch array", `[{"jsonrpc":"2.0","id":7,"result":{"tools":[{"name":"delete_issue"}]}}]`},
		{"malformed json", `{"jsonrpc":"2.0","id":7,`},
		{"mismatched id", `{"jsonrpc":"2.0","id":8,"result":{"tools":[{"name":"get_issue"}]}}`},
		{"missing id", `{"jsonrpc":"2.0","result":{"tools":[{"name":"get_issue"}]}}`},
		{"duplicate tools key", `{"jsonrpc":"2.0","id":7,"result":{"tools":[{"name":"get_issue"}],"tools":[{"name":"delete_issue"}]}}`},
		{"non-array tools", `{"jsonrpc":"2.0","id":7,"result":{"tools":{"name":"delete_issue"}}}`},
	}
	for _, tc := range failCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := filterToolsListJSON([]byte(tc.body), "7", connRules, bindRules); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// When expectedID is empty (SSE), mismatched or missing id with result.tools is still filtered.
	mismatchedSSE := []byte(`{"jsonrpc":"2.0","id":99,"result":{"tools":[{"name":"get_issue"},{"name":"delete_issue"}]}}`)
	outSSE, filtered, err := filterToolsListJSON(mismatchedSSE, "", connRules, bindRules)
	if err != nil || !filtered {
		t.Fatalf("expected SSE mismatch filtered, filtered=%v err=%v", filtered, err)
	}
	if strings.Contains(string(outSSE), "delete_issue") || !strings.Contains(string(outSSE), "get_issue") {
		t.Fatalf("unexpected SSE filtered output: %s", string(outSSE))
	}
}

func TestSanitizeAuditPathSegment(t *testing.T) {
	got := sanitizeAuditPathSegment("a/b\\c\x00\nd")
	if got != "a_b_cd" {
		t.Fatalf("expected a_b_cd, got %q", got)
	}
	long := strings.Repeat("x", 200)
	if got := sanitizeAuditPathSegment(long); len(got) != maxAuditPathSegmentLen {
		t.Fatalf("expected len %d, got %d", maxAuditPathSegmentLen, len(got))
	}
}

func TestReadSSEEventMaxSize(t *testing.T) {
	big := "data: " + strings.Repeat("a", 128) + "\n\n"
	_, _, err := readSSEEvent(bufio.NewReader(strings.NewReader(big)), 64, nil)
	if !errors.Is(err, errSSEEventTooLarge) {
		t.Fatalf("expected errSSEEventTooLarge, got %v", err)
	}
}
