package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

const (
	testStatusPending   = "pending"
	testStatusScheduled = "scheduled"
	testStatusRunning   = "running"
	testStatusVerifying = "verifying"
	testStatusSucceeded = "succeeded"
	testStatusFailed    = "failed"
	testStatusCancelled = "cancelled"
)

// memTaskStore provides an in-memory implementation of TaskStore for testing.
type memTaskStore struct {
	mu         sync.RWMutex
	tasks      map[string]*store.Task
	executions map[string]*store.Execution
	agents     map[string]*store.Agent
	memories   []store.AgentMemory
}

func newMemTaskStore() *memTaskStore {
	return &memTaskStore{
		tasks:      make(map[string]*store.Task),
		executions: make(map[string]*store.Execution),
		agents:     make(map[string]*store.Agent),
	}
}

func (m *memTaskStore) ListAgentMemories(_ context.Context, agentID, namespace, workspaceName string, limit int) ([]store.AgentMemory, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if namespace == "" {
		namespace = defaultTenantNamespace
	}
	var out []store.AgentMemory
	for _, mem := range m.memories {
		memNS := mem.Namespace
		if memNS == "" {
			memNS = defaultTenantNamespace
		}
		if mem.AgentID == agentID && memNS == namespace && (mem.WorkspaceName == "" || mem.WorkspaceName == workspaceName) {
			out = append(out, mem)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (m *memTaskStore) UpsertAgentMemories(_ context.Context, agentID, namespace, workspaceName, taskID, execID string, memories []store.AgentMemoryInput) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if namespace == "" {
		namespace = defaultTenantNamespace
	}
	for _, in := range memories {
		updated := false
		for i := range m.memories {
			memNS := m.memories[i].Namespace
			if memNS == "" {
				memNS = defaultTenantNamespace
			}
			if m.memories[i].AgentID == agentID && memNS == namespace && m.memories[i].WorkspaceName == workspaceName && m.memories[i].Key == in.Key {
				m.memories[i].Content = in.Content
				m.memories[i].SourceTaskID = taskID
				m.memories[i].SourceExecutionID = execID
				updated = true
				break
			}
		}
		if !updated {
			m.memories = append(m.memories, store.AgentMemory{
				ID:                fmt.Sprintf("mem-%d", len(m.memories)+1),
				AgentID:           agentID,
				Namespace:         namespace,
				WorkspaceName:     workspaceName,
				Key:               in.Key,
				Content:           in.Content,
				SourceTaskID:      taskID,
				SourceExecutionID: execID,
			})
		}
	}
	return nil
}

func (m *memTaskStore) CreateTask(ctx context.Context, task *store.Task, initialExecutionID string) (*store.Task, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if task.IdempotencyKey != "" {
		for _, t := range m.tasks {
			if t.UserID == task.UserID && t.IdempotencyKey == task.IdempotencyKey {
				return t, false, nil
			}
		}
	}
	now := time.Now().UTC()
	task.CreatedAt = now
	task.UpdatedAt = now
	task.Status = testStatusPending
	task.ActiveExecutionID = &initialExecutionID
	m.tasks[task.ID] = task

	exec := &store.Execution{
		ID:            initialExecutionID,
		TaskID:        task.ID,
		Namespace:     task.Namespace,
		WorkspaceName: task.WorkspaceName,
		AttemptNumber: 1,
		Status:        "scheduled",
		CreatedAt:     now,
	}
	m.executions[initialExecutionID] = exec
	return task, true, nil
}

func (m *memTaskStore) GetTask(ctx context.Context, id string) (*store.Task, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	t, ok := m.tasks[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return t, nil
}

func (m *memTaskStore) ListTasks(ctx context.Context, filter store.TaskFilter) ([]store.Task, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	list := make([]store.Task, 0, len(m.tasks))
	for _, t := range m.tasks {
		if filter.UserID != "" && t.UserID != filter.UserID {
			continue
		}
		if filter.Namespace != "" && t.Namespace != filter.Namespace {
			continue
		}
		if filter.ScheduleID != "" && (t.ScheduleID == nil || *t.ScheduleID != filter.ScheduleID) {
			continue
		}
		if filter.ThreadID != "" && (t.ThreadID == nil || *t.ThreadID != filter.ThreadID) {
			continue
		}
		if filter.WorkspaceName != "" && t.WorkspaceName != filter.WorkspaceName {
			continue
		}
		if filter.Status != "" && t.Status != filter.Status {
			continue
		}
		if filter.BeforeID != "" {
			if t.CreatedAt.After(filter.BeforeTime) || (t.CreatedAt.Equal(filter.BeforeTime) && t.ID >= filter.BeforeID) {
				continue
			}
		}
		list = append(list, *t)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.After(list[j].CreatedAt)
		}
		return list[i].ID > list[j].ID
	})
	if filter.Offset > 0 {
		if filter.Offset >= len(list) {
			return []store.Task{}, nil
		}
		list = list[filter.Offset:]
	}
	if filter.Limit > 0 && filter.Limit < len(list) {
		list = list[:filter.Limit]
	}
	return list, nil
}

func (m *memTaskStore) CancelTask(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	t, ok := m.tasks[id]
	if !ok {
		return store.ErrNotFound
	}
	if t.Status == statusBudgetExceeded || t.Status == testStatusSucceeded || t.Status == testStatusFailed || t.Status == testStatusCancelled || t.Status == statusTestTamperingDetected {
		return nil
	}
	t.Status = testStatusCancelled
	now := time.Now().UTC()
	t.CompletedAt = &now
	for _, e := range m.executions {
		if e.TaskID == id && (e.Status == testStatusScheduled || e.Status == testStatusRunning || e.Status == testStatusVerifying) {
			e.Status = testStatusCancelled
			e.CompletedAt = &now
		}
	}
	return nil
}

func (m *memTaskStore) GetExecution(ctx context.Context, id string) (*store.Execution, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	e, ok := m.executions[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return e, nil
}

func (m *memTaskStore) ListExecutionsByTask(ctx context.Context, taskID string) ([]store.Execution, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var list []store.Execution
	for _, e := range m.executions {
		if e.TaskID == taskID {
			list = append(list, *e)
		}
	}
	return list, nil
}

func (m *memTaskStore) CreateAgent(ctx context.Context, agent *store.Agent) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.agents[agent.ID]; exists {
		return fmt.Errorf("%w: agent %q already exists", store.ErrConflict, agent.ID)
	}
	now := time.Now().UTC()
	cp := *agent
	if cp.OwnerKind == "" {
		cp.OwnerKind = "namespace"
	}
	if cp.MaxSteps <= 0 {
		cp.MaxSteps = 30
	}
	if cp.TimeoutSeconds <= 0 {
		cp.TimeoutSeconds = 3600
	}
	if cp.VerificationTimeoutSeconds <= 0 {
		cp.VerificationTimeoutSeconds = 300
	}
	cp.CreatedAt = now
	cp.UpdatedAt = now
	m.agents[cp.ID] = &cp
	*agent = cp
	return nil
}

func (m *memTaskStore) GetAgent(ctx context.Context, id string) (*store.Agent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	a, ok := m.agents[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *a
	return &cp, nil
}

func (m *memTaskStore) ListAgents(ctx context.Context) ([]store.Agent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	list := make([]store.Agent, 0, len(m.agents))
	for _, a := range m.agents {
		list = append(list, *a)
	}
	return list, nil
}

func (m *memTaskStore) UpdateAgent(ctx context.Context, id string, patch store.AgentUpdate) (*store.Agent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	a, ok := m.agents[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if patch.Name != nil {
		a.Name = *patch.Name
	}
	if patch.Description != nil {
		a.Description = *patch.Description
	}
	if patch.HarnessID != nil {
		hid := *patch.HarnessID
		a.HarnessID = &hid
		a.HarnessType = hid
	}
	if patch.ModelName != nil {
		a.ModelName = *patch.ModelName
	}
	if patch.SystemPrompt != nil {
		a.SystemPrompt = *patch.SystemPrompt
	}
	if patch.VerificationCommand != nil {
		a.VerificationCommand = *patch.VerificationCommand
	}
	if patch.MaxSteps != nil {
		a.MaxSteps = *patch.MaxSteps
	}
	if patch.TimeoutSeconds != nil {
		a.TimeoutSeconds = *patch.TimeoutSeconds
	}
	if patch.VerificationTimeoutSeconds != nil {
		a.VerificationTimeoutSeconds = *patch.VerificationTimeoutSeconds
	}
	if patch.Enabled != nil {
		a.Enabled = *patch.Enabled
	}
	a.UpdatedAt = time.Now().UTC()
	cp := *a
	return &cp, nil
}

func (m *memTaskStore) DeleteAgent(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	a, ok := m.agents[id]
	if !ok {
		return store.ErrNotFound
	}
	for _, t := range m.tasks {
		if t.AgentID != nil && *t.AgentID == id {
			a.Enabled = false
			a.UpdatedAt = time.Now().UTC()
			return nil
		}
	}
	delete(m.agents, id)
	return nil
}

func (m *memTaskStore) ClaimNextExecution(ctx context.Context, workerID string) (*store.Execution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var candidates []*store.Execution
	for _, e := range m.executions {
		if e.Status == "scheduled" {
			candidates = append(candidates, e)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].CreatedAt.Before(candidates[j].CreatedAt)
	})

	for _, e := range candidates {
		// Check if another execution is active on same named workspace (scratch runs are independent).
		active := false
		if e.WorkspaceName != "" {
			for _, other := range m.executions {
				if other.ID != e.ID && other.Namespace == e.Namespace && other.WorkspaceName == e.WorkspaceName &&
					(other.Status == testStatusRunning || other.Status == testStatusVerifying) {
					active = true
					break
				}
			}
		}
		if active {
			continue
		}
		now := time.Now().UTC()
		e.Status = testStatusRunning
		e.WorkerID = &workerID
		e.StartedAt = &now
		e.LastHeartbeatAt = &now
		if t, ok := m.tasks[e.TaskID]; ok && t.Status == "pending" {
			t.Status = testStatusRunning
		}
		return e, nil
	}
	return nil, nil
}

func (m *memTaskStore) UpdateExecutionHeartbeat(ctx context.Context, executionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.executions[executionID]
	if !ok {
		return store.ErrNotFound
	}
	now := time.Now().UTC()
	e.LastHeartbeatAt = &now
	return nil
}

func (m *memTaskStore) AppendExecutionLog(ctx context.Context, executionID string, chunk string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.executions[executionID]
	if !ok {
		return store.ErrNotFound
	}
	if chunk == "" {
		return nil
	}
	current := ""
	if e.LogBuffer != nil {
		current = strings.TrimPrefix(*e.LogBuffer, "[TRUNCATED]\n")
	}
	newLog := current + chunk
	if len(newLog) > 64*1024 {
		avail := 64*1024 - len("[TRUNCATED]\n")
		tail := newLog[len(newLog)-avail:]
		for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
			tail = tail[1:]
		}
		newLog = "[TRUNCATED]\n" + tail
	}
	e.LogBuffer = &newLog
	now := time.Now().UTC()
	e.LastHeartbeatAt = &now
	return nil
}

func optStringPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (m *memTaskStore) RecordExecutionSnapshot(ctx context.Context, executionID string, snap store.ExecutionSnapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.executions[executionID]
	if !ok {
		return store.ErrNotFound
	}
	e.ResolvedAgentID = optStringPtr(snap.AgentID)
	e.ResolvedHarnessID = optStringPtr(snap.HarnessID)
	e.ResolvedImage = optStringPtr(snap.Image)
	e.ResolvedHarnessImage = optStringPtr(snap.Image)
	e.ResolvedModel = optStringPtr(snap.Model)
	e.ResolvedCredentialKey = optStringPtr(snap.CredentialKey)
	e.ResolvedWorkspace = optStringPtr(snap.Workspace)
	e.ResolvedBaseRef = optStringPtr(snap.BaseRef)
	return nil
}

func (m *memTaskStore) BindExecutionRunner(ctx context.Context, executionID string, leaseName, sandboxName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.executions[executionID]
	if !ok {
		return store.ErrNotFound
	}
	e.LeaseName = &leaseName
	e.SandboxName = &sandboxName
	return nil
}

func (m *memTaskStore) TransitionExecutionToVerifying(ctx context.Context, executionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.executions[executionID]
	if !ok {
		return store.ErrNotFound
	}
	e.Status = "verifying"
	now := time.Now().UTC()
	e.LastHeartbeatAt = &now
	return nil
}

func (m *memTaskStore) CompleteExecution(ctx context.Context, executionID string, res store.ExecutionResult, nextExecutionID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.executions[executionID]
	if !ok {
		return false, store.ErrNotFound
	}
	if e.Status == testStatusSucceeded || e.Status == testStatusFailed || e.Status == testStatusCancelled || e.Status == statusTestTamperingDetected || e.Status == statusBudgetExceeded {
		return false, nil
	}
	now := time.Now().UTC()
	e.Status = res.Status
	e.ExitCode = res.ExitCode
	e.VerificationPassed = res.VerificationPassed
	e.VerificationOutput = &res.VerificationOutput
	e.TamperDetected = res.TamperDetected
	e.DiffStat = &res.DiffStat
	e.Diff = &res.Diff
	e.ErrorMessage = &res.ErrorMessage
	e.LogBuffer = &res.LogBuffer
	if res.Response != "" {
		resp := res.Response
		e.Response = &resp
	}
	e.CompletedAt = &now

	t := m.tasks[e.TaskID]
	if res.Status == testStatusSucceeded {
		if t.Status != testStatusCancelled {
			t.Status = testStatusSucceeded
			t.CompletedAt = &now
		}
		return false, nil
	} else if res.Status == statusTestTamperingDetected {
		if t.Status != testStatusCancelled {
			t.Status = statusTestTamperingDetected
			t.CompletedAt = &now
		}
		return false, nil
	} else if res.Status == testStatusFailed {
		if t.Status != testStatusCancelled {
			if e.AttemptNumber < t.MaxAttempts && nextExecutionID != "" {
				retry := &store.Execution{
					ID:            nextExecutionID,
					TaskID:        t.ID,
					Namespace:     e.Namespace,
					WorkspaceName: e.WorkspaceName,
					AttemptNumber: e.AttemptNumber + 1,
					Status:        testStatusScheduled,
					CreatedAt:     now,
				}
				m.executions[nextExecutionID] = retry
				t.ActiveExecutionID = &nextExecutionID
				return true, nil
			}
			t.Status = testStatusFailed
			t.CompletedAt = &now
		}
		return false, nil
	} else if res.Status == statusBudgetExceeded {
		if t.Status != testStatusCancelled && t.Status != statusBudgetExceeded {
			t.Status = statusBudgetExceeded
			t.CompletedAt = &now
		}
		return false, nil
	} else if res.Status == testStatusCancelled {
		if t.Status != statusBudgetExceeded {
			t.Status = testStatusCancelled
			t.CompletedAt = &now
		}
	}
	return false, nil
}

func (m *memTaskStore) ReapOrphanExecutions(ctx context.Context, orphanTimeout time.Duration) ([]store.Execution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var reaped []store.Execution
	now := time.Now().UTC()
	for _, e := range m.executions {
		if (e.Status == "running" || e.Status == "verifying") && e.LastHeartbeatAt != nil && now.Sub(*e.LastHeartbeatAt) > orphanTimeout {
			e.Status = "failed"
			errMsg := "worker heartbeat timeout; execution orphaned"
			e.ErrorMessage = &errMsg
			e.CompletedAt = &now
			reaped = append(reaped, *e)
			if t, ok := m.tasks[e.TaskID]; ok && t.Status != "cancelled" {
				if e.AttemptNumber < t.MaxAttempts {
					nextExecID := fmt.Sprintf("%s-att%d", e.TaskID, e.AttemptNumber+1)
					m.executions[nextExecID] = &store.Execution{
						ID:            nextExecID,
						TaskID:        e.TaskID,
						Namespace:     e.Namespace,
						WorkspaceName: e.WorkspaceName,
						AttemptNumber: e.AttemptNumber + 1,
						Status:        "scheduled",
						CreatedAt:     now,
					}
				} else {
					t.Status = "failed"
					t.CompletedAt = &now
				}
			}
		}
	}
	return reaped, nil
}

func TestTaskHandlersLifecycle(t *testing.T) {
	memStore := newMemTaskStore()
	handlers := NewTaskHandlers(nil, memStore, nil)

	ctx := context.Background()
	ctx = WithPrincipal(ctx, identity.Principal{ID: "usr_alice", Role: identity.RoleUser, Namespace: "tenant-dev"})
	ctx = WithTenantNamespace(ctx, "tenant-dev")

	hid := "codex"
	_ = memStore.CreateAgent(ctx, &store.Agent{
		ID:             "agent-dev",
		Name:           "Dev Agent",
		HarnessID:      &hid,
		HarnessType:    hid,
		OwnerKind:      "namespace",
		OwnerNamespace: "tenant-dev",
		Enabled:        true,
		ModelName:      "gpt-5",
	})
	_ = memStore.CreateAgent(ctx, &store.Agent{
		ID:             "agent-disabled",
		Name:           "Disabled Agent",
		HarnessID:      &hid,
		HarnessType:    hid,
		OwnerKind:      "namespace",
		OwnerNamespace: "tenant-dev",
		Enabled:        false,
		ModelName:      "gpt-5",
	})
	_ = memStore.CreateAgent(ctx, &store.Agent{
		ID:             "agent-other-ns",
		Name:           "Other NS Agent",
		HarnessID:      &hid,
		HarnessType:    hid,
		OwnerKind:      "namespace",
		OwnerNamespace: "tenant-other",
		Enabled:        true,
		ModelName:      "gpt-5",
	})

	// 1. Submit task without idempotency key -> 400
	body, _ := json.Marshal(apiv1.CreateTaskRequest{
		WorkspaceName: "repo-auth",
		AgentID:       "agent-dev",
		Prompt:        "Fix race condition",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without Idempotency-Key, got %d", w.Code)
	}

	// 1a. Submit task without agentId -> 400
	missingAgentBody, _ := json.Marshal(apiv1.CreateTaskRequest{
		WorkspaceName: "repo-auth",
		Prompt:        "Fix race condition",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(missingAgentBody)).WithContext(ctx)
	req.Header.Set("Idempotency-Key", "idemp-no-agent")
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without agentId, got %d: %s", w.Code, w.Body.String())
	}

	// 1b. Submit task with unknown agentId -> 400
	badAgentBody, _ := json.Marshal(apiv1.CreateTaskRequest{
		WorkspaceName: "repo-auth",
		Prompt:        "Fix race condition",
		AgentID:       "unknown-agent",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(badAgentBody)).WithContext(ctx)
	req.Header.Set("Idempotency-Key", "idemp-bad-agent")
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 with unknown agentId, got %d: %s", w.Code, w.Body.String())
	}

	// 1c. Submit task with disabled agentId -> 400
	disabledAgentBody, _ := json.Marshal(apiv1.CreateTaskRequest{
		WorkspaceName: "repo-auth",
		Prompt:        "Fix race condition",
		AgentID:       "agent-disabled",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(disabledAgentBody)).WithContext(ctx)
	req.Header.Set("Idempotency-Key", "idemp-disabled-agent")
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 with disabled agentId, got %d: %s", w.Code, w.Body.String())
	}

	// 1d. Submit task with other-tenant agentId -> 403
	otherAgentBody, _ := json.Marshal(apiv1.CreateTaskRequest{
		WorkspaceName: "repo-auth",
		Prompt:        "Fix race condition",
		AgentID:       "agent-other-ns",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(otherAgentBody)).WithContext(ctx)
	req.Header.Set("Idempotency-Key", "idemp-other-agent")
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 with other-tenant agentId, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Submit task successfully -> 201 Created
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set("Idempotency-Key", "idemp-001")
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", w.Code, w.Body.String())
	}
	var created apiv1.TaskResponse
	if err := json.NewDecoder(w.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if created.Status != apiv1.TaskStatePending {
		t.Fatalf("expected status pending, got %s", created.Status)
	}
	if created.ActiveExecutionID == nil || *created.ActiveExecutionID == "" {
		t.Fatal("expected activeExecutionId to be populated")
	}

	// 3. Resubmit same task with same idempotency key -> 200 OK (idempotent replay)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set("Idempotency-Key", "idemp-001")
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for duplicate idempotency key, got %d", w.Code)
	}
	var replayed apiv1.TaskResponse
	_ = json.NewDecoder(w.Body).Decode(&replayed)
	if replayed.ID != created.ID {
		t.Fatalf("expected replayed task ID %s, got %s", created.ID, replayed.ID)
	}

	// 4. Get task
	req = httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+created.ID, nil).WithContext(ctx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", w.Code)
	}

	// 5. List tasks
	req = httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil).WithContext(ctx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", w.Code)
	}
	var listResp apiv1.ListTasksResponse
	_ = json.NewDecoder(w.Body).Decode(&listResp)
	if len(listResp.Tasks) != 1 {
		t.Fatalf("expected 1 task in list, got %d", len(listResp.Tasks))
	}

	// 6. Get execution and executions list
	req = httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+created.ID+"/executions", nil).WithContext(ctx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", w.Code)
	}
	var execList apiv1.ListExecutionsResponse
	_ = json.NewDecoder(w.Body).Decode(&execList)
	if len(execList.Executions) != 1 {
		t.Fatalf("expected 1 execution, got %d", len(execList.Executions))
	}

	// 7. Cancel task
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+created.ID+"/cancel", nil).WithContext(ctx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", w.Code)
	}

	task, _ := memStore.GetTask(ctx, created.ID)
	if task.Status != testStatusCancelled {
		t.Fatalf("expected cancelled status, got %s", task.Status)
	}
}

func TestAgentHandlers(t *testing.T) {
	memStore := newMemTaskStore()
	handlers := NewTaskHandlers(nil, memStore, nil)

	aliceCtx := WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID: "usr_alice", Role: identity.RoleUser, Namespace: "ns-alice",
	}), "ns-alice")
	bobCtx := WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID: "usr_bob", Role: identity.RoleUser, Namespace: "ns-bob",
	}), "ns-bob")
	adminCtx := WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID: "usr_admin", Role: identity.RoleAdmin, Namespace: "default",
	}), "default")

	// 1. Non-admin cannot create platform agent
	platBody, _ := json.Marshal(apiv1.CreateAgentRequest{
		ID:                  "agent-golang",
		Name:                "Go Test Agent",
		HarnessID:           "codex",
		OwnerKind:           "platform",
		ModelName:           "gpt-5",
		VerificationCommand: "go test ./...",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(platBody)).WithContext(aliceCtx)
	w := httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for non-admin creating platform agent, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Admin can create platform agent
	req = httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(platBody)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Tenant user can view platform agent, cannot patch/delete it
	req = httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-golang", nil).WithContext(aliceCtx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", w.Code)
	}
	var got apiv1.AgentResponse
	_ = json.NewDecoder(w.Body).Decode(&got)
	if got.VerificationCommand != "go test ./..." || !got.Enabled {
		t.Fatalf("unexpected agent response: %+v", got)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/agents/agent-golang", nil).WithContext(aliceCtx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden deleting platform agent as user, got %d", w.Code)
	}

	// 4. Tenant user can create, patch, and hard-delete own namespace agent
	userBody, _ := json.Marshal(apiv1.CreateAgentRequest{
		ID:        "agent-alice",
		Name:      "Alice Agent",
		HarnessID: "codex",
		ModelName: "gpt-5",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(userBody)).WithContext(aliceCtx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for user agent, got %d: %s", w.Code, w.Body.String())
	}

	// Cross-tenant user cannot see Alice's agent
	req = httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice", nil).WithContext(bobCtx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant get, got %d", w.Code)
	}

	// Alice patches her agent
	newName := "Alice Updated"
	patchBody, _ := json.Marshal(apiv1.UpdateAgentRequest{Name: &newName})
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/agents/agent-alice", bytes.NewReader(patchBody)).WithContext(aliceCtx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on patch, got %d: %s", w.Code, w.Body.String())
	}

	// Alice deletes unreferenced agent -> 204 No Content, hard-deleted
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/agents/agent-alice", nil).WithContext(aliceCtx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content on delete, got %d", w.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice", nil).WithContext(aliceCtx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after hard delete, got %d", w.Code)
	}

	// 5. Delete referenced agent -> 204 No Content, soft-disabled
	taskBody, _ := json.Marshal(apiv1.CreateTaskRequest{
		WorkspaceName: "repo-auth",
		AgentID:       "agent-golang",
		Prompt:        "Run tests",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(taskBody)).WithContext(aliceCtx)
	req.Header.Set("Idempotency-Key", "idemp-ref-agent")
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/agents/agent-golang", nil).WithContext(adminCtx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content on soft-disable delete, got %d", w.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-golang", nil).WithContext(adminCtx)
	w = httptest.NewRecorder()
	handlers.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK getting soft-disabled agent, got %d", w.Code)
	}
	var disabledResp apiv1.AgentResponse
	_ = json.NewDecoder(w.Body).Decode(&disabledResp)
	if disabledResp.Enabled {
		t.Fatalf("expected agent to be disabled after delete while referenced by task")
	}
}

func TestCreateTaskWithoutWorkspaceName(t *testing.T) {
	memStore := newMemTaskStore()
	memStore.agents["agent-scratch"] = &store.Agent{
		ID:             "agent-scratch",
		Name:           "Scratch Reviewer",
		HarnessType:    "codex",
		ModelName:      "gpt-5",
		OwnerKind:      "platform",
		OwnerNamespace: "",
		Enabled:        true,
	}

	h := NewTaskHandlers(nil, memStore, nil)

	ctx := WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID:        "usr-1",
		Namespace: "default",
		Role:      identity.RoleUser,
	}), "default")
	body := `{"agentId":"agent-scratch","prompt":"review PR #123"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Idempotency-Key", "idem-scratch-1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created without workspaceName, got %d: %s", w.Code, w.Body.String())
	}
	var resp apiv1.TaskResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.WorkspaceName != "" {
		t.Fatalf("expected empty workspaceName for scratch task, got %q", resp.WorkspaceName)
	}
}

func TestTaskBudgetValidationAndResponses(t *testing.T) {
	memStore := newMemTaskStore()
	memStore.agents["agent-budget"] = &store.Agent{
		ID:          "agent-budget",
		Name:        "Budget Agent",
		HarnessType: "codex",
		ModelName:   "gpt-5",
		OwnerKind:   "platform",
		Enabled:     true,
	}

	h := NewTaskHandlers(nil, memStore, nil)
	ctx := WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID:        "usr-1",
		Namespace: "default",
		Role:      identity.RoleUser,
	}), "default")

	invalidCases := []struct {
		name string
		body string
	}{
		{name: "zero maxTotalTokens", body: `{"agentId":"agent-budget","prompt":"hi","maxTotalTokens":0}`},
		{name: "negative maxTotalTokens", body: `{"agentId":"agent-budget","prompt":"hi","maxTotalTokens":-5}`},
		{name: "zero maxCostCents", body: `{"agentId":"agent-budget","prompt":"hi","maxCostCents":0}`},
		{name: "negative maxCostCents", body: `{"agentId":"agent-budget","prompt":"hi","maxCostCents":-1}`},
		{name: "zero maxTurns", body: `{"agentId":"agent-budget","prompt":"hi","maxTurns":0}`},
		{name: "negative maxTurns", body: `{"agentId":"agent-budget","prompt":"hi","maxTurns":-2}`},
	}

	for i, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", strings.NewReader(tc.body)).WithContext(ctx)
			req.Header.Set("Idempotency-Key", fmt.Sprintf("idem-budget-invalid-%d", i))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 Bad Request, got %d: %s", w.Code, w.Body.String())
			}
		})
	}

	validBody := `{"agentId":"agent-budget","prompt":"run within budget","maxTotalTokens":50000,"maxCostCents":250,"maxTurns":12}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", strings.NewReader(validBody)).WithContext(ctx)
	req.Header.Set("Idempotency-Key", "idem-budget-valid")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", w.Code, w.Body.String())
	}

	var created apiv1.TaskResponse
	if err := json.NewDecoder(w.Body).Decode(&created); err != nil {
		t.Fatalf("decode task response: %v", err)
	}
	if created.MaxTotalTokens == nil || *created.MaxTotalTokens != 50000 {
		t.Fatalf("expected MaxTotalTokens=50000, got %v", created.MaxTotalTokens)
	}
	if created.MaxCostCents == nil || *created.MaxCostCents != 250 {
		t.Fatalf("expected MaxCostCents=250, got %v", created.MaxCostCents)
	}
	if created.MaxTurns == nil || *created.MaxTurns != 12 {
		t.Fatalf("expected MaxTurns=12, got %v", created.MaxTurns)
	}

	// Verify persisted microcents on store.Task and usage conversion in GetTask + GetExecution
	storedTask := memStore.tasks[created.ID]
	if storedTask.MaxCostMicrocents == nil || *storedTask.MaxCostMicrocents != 250*MicrocentsPerCent {
		t.Fatalf("expected stored MaxCostMicrocents=%d, got %v", 250*MicrocentsPerCent, storedTask.MaxCostMicrocents)
	}
	storedTask.UsedInputTokens = 1200
	storedTask.UsedOutputTokens = 300
	storedTask.UsedCachedTokens = 400
	storedTask.UsedTurns = 3
	storedTask.UsedCostMicrocents = 15000 // 1.5 cents

	execID := *created.ActiveExecutionID
	storedExec := memStore.executions[execID]
	storedExec.UsedInputTokens = 1200
	storedExec.UsedOutputTokens = 300
	storedExec.UsedCachedTokens = 400
	storedExec.UsedTurns = 3
	storedExec.UsedCostMicrocents = 15000

	getTaskReq := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+created.ID, nil).WithContext(ctx)
	getTaskW := httptest.NewRecorder()
	h.ServeHTTP(getTaskW, getTaskReq)
	if getTaskW.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on GetTask, got %d", getTaskW.Code)
	}
	var gotTask apiv1.TaskResponse
	if err := json.NewDecoder(getTaskW.Body).Decode(&gotTask); err != nil {
		t.Fatalf("decode GetTask: %v", err)
	}
	if gotTask.UsedInputTokens != 1200 || gotTask.UsedOutputTokens != 300 || gotTask.UsedCachedTokens != 400 || gotTask.UsedTurns != 3 || gotTask.UsedCostCents != 1.5 {
		t.Fatalf("unexpected task usage fields: %+v", gotTask)
	}

	getExecReq := httptest.NewRequest(http.MethodGet, "/api/v1/executions/"+execID, nil).WithContext(ctx)
	getExecW := httptest.NewRecorder()
	h.ServeHTTP(getExecW, getExecReq)
	if getExecW.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on GetExecution, got %d", getExecW.Code)
	}
	var gotExec apiv1.ExecutionResponse
	if err := json.NewDecoder(getExecW.Body).Decode(&gotExec); err != nil {
		t.Fatalf("decode GetExecution: %v", err)
	}
	if gotExec.UsedInputTokens != 1200 || gotExec.UsedOutputTokens != 300 || gotExec.UsedCachedTokens != 400 || gotExec.UsedTurns != 3 || gotExec.UsedCostCents != 1.5 {
		t.Fatalf("unexpected execution usage fields: %+v", gotExec)
	}
}

type stubCredentialIDLookup struct {
	creds map[string]struct {
		userID string
		meta   credentials.Metadata
	}
}

func (s *stubCredentialIDLookup) GetByIDInNamespace(_ context.Context, id, userID, ns, _ string) (credentials.Metadata, error) {
	entry, ok := s.creds[id]
	if !ok {
		return credentials.Metadata{}, fmt.Errorf("not found")
	}
	if entry.meta.Scope == credentials.ScopeNamespace {
		if entry.meta.Namespace != ns || ns == "" {
			return credentials.Metadata{}, fmt.Errorf("forbidden")
		}
		return entry.meta, nil
	}
	if entry.userID != userID {
		return credentials.Metadata{}, fmt.Errorf("forbidden")
	}
	return entry.meta, nil
}

func TestAgentAndTaskCredentialAuthorization(t *testing.T) {
	memStore := newMemTaskStore()
	h := NewTaskHandlers(nil, memStore, nil)
	ctx := WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID:        "user-1",
		Namespace: "ns-1",
		Role:      "user",
	}), "ns-1")

	// 1. Fail closed when credential store is unavailable.
	credOpenAI := "cred-openai-user"
	reqBody, _ := json.Marshal(apiv1.CreateAgentRequest{
		Name:         "Agent No Store",
		HarnessID:    "codex",
		ModelName:    "gpt-5",
		OwnerKind:    "namespace",
		CredentialID: &credOpenAI,
	})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(reqBody)).WithContext(ctx))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when credential store unavailable, got %d: %s", w.Code, w.Body.String())
	}

	lookup := &stubCredentialIDLookup{
		creds: map[string]struct {
			userID string
			meta   credentials.Metadata
		}{
			"cred-openai-user": {userID: "user-1", meta: credentials.Metadata{ID: "cred-openai-user", Service: credentials.ServiceOpenAI, Scope: credentials.ScopeNamespace, Namespace: "ns-2"}},
			"cred-ant-user":    {userID: "user-1", meta: credentials.Metadata{ID: "cred-ant-user", Service: credentials.ServiceAnthropic, Scope: credentials.ScopeNamespace, Namespace: "ns-1"}},
			"cred-ant-ns":      {userID: "user-1", meta: credentials.Metadata{ID: "cred-ant-ns", Service: credentials.ServiceAnthropic, Scope: credentials.ScopeNamespace, Namespace: "ns-1"}},
			"cred-other-user":  {userID: "user-2", meta: credentials.Metadata{ID: "cred-other-user", Service: credentials.ServiceOpenAI, Scope: credentials.ScopeNamespace, Namespace: "ns-2"}},
			"cred-git":         {userID: "user-1", meta: credentials.Metadata{ID: "cred-git", Service: credentials.ServiceGitHub, Scope: credentials.ScopeNamespace, Namespace: "ns-1"}},
			"cred-sandbox":     {userID: "user-1", meta: credentials.Metadata{ID: "cred-sandbox", Service: credentials.ServiceOpenAI, Scope: "sandbox", SandboxName: "sbx-1"}},
			"cred-ns":          {userID: "user-2", meta: credentials.Metadata{ID: "cred-ns", Service: credentials.ServiceOpenAI, Scope: credentials.ScopeNamespace, Namespace: "ns-1"}},
		},
	}
	h.SetCredentials(lookup)

	// 2. Reject cross-user, git, sandbox-scoped, and mismatched-provider credentials on agent creation.
	for _, bad := range []struct {
		name    string
		harness string
		credID  string
	}{
		{"cross-user", "codex", "cred-other-user"},
		{"git-cred", "codex", "cred-git"},
		{"sandbox-cred", "codex", "cred-sandbox"},
		{"wrong-provider", "codex", "cred-ant-user"},
	} {
		b, _ := json.Marshal(apiv1.CreateAgentRequest{
			Name:         bad.name,
			HarnessID:    bad.harness,
			ModelName:    "gpt-5",
			OwnerKind:    "namespace",
			CredentialID: &bad.credID,
		})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(b)).WithContext(ctx))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d: %s", bad.name, rec.Code, rec.Body.String())
		}
	}

	// 3. Reject user-scoped credential on namespace-owned agent.
	nsOwnerReq, _ := json.Marshal(apiv1.CreateAgentRequest{
		Name:           "NS Agent",
		HarnessID:      "codex",
		ModelName:      "gpt-5",
		OwnerKind:      "namespace",
		OwnerNamespace: "ns-1",
		CredentialID:   &credOpenAI,
	})
	nsCtx := WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID:        "user-1",
		Namespace: "ns-1",
		Role:      "user",
	}), "ns-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(nsOwnerReq)).WithContext(nsCtx))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for user-scoped credential on namespace agent, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Flexible harness (opencode) accepts anthropic namespace credential even with gpt-4.1 model.
	credAnt := "cred-ant-ns"
	flexReq, _ := json.Marshal(apiv1.CreateAgentRequest{
		Name:         "Flex Agent",
		HarnessID:    "opencode",
		ModelName:    "gpt-4.1",
		OwnerKind:    "namespace",
		CredentialID: &credAnt,
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(flexReq)).WithContext(ctx))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for opencode + anthropic credential, got %d: %s", rec.Code, rec.Body.String())
	}
	var flexAgent apiv1.AgentResponse
	_ = json.NewDecoder(rec.Body).Decode(&flexAgent)

	// 5. Task creation inherits and persists agent's credentialId.
	taskBody, _ := json.Marshal(apiv1.CreateTaskRequest{
		AgentID: flexAgent.ID,
		Prompt:  "Verify inherited credential",
	})
	taskReq := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(taskBody)).WithContext(ctx)
	taskReq.Header.Set("Idempotency-Key", "idemp-inherit-1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, taskReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for task inheriting agent credential, got %d: %s", rec.Code, rec.Body.String())
	}
	var createdTask apiv1.TaskResponse
	_ = json.NewDecoder(rec.Body).Decode(&createdTask)
	if createdTask.CredentialID == nil || *createdTask.CredentialID != credAnt {
		t.Fatalf("expected task to persist inherited credentialId %q, got %+v", credAnt, createdTask.CredentialID)
	}

	// 6. Deleting the agent's credential causes task creation without override to fail.
	delete(lookup.creds, credAnt)
	taskReq2 := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(taskBody)).WithContext(ctx)
	taskReq2.Header.Set("Idempotency-Key", "idemp-inherit-2")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, taskReq2)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when inherited credential was deleted, got %d: %s", rec.Code, rec.Body.String())
	}

	// 7. Flexible harness (opencode with gpt-4.1) without any credentialId is rejected on task submission.
	noCredAgentReq, _ := json.Marshal(apiv1.CreateAgentRequest{
		Name:      "Flex No Cred",
		HarnessID: "opencode",
		ModelName: "gpt-4.1",
		OwnerKind: "namespace",
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(noCredAgentReq)).WithContext(ctx))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for flexible agent without default cred, got %d: %s", rec.Code, rec.Body.String())
	}
	var noCredAgent apiv1.AgentResponse
	_ = json.NewDecoder(rec.Body).Decode(&noCredAgent)
	noCredTaskBody, _ := json.Marshal(apiv1.CreateTaskRequest{
		AgentID: noCredAgent.ID,
		Prompt:  "Should require credentialId",
	})
	noCredTaskReq := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(noCredTaskBody)).WithContext(ctx)
	noCredTaskReq.Header.Set("Idempotency-Key", "idemp-no-cred-flex")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, noCredTaskReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for flexible harness task without credentialId, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAgentNamespaceOnlyAndTaskCancelRBAC(t *testing.T) {
	mem := newMemTaskStore()
	lookup := &stubCredentialIDLookup{
		creds: map[string]struct {
			userID string
			meta   credentials.Metadata
		}{
			"cred-ns-1": {userID: "usr-owner", meta: credentials.Metadata{ID: "cred-ns-1", Service: credentials.ServiceOpenAI, Scope: credentials.ScopeNamespace, Namespace: "ns-team"}},
		},
	}
	h := NewTaskHandlers(nil, mem, nil)
	h.SetCredentials(lookup)

	ownerCtx := WithNamespaceRole(WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID: "usr-owner", Namespace: "ns-team", Role: identity.RoleUser,
	}), "ns-team"), identity.NamespaceRoleOwner)
	memberCtx := WithNamespaceRole(WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID: "usr-member", Namespace: "ns-team", Role: identity.RoleUser,
	}), "ns-team"), identity.NamespaceRoleMember)

	// 1. ownerKind="user" is rejected with 400
	userAgentReq, _ := json.Marshal(apiv1.CreateAgentRequest{
		Name:      "Legacy User Agent",
		HarnessID: "codex",
		OwnerKind: "user",
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(userAgentReq)).WithContext(ownerCtx))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for ownerKind=user, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. member cannot create namespace agent (403)
	credNS := "cred-ns-1"
	nsAgentReq, _ := json.Marshal(apiv1.CreateAgentRequest{
		Name:         "Team Agent",
		HarnessID:    "codex",
		CredentialID: &credNS,
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(nsAgentReq)).WithContext(memberCtx))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member creating agent, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. owner creates namespace agent without modelName (optional) -> 201
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(nsAgentReq)).WithContext(ownerCtx))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for owner creating agent without modelName, got %d: %s", rec.Code, rec.Body.String())
	}
	var createdAgent apiv1.AgentResponse
	_ = json.NewDecoder(rec.Body).Decode(&createdAgent)
	if createdAgent.OwnerKind != "namespace" {
		t.Fatalf("OwnerKind = %q, want namespace", createdAgent.OwnerKind)
	}

	// 4. owner and member each create a task with modelName override
	overrideModel := "gpt-5"
	ownerTaskBody, _ := json.Marshal(apiv1.CreateTaskRequest{
		AgentID:   createdAgent.ID,
		ModelName: &overrideModel,
		Prompt:    "owner task",
	})
	ownerTaskReq := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(ownerTaskBody)).WithContext(ownerCtx)
	ownerTaskReq.Header.Set("Idempotency-Key", "idem-owner-task")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, ownerTaskReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("owner task create = %d: %s", rec.Code, rec.Body.String())
	}
	var ownerTask apiv1.TaskResponse
	_ = json.NewDecoder(rec.Body).Decode(&ownerTask)
	if ownerTask.ModelName == nil || *ownerTask.ModelName != "gpt-5" {
		t.Fatalf("expected persisted task modelName gpt-5, got %v", ownerTask.ModelName)
	}

	memberTaskBody, _ := json.Marshal(apiv1.CreateTaskRequest{
		AgentID: createdAgent.ID,
		Prompt:  "member task",
	})
	memberTaskReq := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(memberTaskBody)).WithContext(memberCtx)
	memberTaskReq.Header.Set("Idempotency-Key", "idem-member-task")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, memberTaskReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("member task create = %d: %s", rec.Code, rec.Body.String())
	}
	var memberTask apiv1.TaskResponse
	_ = json.NewDecoder(rec.Body).Decode(&memberTask)

	// 5. member can view owner's task and executions (200), but cannot cancel it (403)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+ownerTask.ID, nil).WithContext(memberCtx))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for member viewing owner's task, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+ownerTask.ID+"/executions", nil).WithContext(memberCtx))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for member viewing owner's task executions, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+ownerTask.ID+"/cancel", nil).WithContext(memberCtx))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member cancelling owner's task, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. member can cancel own task (200)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+memberTask.ID+"/cancel", nil).WithContext(memberCtx))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for member cancelling own task, got %d: %s", rec.Code, rec.Body.String())
	}

	// 7. owner can cancel any task in namespace (200)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+ownerTask.ID+"/cancel", nil).WithContext(ownerCtx))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for owner cancelling task, got %d: %s", rec.Code, rec.Body.String())
	}
}
