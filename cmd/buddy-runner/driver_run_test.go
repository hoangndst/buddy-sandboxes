package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
)

type fakeDriver struct {
	mu     sync.Mutex
	events chan drivers.Event
	inputs []drivers.InputResponse
	steers []string
	cancel int
	closed bool
	sid    string
}

func (f *fakeDriver) Start(context.Context, drivers.RunConfig) error { return nil }
func (f *fakeDriver) SendPrompt(_ context.Context, p string) error {
	f.mu.Lock()
	f.steers = append(f.steers, p)
	f.mu.Unlock()
	return nil
}
func (f *fakeDriver) RespondInput(_ context.Context, r drivers.InputResponse) error {
	f.mu.Lock()
	f.inputs = append(f.inputs, r)
	f.mu.Unlock()
	return nil
}
func (f *fakeDriver) Cancel(context.Context) error {
	f.mu.Lock()
	f.cancel++
	f.mu.Unlock()
	return nil
}
func (f *fakeDriver) Events() <-chan drivers.Event { return f.events }
func (f *fakeDriver) SessionID() string {
	if f.sid != "" {
		return f.sid
	}
	return "sess-1"
}
func (f *fakeDriver) Close() error {
	f.mu.Lock()
	if !f.closed {
		f.closed = true
		close(f.events)
	}
	f.mu.Unlock()
	return nil
}

func TestSelectDriverForHarness(t *testing.T) {
	cases := map[string]string{
		"claude":      "/usr/local/bin/claude",
		"claude-code": "/usr/local/bin/claude",
		"codex":       "/usr/local/bin/codex",
		"opencode":    "/usr/local/bin/opencode",
		"hermes":      "/usr/local/bin/hermes",
		"antigravity": "/usr/local/bin/agy",
		"agy":         "/usr/local/bin/agy",
		"shell":       "/bin/sh",
	}
	for id, wantBin := range cases {
		d, bin := selectDriverForHarness(id)
		if d == nil || bin != wantBin {
			t.Fatalf("harness %q: want binary %q, got (%v, %q)", id, wantBin, d, bin)
		}
	}
}

func TestControlLoopAndEventWriter(t *testing.T) {
	fd := &fakeDriver{events: make(chan drivers.Event, 2)}
	in := strings.Join([]string{
		`{"type":"input_response","request_id":"r1","decision":"approve"}`,
		`{"type":"steer","message":"focus on tests"}`,
		`{"type":"cancel"}`,
	}, "\n")
	runControlLoop(context.Background(), strings.NewReader(in), fd, nil, nil)
	if len(fd.inputs) != 1 || fd.inputs[0].RequestID != "r1" {
		t.Fatalf("unexpected inputs: %+v", fd.inputs)
	}
	if len(fd.steers) != 1 || fd.steers[0] != "focus on tests" {
		t.Fatalf("unexpected steers: %+v", fd.steers)
	}
	if fd.cancel != 1 {
		t.Fatalf("expected 1 cancel, got %d", fd.cancel)
	}

	fd.events <- drivers.Event{Type: drivers.EventMessage, Data: map[string]any{"text": "final"}}
	close(fd.events)
	var out bytes.Buffer
	last, completed, runErr := writeDriverEvents(context.Background(), &out, nil, fd)
	if runErr != nil || last != "final" || completed || !strings.Contains(out.String(), `"type":"message"`) {
		t.Fatalf("unexpected output: last=%q completed=%v err=%v out=%q", last, completed, runErr, out.String())
	}
}

func TestExecuteDriverRunCompletesWithoutDeadlock(t *testing.T) {
	dir := t.TempDir()
	promptFile := filepath.Join(dir, "prompt.txt")
	responseFile := filepath.Join(dir, "response.md")
	if err := os.WriteFile(promptFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Channel intentionally stays open until Close() is called.
	fd := &fakeDriver{events: make(chan drivers.Event, 4), sid: "sess-resumed"}
	fd.events <- drivers.Event{Type: drivers.EventMessage, Data: map[string]any{"text": "all done"}}
	fd.events <- drivers.Event{Type: drivers.EventStatus, Data: map[string]any{"phase": "completed"}}

	orig := driverSelector
	driverSelector = func(string) (drivers.Driver, string) { return fd, "/fake/bin" }
	defer func() { driverSelector = orig }()

	done := make(chan struct{})
	var code int
	var last, sid string
	var resumed bool
	var runErr error
	go func() {
		defer close(done)
		spec := &agents.TaskSpec{
			HarnessID:        "claude-code",
			HarnessSessionID: "sess-resumed",
			PromptFile:       promptFile,
		}
		code, last, sid, resumed, runErr = executeDriverRun(spec, dir, responseFile, make(chan os.Signal, 1))
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("executeDriverRun deadlocked waiting for d.Events() to close")
	}
	if code != 0 || runErr != nil || last != "all done" || sid != "sess-resumed" || !resumed {
		t.Fatalf("unexpected result: code=%d err=%v last=%q sid=%q resumed=%v", code, runErr, last, sid, resumed)
	}
}

func TestWriteDriverEventsAccumulatesACPContentChunksAndIgnoresPostCompleteKill(t *testing.T) {
	dir := t.TempDir()
	promptFile := filepath.Join(dir, "prompt.txt")
	responseFile := filepath.Join(dir, "response.md")
	if err := os.WriteFile(promptFile, []byte("Hi"), 0o600); err != nil {
		t.Fatal(err)
	}

	fd := &killErrDriver{fakeDriver: &fakeDriver{events: make(chan drivers.Event, 8), sid: "ses-acp"}}
	fd.events <- drivers.Event{
		Type: drivers.EventMessage,
		Data: map[string]any{"content": map[string]any{"type": "text", "text": "Hi!"}},
	}
	fd.events <- drivers.Event{
		Type: drivers.EventMessage,
		Data: map[string]any{"content": map[string]any{"type": "text", "text": " What can"}},
	}
	fd.events <- drivers.Event{
		Type: drivers.EventMessage,
		Data: map[string]any{"content": map[string]any{"type": "text", "text": " I help you with?"}},
	}
	fd.events <- drivers.Event{Type: drivers.EventStatus, Data: map[string]any{"phase": "completed"}}

	orig := driverSelector
	driverSelector = func(string) (drivers.Driver, string) { return fd, "/fake/opencode" }
	defer func() { driverSelector = orig }()

	spec := &agents.TaskSpec{HarnessID: "opencode", PromptFile: promptFile}
	code, last, sid, _, runErr := executeDriverRun(spec, dir, responseFile, make(chan os.Signal, 1))
	if code != 0 || runErr != nil || sid != "ses-acp" {
		t.Fatalf("expected clean exit 0 despite post-completed signal: killed, got code=%d err=%v sid=%q", code, runErr, sid)
	}
	want := "Hi! What can I help you with?"
	if last != want {
		t.Fatalf("expected accumulated ACP text %q, got %q", want, last)
	}
	gotFile, err := os.ReadFile(responseFile)
	if err != nil || string(gotFile) != want {
		t.Fatalf("expected response.md %q, got %q (err=%v)", want, string(gotFile), err)
	}
}

type killErrDriver struct{ *fakeDriver }

func (k *killErrDriver) Close() error {
	_ = k.fakeDriver.Close()
	return os.ErrProcessDone
}

func TestExecuteDriverRunShellCompletesCleanly(t *testing.T) {
	dir := t.TempDir()
	promptFile := filepath.Join(dir, "prompt.txt")
	responseFile := filepath.Join(dir, "response.md")
	if err := os.WriteFile(promptFile, []byte("echo hi\nexit 0"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := &agents.TaskSpec{HarnessID: "shell", PromptFile: promptFile}
	code, _, _, _, err := executeDriverRun(spec, dir, responseFile, make(chan os.Signal, 1))
	if err != nil || code != 0 {
		t.Fatalf("expected shell executeDriverRun exit 0, got code=%d err=%v", code, err)
	}
}

type failingControlDriver struct {
	*fakeDriver
	err error
}

func (f *failingControlDriver) SendPrompt(context.Context, string) error { return f.err }
func (f *failingControlDriver) RespondInput(context.Context, drivers.InputResponse) error {
	return f.err
}
func (f *failingControlDriver) Cancel(context.Context) error { return f.err }

func TestControlLoopEmitsErrorsOnDriverFailure(t *testing.T) {
	fd := &failingControlDriver{
		fakeDriver: &fakeDriver{events: make(chan drivers.Event, 1)},
		err:        errors.New("stdin broken"),
	}
	in := strings.Join([]string{
		`{not-json`,
		`{"type":"input_response","request_id":"r1","decision":"approve"}`,
		`{"type":"steer","message":"keep going"}`,
		`{"type":"cancel"}`,
	}, "\n")
	var out bytes.Buffer
	var outMu sync.Mutex
	runControlLoop(context.Background(), strings.NewReader(in), fd, &out, &outMu)

	got := out.String()
	for _, want := range []string{
		`"type":"error"`,
		`"action":"parse_control_frame"`,
		`"action":"input_response"`,
		`"action":"steer"`,
		`"action":"cancel"`,
		`stdin broken`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %s in control loop output, got: %s", want, got)
		}
	}
}
