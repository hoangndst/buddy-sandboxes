package main

import (
	"bufio"
	"context"
	"encoding/json"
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
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 16*1024), 256*1024)
	for sc.Scan() {
		if ctx.Err() != nil {
			return
		}
		frame, err := drivers.ParseControlFrame(sc.Bytes())
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid control frame: %v\n", err)
			continue
		}
		switch frame.Type {
		case drivers.ControlInputResponse:
			_ = d.RespondInput(ctx, drivers.InputResponse{
				RequestID: frame.RequestID,
				Decision:  frame.Decision,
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
	}
}

func writeDriverEvents(ctx context.Context, out io.Writer, d drivers.Driver) string {
	enc := json.NewEncoder(out)
	var lastText string
	for {
		select {
		case <-ctx.Done():
			return lastText
		case ev, ok := <-d.Events():
			if !ok {
				return lastText
			}
			if ev.Type == drivers.EventMessage {
				if txt, ok := ev.Data["text"].(string); ok && txt != "" {
					lastText = txt
				}
			}
			if err := enc.Encode(ev); err != nil {
				fmt.Fprintf(os.Stderr, "encode event: %v\n", err)
			}
			if ev.Type == drivers.EventStatus {
				if phase, ok := ev.Data["phase"].(string); ok && phase == "completed" {
					return lastText
				}
			}
		}
	}
}
