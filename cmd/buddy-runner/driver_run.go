package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers/acp"
	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers/claude"
	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers/codex"
	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers/shell"
)

func selectDriverForHarness(harnessID string) (drivers.Driver, string) {
	switch strings.ToLower(strings.TrimSpace(harnessID)) {
	case "claude", "claude-code":
		return claude.New(nil), "/usr/local/bin/claude"
	case "codex":
		return codex.New(nil), "/usr/local/bin/codex"
	case "opencode":
		return acp.New(nil), "/usr/local/bin/opencode"
	case "hermes":
		return acp.New(nil), "/usr/local/bin/hermes"
	case "antigravity", "agy":
		return acp.New(nil), "/usr/local/bin/agy"
	default:
		return shell.New(nil), "/bin/sh"
	}
}

func runControlLoop(ctx context.Context, r io.Reader, d drivers.Driver) {
	if r == nil {
		return
	}
	_ = drivers.ForEachLine(r, func(line []byte) {
		if ctx.Err() != nil {
			return
		}
		frame, err := drivers.ParseControlFrame(line)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid control frame: %v\n", err)
			return
		}
		switch frame.Type {
		case drivers.ControlInputResponse:
			_ = d.RespondInput(ctx, drivers.InputResponse{
				RequestID: frame.RequestID,
				Decision:  frame.Decision,
				OptionID:  frame.OptionID,
				Answers:   frame.Answers,
				Message:   frame.Message,
			})
		case drivers.ControlSteer:
			if strings.TrimSpace(frame.Message) != "" {
				_ = d.SendPrompt(ctx, frame.Message)
			}
		case drivers.ControlCancel:
			_ = d.Cancel(ctx)
		}
	})
}

func extractEventMessageText(data map[string]any) (text string, isFinal, isBlock bool) {
	if txt, ok := data["text"].(string); ok && txt != "" {
		final, _ := data["final"].(bool)
		_, isDelta := data["delta"]
		return txt, final, !final && !isDelta
	}
	if content, ok := data["content"].(map[string]any); ok {
		if typ, _ := content["type"].(string); typ == "" || typ == "text" {
			if txt, ok := content["text"].(string); ok && txt != "" {
				return txt, false, false
			}
		}
	}
	return "", false, false
}

func writeDriverEvents(ctx context.Context, out io.Writer, d drivers.Driver) (string, bool, error) {
	enc := json.NewEncoder(out)
	var finalText string
	var chunks strings.Builder
	var lastErr string
	result := func() string {
		if finalText != "" {
			return finalText
		}
		return chunks.String()
	}
	for {
		select {
		case <-ctx.Done():
			return result(), false, ctx.Err()
		case ev, ok := <-d.Events():
			if !ok {
				return result(), false, nil
			}
			if ev.Type == drivers.EventError {
				if msg, ok := ev.Data["message"].(string); ok && msg != "" {
					lastErr = msg
				}
			}
			if ev.Type == drivers.EventMessage {
				if txt, isFinal, isBlock := extractEventMessageText(ev.Data); txt != "" {
					if isFinal {
						finalText = txt
					} else {
						if isBlock && chunks.Len() > 0 {
							chunks.WriteString("\n\n")
						}
						chunks.WriteString(txt)
					}
				}
			}
			if err := enc.Encode(ev); err != nil {
				fmt.Fprintf(os.Stderr, "encode event: %v\n", err)
			}
			if ev.Type == drivers.EventStatus {
				phase, _ := ev.Data["phase"].(string)
				switch phase {
				case "completed":
					return result(), true, nil
				case statusFailed:
					errMsg, _ := ev.Data["error"].(string)
					if errMsg == "" {
						errMsg = lastErr
					}
					if errMsg == "" {
						errMsg = "harness turn failed"
					}
					return result(), false, errors.New(errMsg)
				}
			}
		}
	}
}
