package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/contract"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
)

func TestWriteRuntimeSpecBestEffort(t *testing.T) {
	spec := &contract.RuntimeSpec{ExecutionID: "e1"}
	dir := t.TempDir()
	path := filepath.Join(dir, "runtime.json")
	if !writeRuntimeSpecBestEffort(dir, path, spec) {
		t.Fatal("expected spec to be written")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "absent")
	if writeRuntimeSpecBestEffort(missing, filepath.Join(missing, "runtime.json"), spec) {
		t.Fatal("expected no write when directory is missing")
	}
}

func TestBuildRuntimeSpecUsesEnvNamesOnly(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "https://llm.example.test/v1")
	t.Setenv("OPENAI_API_KEY", "sk-do-not-leak")
	ts := &agents.TaskSpec{ExecutionID: "e2", Model: "m1", Provider: "openai", HarnessSessionID: "s1"}
	spec := buildRuntimeSpec(ts, "/workspace", os.Environ())
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-do-not-leak") {
		t.Fatalf("secret leaked: %s", raw)
	}
	if spec.Model.APIKeyEnv != "OPENAI_API_KEY" || spec.Session.ResumeID != "s1" || spec.ExecutionID != "e2" {
		t.Fatalf("unexpected spec: %+v", spec)
	}
}

func TestBuildRuntimeSpecReadsProvidedEnvNotProcessEnv(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "https://process.example.test/v1")
	env := []string{
		"ANTHROPIC_BASE_URL=https://extra.example.test",
		"ANTHROPIC_API_KEY=sk-ant-do-not-leak",
	}
	spec := buildRuntimeSpec(&agents.TaskSpec{Model: "m"}, "/workspace", env)
	if spec.Model.BaseURL != "https://extra.example.test" || spec.Model.APIKeyEnv != "ANTHROPIC_API_KEY" {
		t.Fatalf("expected model derived from provided env, got %+v", spec.Model)
	}
}
