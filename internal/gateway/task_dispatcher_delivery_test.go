package gateway

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/plugins"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func readTarEntries(r io.Reader) map[string][]byte {
	out := make(map[string][]byte)
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			break
		}
		out[hdr.Name] = data
	}
	return out
}

const (
	testBinShCmd     = "/bin/sh"
	testWriteFileCmd = "write-file"
)

func extractControlFilesFromMock(t *testing.T, mock *mockTaskRemoteExec) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte)
	for _, cmd := range mock.commands {
		joined := strings.Join(cmd, " ")
		data := mock.stdins[joined]
		if len(cmd) >= 3 && cmd[0] == testBinShCmd && cmd[1] == "-c" && strings.Contains(cmd[2], "tar -xf - -C /run/buddy") {
			for k, v := range readTarEntries(bytes.NewReader(data)) {
				out[k] = v
			}
			continue
		}
		if len(cmd) >= 3 && cmd[1] == testWriteFileCmd && strings.HasPrefix(cmd[2], "/run/buddy/") {
			out[strings.TrimPrefix(cmd[2], "/run/buddy/")] = data
		}
	}
	return out
}

type fakeDeliveryRunner struct {
	namespace string
	podName   string
	sandbox   string
}

func (r fakeDeliveryRunner) Namespace() string   { return r.namespace }
func (r fakeDeliveryRunner) PodName() string     { return r.podName }
func (r fakeDeliveryRunner) SandboxName() string { return r.sandbox }
func (r fakeDeliveryRunner) Release(context.Context, int, int, bool) error {
	return nil
}

type skillMemTaskStore struct {
	*memTaskStore
	skills []store.Skill
}

func (s *skillMemTaskStore) ListSkills(context.Context, string) ([]store.Skill, error) {
	return s.skills, nil
}

func (s *skillMemTaskStore) GetSkillByName(context.Context, string, string) (*store.Skill, error) {
	return nil, store.ErrNotFound
}

func (s *skillMemTaskStore) CreateSkill(_ context.Context, sk store.Skill) (*store.Skill, error) {
	return &sk, nil
}

func (s *skillMemTaskStore) UpdateSkill(context.Context, string, string, store.SkillPatch) (*store.Skill, error) {
	return nil, store.ErrNotFound
}

func (s *skillMemTaskStore) DeleteSkill(context.Context, string, string) error {
	return nil
}

type countingConnectorStore struct {
	*fakeConnectorCapabilityStore
	listBindingsCalls    atomic.Int32
	listConnectorsCalls  atomic.Int32
	listCredentialsCalls atomic.Int32
	listBindingsErr      error
	listCredentialsErr   error
}

func (c *countingConnectorStore) ListBindings(ctx context.Context, namespace, targetType, targetID string) ([]connectors.Binding, error) {
	c.listBindingsCalls.Add(1)
	if c.listBindingsErr != nil {
		return nil, c.listBindingsErr
	}
	return c.fakeConnectorCapabilityStore.ListBindings(ctx, namespace, targetType, targetID)
}

func (c *countingConnectorStore) ListConnectors(ctx context.Context, namespace string) ([]connectors.Connector, error) {
	c.listConnectorsCalls.Add(1)
	return c.fakeConnectorCapabilityStore.ListConnectors(ctx, namespace)
}

func (c *countingConnectorStore) ListCredentials(context.Context, string) ([]connectors.Credential, error) {
	c.listCredentialsCalls.Add(1)
	if c.listCredentialsErr != nil {
		return nil, c.listCredentialsErr
	}
	return nil, nil
}

func TestDeliverTaskInputsSkillDigestHitManifestPaths(t *testing.T) {
	ms := &skillMemTaskStore{
		memTaskStore: newMemTaskStore(),
		skills: []store.Skill{
			{
				ID:          "sk-1",
				Namespace:   "default",
				Name:        "my-skill",
				Description: "Test skill",
				Content:     "# My Skill",
				Enabled:     true,
			},
		},
	}
	mockExec := &mockTaskRemoteExec{
		handlers: map[string]func(stdout, stderr io.Writer) int{
			"--check-digest": func(stdout, _ io.Writer) int {
				_, _ = io.WriteString(stdout, "HIT\n")
				return 0
			},
		},
	}
	d := NewTaskDispatcher(ms, nil, mockExec, "worker-hit")
	runner := fakeDeliveryRunner{namespace: "default", podName: "pod-1", sandbox: "sbx-1"}
	plan := agents.RunPlan{
		TaskJSON:         []byte(`{"task_id":"t-1","thread_id":"th-1"}`),
		PromptText:       []byte("hello"),
		SystemPromptText: []byte("system"),
		SkillsTargetDir:  "/workspace/.claude/skills",
	}

	res, err := d.deliverTaskInputs(context.Background(), "default", "", runner, plan, false)
	if err != nil {
		t.Fatalf("deliverTaskInputs failed: %v (res=%+v)", err, res)
	}

	for _, cmd := range mockExec.commands {
		joined := strings.Join(cmd, " ")
		if strings.Contains(joined, "rm -rf /run/buddy/skills ") || strings.Contains(joined, "rm -rf /run/buddy/skills\n") || strings.HasSuffix(joined, "rm -rf /run/buddy/skills") {
			t.Fatalf("unexpected wipe of /run/buddy/skills on HIT: %q", joined)
		}
		if strings.Contains(joined, "unpack-skills") && !strings.Contains(joined, "--check-digest") {
			t.Fatalf("unexpected unpack-skills upload on HIT: %q", joined)
		}
		if strings.Contains(joined, testWriteFileCmd) {
			t.Fatalf("unexpected write-file call on HIT: %q", joined)
		}
	}

	files := extractControlFilesFromMock(t, mockExec)
	var manifest []stagedSkillManifestEntry
	if err := json.Unmarshal(files["skills/manifest.json"], &manifest); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if len(manifest) != 1 {
		t.Fatalf("expected 1 manifest entry, got %d", len(manifest))
	}
	wantPath := "/workspace/.claude/skills/my-skill/SKILL.md"
	if manifest[0].Path != wantPath {
		t.Fatalf("manifest[0].Path = %q, want %q", manifest[0].Path, wantPath)
	}
}

func TestDeliverTaskInputsBatchesControlFilesAndFallsBack(t *testing.T) {
	runner := fakeDeliveryRunner{namespace: "default", podName: "pod-1", sandbox: "sbx-1"}
	plan := agents.RunPlan{
		TaskJSON:         []byte(`{"task_id":"t-batch"}`),
		PromptText:       []byte("prompt body"),
		HistoryPrompt:    []byte("history body"),
		SystemPromptText: []byte("system body"),
		MemoryText:       []byte("memory body"),
	}

	t.Run("single exec tar batch", func(t *testing.T) {
		mockExec := &mockTaskRemoteExec{}
		d := NewTaskDispatcher(newMemTaskStore(), nil, mockExec, "worker-batch")
		if _, err := d.deliverTaskInputs(context.Background(), "default", "", runner, plan, false); err != nil {
			t.Fatalf("deliverTaskInputs failed: %v", err)
		}

		tarCalls := 0
		writeFileCalls := 0
		for _, cmd := range mockExec.commands {
			joined := strings.Join(cmd, " ")
			if len(cmd) >= 3 && cmd[0] == testBinShCmd && cmd[1] == "-c" && strings.Contains(cmd[2], "tar -xf - -C /run/buddy") {
				tarCalls++
				if !strings.Contains(cmd[2], "[ -L '/run/buddy/task.json' ]") {
					t.Fatalf("expected symlink guard in tar command: %s", cmd[2])
				}
				guardIdx := strings.Index(cmd[2], "if [ -L /run/buddy/skills ]")
				cleanIdx := strings.Index(cmd[2], "find /run/buddy/skills -mindepth 1 -maxdepth 1 -type d -exec rm -rf -- {} +\n")
				tarIdx := strings.Index(cmd[2], "exec tar -xf - -C /run/buddy")
				if guardIdx < 0 || cleanIdx < 0 || tarIdx < 0 {
					t.Fatalf("expected symlink guard, staged skill dir cleanup, and tar extract in command: %s", cmd[2])
				}
				if !(guardIdx < cleanIdx && cleanIdx < tarIdx) {
					t.Fatalf("expected staged skill dir cleanup after /run/buddy/skills guard and before tar extract: %s", cmd[2])
				}
			}
			if strings.Contains(joined, testWriteFileCmd) {
				writeFileCalls++
			}
		}
		if tarCalls != 1 {
			t.Fatalf("expected 1 batched tar call, got %d (commands=%v)", tarCalls, mockExec.commands)
		}
		if writeFileCalls != 0 {
			t.Fatalf("expected 0 write-file calls when tar succeeds, got %d", writeFileCalls)
		}

		files := extractControlFilesFromMock(t, mockExec)
		want := map[string]string{
			"task.json":               `{"task_id":"t-batch"}`,
			"prompt.txt":              "prompt body",
			"prompt-with-history.txt": "history body",
			"skills/manifest.json":    "[]",
			"connectors.json":         "[]",
			"system-prompt.txt":       "system body",
			"memory.md":               "memory body",
		}
		for name, expected := range want {
			got, ok := files[name]
			if !ok {
				t.Errorf("missing file %q in tar bundle", name)
				continue
			}
			if string(got) != expected {
				t.Errorf("file %q = %q, want %q", name, string(got), expected)
			}
		}
	})

	t.Run("fallback to write-file on tar failure", func(t *testing.T) {
		mockExec := &mockTaskRemoteExec{
			errHandlers: map[string]func(stdout, stderr io.Writer) (int, error){
				"tar -xf - -C /run/buddy": func(_, stderr io.Writer) (int, error) {
					_, _ = io.WriteString(stderr, "tar: not found\n")
					return 127, errors.New("exit status 127")
				},
			},
		}
		d := NewTaskDispatcher(newMemTaskStore(), nil, mockExec, "worker-fallback")
		if _, err := d.deliverTaskInputs(context.Background(), "default", "", runner, plan, false); err != nil {
			t.Fatalf("deliverTaskInputs fallback failed: %v", err)
		}

		writeFileCount := 0
		for _, cmd := range mockExec.commands {
			if len(cmd) >= 3 && cmd[1] == testWriteFileCmd {
				writeFileCount++
			}
		}
		if writeFileCount != 7 {
			t.Fatalf("expected 7 fallback write-file calls, got %d", writeFileCount)
		}
	})
}

func TestDeliverTaskInputsRejectsUnsafeControlFilePaths(t *testing.T) {
	badPaths := []string{
		"/etc/passwd",
		"/run/buddy/",
		"/run/buddy/../escape",
		"/run/buddy/foo/../bar",
		"/run/buddy/-rf",
		"/run/buddy/a\\b",
		"/run/buddy/foo;id",
		"/run/buddy/foo'bar",
		"/run/buddy/$(id)",
		"/run/buddy/with space",
	}
	for _, p := range badPaths {
		if _, err := validateControlFileRelPath(p); err == nil {
			t.Errorf("expected path %q to be rejected", p)
		}
	}
	if rel, err := validateControlFileRelPath("/run/buddy/skills/manifest.json"); err != nil || rel != "skills/manifest.json" {
		t.Fatalf("expected valid path skills/manifest.json, got rel=%q err=%v", rel, err)
	}
}

func TestDeliverTaskInputsFallbackWriteStagedSkillsPreservesManifest(t *testing.T) {
	ms := &skillMemTaskStore{
		memTaskStore: newMemTaskStore(),
		skills: []store.Skill{
			{
				ID:        "sk-2",
				Namespace: "default",
				Name:      "alpha",
				Content:   "# Alpha",
				Enabled:   true,
			},
		},
	}
	mockExec := &mockTaskRemoteExec{
		errHandlers: map[string]func(stdout, stderr io.Writer) (int, error){
			"--check-digest": func(_, _ io.Writer) (int, error) {
				return 1, errors.New("not supported")
			},
		},
	}
	d := NewTaskDispatcher(ms, nil, mockExec, "worker-fb-skills")
	runner := fakeDeliveryRunner{namespace: "default", podName: "pod-1", sandbox: "sbx-1"}
	plan := agents.RunPlan{
		TaskJSON:         []byte(`{"task_id":"t-fb"}`),
		PromptText:       []byte("hello"),
		SystemPromptText: []byte("sys"),
		SkillsTargetDir:  "/workspace/.claude/skills",
	}
	if _, err := d.deliverTaskInputs(context.Background(), "default", "", runner, plan, false); err != nil {
		t.Fatalf("deliverTaskInputs failed: %v", err)
	}

	sawTargetedClean := false
	sawSkillWrite := false
	for _, cmd := range mockExec.commands {
		joined := strings.Join(cmd, " ")
		if strings.Contains(joined, "rm -rf /run/buddy/skills ") || strings.HasSuffix(joined, "rm -rf /run/buddy/skills") {
			t.Fatalf("must not wipe /run/buddy/skills directory (would delete manifest.json): %q", joined)
		}
		if strings.Contains(joined, "find /run/buddy/skills -mindepth 1 -maxdepth 1 -type d -exec rm -rf -- {} +") {
			sawTargetedClean = true
		}
		if strings.Contains(joined, "write-file /run/buddy/skills/alpha/SKILL.md") {
			sawSkillWrite = true
		}
	}
	if !sawTargetedClean {
		t.Fatal("expected targeted cleanup of staged skill dirs under /run/buddy/skills on fallback")
	}
	if !sawSkillWrite {
		t.Fatal("expected fallback write-file for alpha/SKILL.md")
	}
}

func TestTaskDispatcherDeduplicatesResolveConnectorBindings(t *testing.T) {
	base := &fakeConnectorCapabilityStore{
		connectors: []connectors.Connector{
			{ID: "c1", Namespace: "default", Slug: "github", Kind: connectors.KindHTTP, Enabled: true},
		},
		bindings: []connectors.Binding{
			{Namespace: "default", ConnectorID: "c1", TargetType: connectors.TargetAgent, TargetID: "agent-1", Enabled: true},
		},
	}
	cs := &countingConnectorStore{fakeConnectorCapabilityStore: base}
	d := NewTaskDispatcher(newMemTaskStore(), nil, nil, "worker-dedup")
	d.SetConnectorStore(cs)

	ctx := withConnectorBindingsCache(context.Background())
	for i := 0; i < 3; i++ {
		res, err := d.resolveConnectorBindings(ctx, "default", "agent-1", "task-1", "thread-1", "sbx-warm")
		if err != nil {
			t.Fatalf("call %d failed: %v", i, err)
		}
		if len(res.slugs) != 1 || res.slugs[0] != "github" {
			t.Fatalf("call %d unexpected slugs: %v", i, res.slugs)
		}
	}
	if got := cs.listConnectorsCalls.Load(); got != 1 {
		t.Fatalf("expected ListConnectors called once for identical key, got %d", got)
	}

	// Different sandbox name should trigger a fresh query and cache independently.
	if _, err := d.resolveConnectorBindings(ctx, "default", "agent-1", "task-1", "thread-1", "sbx-other"); err != nil {
		t.Fatalf("other sandbox failed: %v", err)
	}
	if got := cs.listConnectorsCalls.Load(); got != 2 {
		t.Fatalf("expected ListConnectors called twice after different sandbox, got %d", got)
	}

	// Errors are not cached so subsequent attempts can recover.
	errCtx := withConnectorBindingsCache(context.Background())
	cs.listBindingsErr = errors.New("db hiccup")
	if _, err := d.resolveConnectorBindings(errCtx, "default", "agent-1", "task-1", "thread-1", "sbx-err"); err == nil {
		t.Fatal("expected error from ListBindings")
	}
	cs.listBindingsErr = nil
	if res, err := d.resolveConnectorBindings(errCtx, "default", "agent-1", "task-1", "thread-1", "sbx-err"); err != nil || len(res.slugs) != 1 {
		t.Fatalf("expected recovery after transient error, got res=%+v err=%v", res, err)
	}
}

type failingLogStore struct {
	*memTaskStore
	err error
}

func (f *failingLogStore) AppendExecutionLog(context.Context, string, string) error {
	return f.err
}

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestTaskDispatcherLogsSwallowedErrors(t *testing.T) {
	var logBuf syncLogBuffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	// 1. liveLogWriter.flush() error
	lw := newLiveLogWriter(context.Background(), &failingLogStore{memTaskStore: newMemTaskStore(), err: errors.New("log write boom")}, "exec-log-err")
	_, _ = lw.Write([]byte("hello world"))
	lw.flush()
	_ = lw.Close()

	// 2. resolveConnectorBindings ListCredentials error
	base := &fakeConnectorCapabilityStore{
		connectors: []connectors.Connector{
			{ID: "c1", Namespace: "default", Slug: "slack", Kind: connectors.KindHTTP, Enabled: true},
		},
		bindings: []connectors.Binding{
			{Namespace: "default", ConnectorID: "c1", TargetType: connectors.TargetAgent, TargetID: "agent-1", Enabled: true},
		},
	}
	cs := &countingConnectorStore{
		fakeConnectorCapabilityStore: base,
		listCredentialsErr:           errors.New("creds boom"),
	}
	d := NewTaskDispatcher(newMemTaskStore(), nil, &mockTaskRemoteExec{
		errHandlers: map[string]func(stdout, stderr io.Writer) (int, error){
			"--check-digest": func(_, _ io.Writer) (int, error) { return 1, errors.New("check boom") },
		},
	}, "worker-warn")
	d.SetConnectorStore(cs)
	_, _ = d.resolveConnectorBindings(context.Background(), "default", "agent-1", "task-1", "th-1", "sbx-1")

	// 3. deliverTaskInputs resolveConnectorBindings error + check-digest error
	cs.listCredentialsErr = nil
	cs.listBindingsErr = errors.New("bindings boom")
	runner := fakeDeliveryRunner{namespace: "default", podName: "pod-1", sandbox: "sbx-1"}
	plan := agents.RunPlan{
		TaskJSON:         []byte(`{"task_id":"t-warn"}`),
		PromptText:       []byte("p"),
		SystemPromptText: []byte("s"),
		SkillsTargetDir:  "/workspace/.claude/skills",
	}
	_, _ = d.deliverTaskInputs(context.Background(), "default", "", runner, plan, false)

	logged := logBuf.String()
	for _, want := range []string{
		"failed to append execution log chunk",
		"failed to list connector credentials for bindings digest",
		"failed to resolve connector bindings during task input delivery",
		"unpack-skills check-digest failed",
	} {
		if !strings.Contains(logged, want) {
			t.Errorf("expected warning log containing %q, got:\n%s", want, logged)
		}
	}
}

func TestTaskDispatcherParsedSkillsCache(t *testing.T) {
	d := &TaskDispatcher{}
	k1 := "https://github.com/acme/repo\x00sha1\x00sub\x00digest1"
	k2 := "https://github.com/acme/repo\x00sha1\x00sub\x00digest2"
	if _, ok := d.getParsedCatalogSkills(k1); ok {
		t.Fatal("expected cache miss on empty cache")
	}
	d.putParsedCatalogSkills(k1, cachedParsedSkills{
		skillsMeta: []plugins.SkillMetadata{{Name: "s1", Description: "d1"}},
	})
	got, ok := d.getParsedCatalogSkills(k1)
	if !ok || len(got.skillsMeta) != 1 || got.skillsMeta[0].Name != "s1" {
		t.Fatalf("expected cache hit for k1, got ok=%v val=%+v", ok, got)
	}
	if _, ok := d.getParsedCatalogSkills(k2); ok {
		t.Fatal("expected cache miss for different archive digest")
	}
}

type fakeAgentMemoryTaskStore struct {
	*memTaskStore
	gotWorkspace string
	memories     []store.AgentMemory
}

func (f *fakeAgentMemoryTaskStore) ListAgentMemories(_ context.Context, _ string, _ string, workspaceName string, _ int) ([]store.AgentMemory, error) {
	f.gotWorkspace = workspaceName
	var out []store.AgentMemory
	for _, m := range f.memories {
		if m.WorkspaceName == "" || m.WorkspaceName == workspaceName {
			out = append(out, m)
		}
	}
	return out, nil
}

func TestDeliverTaskInputsPassesWorkspaceToTopicMemories(t *testing.T) {
	ms := &fakeAgentMemoryTaskStore{
		memTaskStore: newMemTaskStore(),
		memories: []store.AgentMemory{
			{AgentID: "agent-1", Namespace: "default", WorkspaceName: "ws-alpha", Key: "alpha-topic", Summary: "Alpha workspace note"},
			{AgentID: "agent-1", Namespace: "default", WorkspaceName: "ws-beta", Key: "beta-topic", Summary: "Beta workspace note"},
		},
	}
	mockExec := &mockTaskRemoteExec{}
	d := NewTaskDispatcher(ms, nil, mockExec, "worker-ws-mem")
	runner := fakeDeliveryRunner{namespace: "default", podName: "pod-1", sandbox: "sbx-1"}
	plan := agents.RunPlan{
		AgentID:          "agent-1",
		TaskJSON:         []byte(`{"task_id":"t-ws","thread_id":"th-ws"}`),
		PromptText:       []byte("hello"),
		SystemPromptText: []byte("system"),
		MemoryText:       []byte("pinned"),
	}

	if _, err := d.deliverTaskInputs(context.Background(), "default", "ws-alpha", runner, plan, false); err != nil {
		t.Fatalf("deliverTaskInputs failed: %v", err)
	}
	if ms.gotWorkspace != "ws-alpha" {
		t.Fatalf("expected ListAgentMemories called with ws-alpha, got %q", ms.gotWorkspace)
	}

	files := extractControlFilesFromMock(t, mockExec)
	sysPrompt := string(files["system-prompt.txt"])
	memFile := string(files["memory.md"])
	if !strings.Contains(sysPrompt, "alpha-topic") || strings.Contains(sysPrompt, "beta-topic") {
		t.Fatalf("unexpected topic memories in system-prompt.txt: %q", sysPrompt)
	}
	if !strings.Contains(memFile, "alpha-topic") || strings.Contains(memFile, "beta-topic") {
		t.Fatalf("unexpected topic memories in memory.md: %q", memFile)
	}
}
