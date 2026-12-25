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
	mu                sync.Mutex
	agents            map[string]apiv1.AgentResponse
	skills            map[string]apiv1.SkillResponse
	schedules         map[string]apiv1.ScheduleResponse
	lastSchedulePatch *apiv1.UpdateScheduleRequest
	creates           int
	updates           int
	srv               *httptest.Server
}

func newFakeGitOpsServer(t *testing.T) *fakeGitOpsServer {
	t.Helper()
	f := &fakeGitOpsServer{
		agents:    make(map[string]apiv1.AgentResponse),
		skills:    make(map[string]apiv1.SkillResponse),
		schedules: make(map[string]apiv1.ScheduleResponse),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/agents", f.handleAgents)
	mux.HandleFunc("/api/v1/agents/", f.handleAgentByID)
	mux.HandleFunc("/api/v1/skills", f.handleSkills)
	mux.HandleFunc("/api/v1/skills/", f.handleSkillByName)
	mux.HandleFunc("/api/v1/schedules", f.handleSchedules)
	mux.HandleFunc("/api/v1/schedules/", f.handleScheduleByID)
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

func (f *fakeGitOpsServer) handleSchedules(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		items := make([]apiv1.ScheduleResponse, 0, len(f.schedules))
		for _, s := range f.schedules {
			items = append(items, s)
		}
		_ = json.NewEncoder(w).Encode(apiv1.ListSchedulesResponse{Schedules: items})
	case http.MethodPost:
		var req apiv1.CreateScheduleRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		id := "sched-" + req.Name
		tz := req.Timezone
		if tz == "" {
			tz = "UTC"
		}
		policy := req.ConcurrencyPolicy
		if policy == "" {
			policy = "Forbid"
		}
		preWake := 45
		if req.PreWakeSeconds != nil {
			preWake = *req.PreWakeSeconds
		}
		suspended := req.Suspended != nil && *req.Suspended
		s := apiv1.ScheduleResponse{
			ID:                      id,
			Namespace:               "team-a",
			Name:                    req.Name,
			CronExpr:                req.CronExpr,
			Timezone:                tz,
			AgentID:                 req.AgentID,
			ThreadID:                req.ThreadID,
			WorkspaceName:           req.WorkspaceName,
			Prompt:                  req.Prompt,
			ConcurrencyPolicy:       policy,
			StartingDeadlineSeconds: req.StartingDeadlineSeconds,
			PreWakeSeconds:          preWake,
			Suspended:               suspended,
			NextRunAt:               time.Unix(300, 0).UTC(),
			CreatedAt:               time.Unix(100, 0).UTC(),
			UpdatedAt:               time.Unix(200, 0).UTC(),
		}
		f.schedules[id] = s
		f.creates++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(s)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (f *fakeGitOpsServer) handleScheduleByID(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/schedules/")
	s, ok := f.schedules[id]
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(s)
	case http.MethodPatch:
		var req apiv1.UpdateScheduleRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		patchCopy := req
		f.lastSchedulePatch = &patchCopy
		if req.CronExpr != nil {
			s.CronExpr = *req.CronExpr
		}
		if req.Timezone != nil && *req.Timezone != "" {
			s.Timezone = *req.Timezone
		}
		if req.AgentID != nil {
			s.AgentID = *req.AgentID
		}
		if req.WorkspaceName != nil {
			s.WorkspaceName = *req.WorkspaceName
		}
		if req.Prompt != nil {
			s.Prompt = *req.Prompt
		}
		if req.ConcurrencyPolicy != nil && *req.ConcurrencyPolicy != "" {
			s.ConcurrencyPolicy = *req.ConcurrencyPolicy
		}
		if req.PreWakeSeconds != nil {
			s.PreWakeSeconds = *req.PreWakeSeconds
		}
		if req.Suspended != nil {
			s.Suspended = *req.Suspended
		}
		f.schedules[id] = s
		f.updates++
		_ = json.NewEncoder(w).Encode(s)
	case http.MethodDelete:
		delete(f.schedules, id)
		w.WriteHeader(http.StatusNoContent)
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

func TestApplyScheduleRoundTripV1AliasAndDryRun(t *testing.T) {
	fake := newFakeGitOpsServer(t)
	opts := &RootOptions{Endpoint: fake.srv.URL, Token: "tok", Namespace: "team-a"}

	// Uses buddy.io/v1 alias to verify backward-compatible decoding.
	manifest := `apiVersion: buddy.io/v1
kind: Schedule
metadata:
  name: nightly-audit
spec:
  cronExpr: "0 2 * * *"
  timezone: America/New_York
  agentId: agent-reviewer
  workspaceName: repo-main
  prompt: Run nightly security audit.
  concurrencyPolicy: Forbid
  preWakeSeconds: 60
  suspended: false
`
	file := filepath.Join(t.TempDir(), "schedule.yaml")
	if err := os.WriteFile(file, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Dry-run previews create without writing.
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
	if !strings.Contains(dryOut.String(), "schedule/nightly-audit created (dry run)") {
		t.Fatalf("unexpected dry-run output: %q", dryOut.String())
	}

	// 2. Real apply creates the schedule.
	var createOut bytes.Buffer
	applyCreate := newApplyCmd(opts)
	applyCreate.SetOut(&createOut)
	applyCreate.SetArgs([]string{"-f", file})
	if err := applyCreate.Execute(); err != nil {
		t.Fatalf("create apply failed: %v", err)
	}
	if fake.creates != 1 {
		t.Fatalf("expected creates=1, got %d", fake.creates)
	}
	if !strings.Contains(createOut.String(), "schedule/nightly-audit created") {
		t.Fatalf("unexpected create output: %q", createOut.String())
	}

	// 3. Dry-run on existing schedule previews configured without updating.
	var dryUpdateOut bytes.Buffer
	applyDryUpdate := newApplyCmd(opts)
	applyDryUpdate.SetOut(&dryUpdateOut)
	applyDryUpdate.SetArgs([]string{"-f", file, "--dry-run"})
	if err := applyDryUpdate.Execute(); err != nil {
		t.Fatalf("dry-run update failed: %v", err)
	}
	if fake.updates != 0 {
		t.Fatalf("expected 0 updates on dry-run, got %d", fake.updates)
	}
	if !strings.Contains(dryUpdateOut.String(), "schedule/nightly-audit configured (dry run)") {
		t.Fatalf("unexpected dry-run update output: %q", dryUpdateOut.String())
	}

	// 4. `get schedule nightly-audit -o yaml` emits canonical buddy.io/v1alpha1, strips server fields, and round-trips.
	var schedYAML bytes.Buffer
	getSched := newGetCmd(opts)
	getSched.SetOut(&schedYAML)
	getSched.SetArgs([]string{"schedule", "nightly-audit", "-o", "yaml"})
	if err := getSched.Execute(); err != nil {
		t.Fatalf("get schedule -o yaml failed: %v", err)
	}
	if !strings.Contains(schedYAML.String(), "apiVersion: buddy.io/v1alpha1") {
		t.Fatalf("expected canonical apiVersion buddy.io/v1alpha1, got:\n%s", schedYAML.String())
	}
	for _, forbidden := range []string{"createdAt:", "updatedAt:", "\nid:", "namespace:", "nextRunAt:", "lastRunAt:"} {
		if strings.Contains(schedYAML.String(), forbidden) {
			t.Fatalf("exported schedule YAML leaked server-only field %q:\n%s", forbidden, schedYAML.String())
		}
	}

	var rtOut bytes.Buffer
	applyStdin := newApplyCmd(opts)
	applyStdin.SetIn(bytes.NewReader(schedYAML.Bytes()))
	applyStdin.SetOut(&rtOut)
	applyStdin.SetArgs([]string{"-f", "-"})
	if err := applyStdin.Execute(); err != nil {
		t.Fatalf("schedule stdin round-trip failed: %v", err)
	}
	if !strings.Contains(rtOut.String(), "schedule/nightly-audit configured") {
		t.Fatalf("expected schedule configured on round-trip, got %q", rtOut.String())
	}
	if fake.updates != 1 {
		t.Fatalf("expected updates=1 after round-trip, got %d", fake.updates)
	}

	// 5. Updating with omitted optional concurrencyPolicy/timezone leaves them nil on PATCH.
	minimalManifest := `apiVersion: buddy.io/v1alpha1
kind: Schedule
metadata:
  name: nightly-audit
spec:
  cronExpr: "0 3 * * *"
  agentId: agent-go
  prompt: "Audit dependencies with omitted optional fields"
`
	minFile := filepath.Join(t.TempDir(), "schedule-minimal.yaml")
	if err := os.WriteFile(minFile, []byte(minimalManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	var minOut bytes.Buffer
	applyMin := newApplyCmd(opts)
	applyMin.SetOut(&minOut)
	applyMin.SetArgs([]string{"-f", minFile})
	if err := applyMin.Execute(); err != nil {
		t.Fatalf("minimal schedule update failed: %v", err)
	}
	fake.mu.Lock()
	patch := fake.lastSchedulePatch
	fake.mu.Unlock()
	if patch == nil {
		t.Fatalf("expected captured schedule PATCH payload")
	}
	if patch.Timezone != nil {
		t.Fatalf("expected omitted timezone to stay nil on PATCH, got %q", *patch.Timezone)
	}
	if patch.ConcurrencyPolicy != nil {
		t.Fatalf("expected omitted concurrencyPolicy to stay nil on PATCH, got %q", *patch.ConcurrencyPolicy)
	}
}
