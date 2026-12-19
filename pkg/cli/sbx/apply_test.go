package sbx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type fakeGitOpsServer struct {
	mu      sync.Mutex
	agents  map[string]apiv1.AgentResponse
	skills  map[string]apiv1.SkillResponse
	creates int
	updates int
	srv     *httptest.Server
}

func newFakeGitOpsServer(t *testing.T) *fakeGitOpsServer {
	t.Helper()
	f := &fakeGitOpsServer{
		agents: make(map[string]apiv1.AgentResponse),
		skills: make(map[string]apiv1.SkillResponse),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/agents", f.handleAgents)
	mux.HandleFunc("/api/v1/agents/", f.handleAgentByID)
	mux.HandleFunc("/api/v1/skills", f.handleSkills)
	mux.HandleFunc("/api/v1/skills/", f.handleSkillByName)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitOpsServer) handleAgents(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		items := make([]apiv1.AgentResponse, 0, len(f.agents))
		for _, a := range f.agents {
			items = append(items, a)
		}
		_ = json.NewEncoder(w).Encode(apiv1.ListAgentsResponse{Agents: items})
	case http.MethodPost:
		var req apiv1.CreateAgentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		id := "agent-" + req.Name
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		a := apiv1.AgentResponse{
			ID:                  id,
			Name:                req.Name,
			Description:         req.Description,
			HarnessID:           req.HarnessID,
			ModelName:           req.ModelName,
			SystemPrompt:        req.SystemPrompt,
			VerificationCommand: req.VerificationCommand,
			Enabled:             enabled,
			CreatedAt:           time.Unix(100, 0).UTC(),
			UpdatedAt:           time.Unix(200, 0).UTC(),
		}
		f.agents[id] = a
		f.creates++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(a)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (f *fakeGitOpsServer) handleAgentByID(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/agents/")
	a, ok := f.agents[id]
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(a)
	case http.MethodPatch:
		var req apiv1.UpdateAgentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.Description != nil {
			a.Description = *req.Description
		}
		if req.HarnessID != nil {
			a.HarnessID = *req.HarnessID
		}
		if req.ModelName != nil {
			a.ModelName = *req.ModelName
		}
		if req.SystemPrompt != nil {
			a.SystemPrompt = *req.SystemPrompt
		}
		if req.Enabled != nil {
			a.Enabled = *req.Enabled
		}
		f.agents[id] = a
		f.updates++
		_ = json.NewEncoder(w).Encode(a)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (f *fakeGitOpsServer) handleSkills(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		items := make([]apiv1.SkillResponse, 0, len(f.skills))
		for _, s := range f.skills {
			items = append(items, s)
		}
		_ = json.NewEncoder(w).Encode(apiv1.ListSkillsResponse{Skills: items})
	case http.MethodPost:
		var req apiv1.CreateSkillRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		s := apiv1.SkillResponse{
			ID:          "skill-" + req.Name,
			Name:        req.Name,
			Namespace:   "team-a",
			Description: req.Description,
			Content:     req.Content,
			Enabled:     enabled,
			CreatedAt:   time.Unix(100, 0).UTC(),
			UpdatedAt:   time.Unix(200, 0).UTC(),
		}
		f.skills[req.Name] = s
		f.creates++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(s)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (f *fakeGitOpsServer) handleSkillByName(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := strings.TrimPrefix(r.URL.Path, "/api/v1/skills/")
	s, ok := f.skills[name]
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(s)
	case http.MethodPatch:
		var req apiv1.UpdateSkillRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.Description != nil {
			s.Description = *req.Description
		}
		if req.Content != nil {
			s.Content = *req.Content
		}
		if req.Enabled != nil {
			s.Enabled = *req.Enabled
		}
		f.skills[name] = s
		f.updates++
		_ = json.NewEncoder(w).Encode(s)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func TestApplyMultiDocDryRunUpsertAndRoundTrip(t *testing.T) {
	fake := newFakeGitOpsServer(t)
	opts := &RootOptions{Endpoint: fake.srv.URL, Token: "tok", Namespace: "team-a"}

	manifest := `apiVersion: buddy.io/v1alpha1
kind: Agent
metadata:
  name: reviewer
spec:
  description: Code review agent
  harnessId: claude-code
  modelName: claude-sonnet-4-5
  systemPrompt: Review PRs carefully.
  enabled: true
---
apiVersion: buddy.io/v1alpha1
kind: Skill
metadata:
  name: lint-rules
spec:
  description: Repo lint guide
  content: Always run golangci-lint.
  enabled: true
`
	file := filepath.Join(t.TempDir(), "resources.yaml")
	if err := os.WriteFile(file, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Dry-run previews creates without mutating server.
	var dryOut bytes.Buffer
	applyDry := newApplyCmd(opts)
	applyDry.SetOut(&dryOut)
	applyDry.SetArgs([]string{"-f", file, "--dry-run"})
	if err := applyDry.Execute(); err != nil {
		t.Fatalf("dry-run apply failed: %v", err)
	}
	if fake.creates != 0 || fake.updates != 0 {
		t.Fatalf("expected 0 writes on dry-run, got creates=%d updates=%d", fake.creates, fake.updates)
	}
	if !strings.Contains(dryOut.String(), "agent/reviewer created (dry run)") ||
		!strings.Contains(dryOut.String(), "skill/lint-rules created (dry run)") {
		t.Fatalf("unexpected dry-run output:\n%s", dryOut.String())
	}

	// 2. Real apply creates both resources.
	var createOut bytes.Buffer
	applyCreate := newApplyCmd(opts)
	applyCreate.SetOut(&createOut)
	applyCreate.SetArgs([]string{"-f", file})
	if err := applyCreate.Execute(); err != nil {
		t.Fatalf("create apply failed: %v", err)
	}
	if fake.creates != 2 || fake.updates != 0 {
		t.Fatalf("expected creates=2 updates=0, got creates=%d updates=%d", fake.creates, fake.updates)
	}
	if !strings.Contains(createOut.String(), "agent/reviewer created") ||
		!strings.Contains(createOut.String(), "skill/lint-rules created") {
		t.Fatalf("unexpected create output:\n%s", createOut.String())
	}

	// 3. Re-applying updates both resources idempotently.
	var updateOut bytes.Buffer
	applyUpdate := newApplyCmd(opts)
	applyUpdate.SetOut(&updateOut)
	applyUpdate.SetArgs([]string{"-f", file})
	if err := applyUpdate.Execute(); err != nil {
		t.Fatalf("update apply failed: %v", err)
	}
	if fake.updates != 2 {
		t.Fatalf("expected updates=2, got %d", fake.updates)
	}
	if !strings.Contains(updateOut.String(), "agent/reviewer configured") ||
		!strings.Contains(updateOut.String(), "skill/lint-rules configured") {
		t.Fatalf("unexpected update output:\n%s", updateOut.String())
	}

	// 4. `get agent reviewer -o yaml` strips server-only fields and round-trips into `apply -f -`.
	var agentYAML bytes.Buffer
	getAgent := newGetCmd(opts)
	getAgent.SetOut(&agentYAML)
	getAgent.SetArgs([]string{"agent", "reviewer", "-o", "yaml"})
	if err := getAgent.Execute(); err != nil {
		t.Fatalf("get agent -o yaml failed: %v", err)
	}
	for _, forbidden := range []string{"createdAt:", "updatedAt:", "\nid:", "ownerNamespace:"} {
		if strings.Contains(agentYAML.String(), forbidden) {
			t.Fatalf("exported agent YAML leaked server-only field %q:\n%s", forbidden, agentYAML.String())
		}
	}
	var rtOut bytes.Buffer
	applyStdin := newApplyCmd(opts)
	applyStdin.SetIn(bytes.NewReader(agentYAML.Bytes()))
	applyStdin.SetOut(&rtOut)
	applyStdin.SetArgs([]string{"-f", "-"})
	if err := applyStdin.Execute(); err != nil {
		t.Fatalf("agent stdin round-trip failed: %v", err)
	}
	if !strings.Contains(rtOut.String(), "agent/reviewer configured") {
		t.Fatalf("expected agent configured on round-trip, got %q", rtOut.String())
	}

	// 5. `get skill lint-rules -o yaml` strips server-only fields and round-trips into `apply -f -`.
	var skillYAML bytes.Buffer
	getSkill := newGetCmd(opts)
	getSkill.SetOut(&skillYAML)
	getSkill.SetArgs([]string{"skill", "lint-rules", "-o", "yaml"})
	if err := getSkill.Execute(); err != nil {
		t.Fatalf("get skill -o yaml failed: %v", err)
	}
	for _, forbidden := range []string{"createdAt:", "updatedAt:", "\nid:", "namespace:"} {
		if strings.Contains(skillYAML.String(), forbidden) {
			t.Fatalf("exported skill YAML leaked server-only field %q:\n%s", forbidden, skillYAML.String())
		}
	}
	var rtSkillOut bytes.Buffer
	applySkillStdin := newApplyCmd(opts)
	applySkillStdin.SetIn(bytes.NewReader(skillYAML.Bytes()))
	applySkillStdin.SetOut(&rtSkillOut)
	applySkillStdin.SetArgs([]string{"-f", "-"})
	if err := applySkillStdin.Execute(); err != nil {
		t.Fatalf("skill stdin round-trip failed: %v", err)
	}
	if !strings.Contains(rtSkillOut.String(), "skill/lint-rules configured") {
		t.Fatalf("expected skill configured on round-trip, got %q", rtSkillOut.String())
	}
}
