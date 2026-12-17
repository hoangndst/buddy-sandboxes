package adapters

import (
	"bytes"
	"strings"
	"testing"
)

func TestHarnessRecords(t *testing.T) {
	for harness, line := range map[string]string{
		"codex":       `{"type":"item.completed","item":{"id":"a","type":"agent_message","text":"answer"}}`,
		"opencode":    `{"type":"text","part":{"text":"answer"}}`,
		"claude-code": `{"type":"assistant","message":{"content":[{"type":"text","text":"answer"}]}}`,
		"hermes":      "answer",
	} {
		t.Run(harness, func(t *testing.T) {
			var output, response bytes.Buffer
			s := Stream{Harness: harness, Out: &output, Response: &response, Nonce: "n"}
			for _, b := range []byte(line) {
				_, _ = s.Write([]byte{b})
			}
			s.Flush()
			if response.String() != "answer\n" || !strings.HasPrefix(output.String(), "::buddy-event:n:: ") || !strings.Contains(output.String(), `"type":"message"`) {
				t.Fatalf("%q %q", output.String(), response.String())
			}
		})
	}
}
