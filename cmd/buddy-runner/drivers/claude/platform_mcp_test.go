package claude

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

type fakeProc struct {
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
}

func (f *fakeProc) Stdin() io.WriteCloser { return f.stdin }
func (f *fakeProc) Stdout() io.ReadCloser { return f.stdout }
func (f *fakeProc) Stderr() io.ReadCloser { return f.stderr }
func (f *fakeProc) Wait() error           { return nil }
func (f *fakeProc) Kill() error           { return nil }

func TestClaudeDriverWiresPlatformMCPWithoutLeakingTokenInArgv(t *testing.T) {
	const secretToken = "bmcp_super_secret_claude_token"
	var gotArgs []string
	var configPath string

	d := New(func(_ context.Context, _ string, args []string, _ string, _ []string) (drivers.Process, error) {
		gotArgs = append([]string(nil), args...)
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--mcp-config" {
				configPath = args[i+1]
			}
		}
		pr, pw := io.Pipe()
		_ = pw.Close()
		inR, inW := io.Pipe()
		_ = inR.Close()
		return &fakeProc{stdin: inW, stdout: pr, stderr: pr}, nil
	})

	err := d.Start(context.Background(), drivers.RunConfig{
		Binary: "claude",
		Env: []string{
			"BUDDY_PLATFORM_MCP_URL=http://buddy-api:8082/mcp",
			"BUDDY_PLATFORM_MCP_TOKEN=" + secretToken,
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if configPath == "" {
		t.Fatalf("expected --mcp-config flag, got args: %v", gotArgs)
	}
	hasStrict := false
	for _, arg := range gotArgs {
		if arg == "--strict-mcp-config" {
			hasStrict = true
		}
		if strings.Contains(arg, secretToken) {
			t.Fatalf("raw token leaked in argv: %v", gotArgs)
		}
	}
	if !hasStrict {
		t.Fatalf("expected --strict-mcp-config flag with --mcp-config, got args: %v", gotArgs)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read mcp config: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal mcp config: %v", err)
	}
	if !strings.Contains(string(raw), "buddy-platform") || !strings.Contains(string(raw), "http://buddy-api:8082/mcp") {
		t.Fatalf("unexpected mcp config: %s", string(raw))
	}
	_ = d.Close()
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("expected mcp config file %s to be deleted on Close", configPath)
	}
}
