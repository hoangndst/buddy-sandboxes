package sbx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"github.com/hoangndst/buddy-sandboxes/pkg/client"
)

func TestLogsCommandContainerAndPreviousFlags(t *testing.T) {
	var gotQuery string
	var gotPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("previous sidecar log line\n"))
	}))
	defer server.Close()

	cmd := NewRootCmdWithOptions(&RootOptions{
		Endpoint: server.URL,
		Token:    "test-token",
	})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"logs", "my-box", "-c", "mcp-fs", "--previous", "--tail", "50", "--timestamps"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("logs command failed: %v", err)
	}

	if gotPath != "/api/v1/sandboxes/my-box/logs" {
		t.Fatalf("unexpected request path: %s", gotPath)
	}
	if gotQuery != "container=mcp-fs&follow=false&previous=true&tailLines=50&timestamps=true" {
		t.Fatalf("unexpected query string: %s", gotQuery)
	}
	if out.String() != "previous sidecar log line\n" {
		t.Fatalf("unexpected stdout: %q", out.String())
	}
}

func TestClientGetSandboxDiagnostics(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	var gotPath string
	var gotNamespace string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotNamespace = r.URL.Query().Get("namespace")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apiv1.SandboxDiagnosticsResponse{
			SandboxName: "my-box",
			Namespace:   "team-a",
			PodName:     "my-box",
			PodPhase:    "Pending",
			Containers: []apiv1.ContainerDiagnostic{
				{Name: "agent", Kind: "main", State: "waiting", Ready: false, Reason: "ImagePullBackOff"},
			},
			Events: []apiv1.PodEventDiagnostic{
				{Type: "Normal", Reason: "Scheduled", Message: "Assigned pod", Count: 1, LastSeen: &now},
			},
		})
	}))
	defer server.Close()

	c, err := client.NewClient(client.Config{Endpoint: server.URL, Token: "test-token"})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	diag, err := c.GetSandboxDiagnostics(t.Context(), "team-a", "my-box")
	if err != nil {
		t.Fatalf("GetSandboxDiagnostics failed: %v", err)
	}
	if gotPath != "/api/v1/sandboxes/my-box/diagnostics" {
		t.Fatalf("unexpected path: %s", gotPath)
	}
	if gotNamespace != "team-a" {
		t.Fatalf("unexpected namespace query: %q", gotNamespace)
	}
	if diag.PodPhase != "Pending" || len(diag.Containers) != 1 || len(diag.Events) != 1 {
		t.Fatalf("unexpected diagnostics response: %+v", diag)
	}
}
