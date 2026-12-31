package telemetry

import (
	"sync"
	"sync/atomic"
	"time"
)

const executionTimingTTL = 2 * time.Hour

type executionTimings struct {
	llmTotalMS  atomic.Int64
	toolTotalMS atomic.Int64
	createdAt   time.Time
}

var (
	execTimingMu      sync.Mutex
	execTimingEntries = make(map[string]*executionTimings)
	sandboxToExec     = make(map[string]string)
)

func sandboxKey(namespace, sandbox string) string {
	return namespace + "/" + sandbox
}

func getOrCreateTimingLocked(execID string) *executionTimings {
	entry, ok := execTimingEntries[execID]
	if ok {
		return entry
	}
	now := time.Now()
	if len(execTimingEntries) >= 1024 {
		for id, e := range execTimingEntries {
			if now.Sub(e.createdAt) > executionTimingTTL {
				delete(execTimingEntries, id)
			}
		}
	}
	entry = &executionTimings{createdAt: now}
	execTimingEntries[execID] = entry
	return entry
}

// BindSandboxExecution associates an active execution ID with a sandbox so
// LLM proxy calls that only know (namespace, sandbox) can roll up duration.
func BindSandboxExecution(namespace, sandbox, execID string) {
	if namespace == "" || sandbox == "" || execID == "" {
		return
	}
	execTimingMu.Lock()
	sandboxToExec[sandboxKey(namespace, sandbox)] = execID
	getOrCreateTimingLocked(execID)
	execTimingMu.Unlock()
}

// UnbindSandboxExecution removes the sandbox-to-execution binding only if it
// still points to execID, preventing a slow exit from clearing a newer run.
func UnbindSandboxExecution(namespace, sandbox, execID string) {
	if namespace == "" || sandbox == "" || execID == "" {
		return
	}
	key := sandboxKey(namespace, sandbox)
	execTimingMu.Lock()
	if sandboxToExec[key] == execID {
		delete(sandboxToExec, key)
	}
	execTimingMu.Unlock()
}

// RecordSandboxLLMDuration adds an LLM call duration to the execution currently
// bound to (namespace, sandbox).
func RecordSandboxLLMDuration(namespace, sandbox string, d time.Duration) {
	if d <= 0 || namespace == "" || sandbox == "" {
		return
	}
	execTimingMu.Lock()
	execID := sandboxToExec[sandboxKey(namespace, sandbox)]
	if execID == "" {
		execTimingMu.Unlock()
		return
	}
	entry := getOrCreateTimingLocked(execID)
	execTimingMu.Unlock()
	entry.llmTotalMS.Add(d.Milliseconds())
}

// RecordExecutionToolDuration adds a tool call duration to execID.
func RecordExecutionToolDuration(execID string, d time.Duration) {
	if d <= 0 || execID == "" {
		return
	}
	execTimingMu.Lock()
	entry := getOrCreateTimingLocked(execID)
	execTimingMu.Unlock()
	entry.toolTotalMS.Add(d.Milliseconds())
}

// DrainExecutionTimings returns accumulated LLM and tool totals for execID and
// deletes its tracking state so entries never leak across runs.
func DrainExecutionTimings(execID string) (llmTotalMS, toolTotalMS *int64) {
	if execID == "" {
		return nil, nil
	}
	execTimingMu.Lock()
	entry, ok := execTimingEntries[execID]
	if ok {
		delete(execTimingEntries, execID)
	}
	execTimingMu.Unlock()
	if !ok {
		return nil, nil
	}
	if v := entry.llmTotalMS.Load(); v > 0 {
		llmTotalMS = &v
	}
	if v := entry.toolTotalMS.Load(); v > 0 {
		toolTotalMS = &v
	}
	return llmTotalMS, toolTotalMS
}
