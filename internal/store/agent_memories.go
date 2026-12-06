package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	maxAgentMemoryKeyBytes     = 128
	maxAgentMemoryContentBytes = 4096
	maxAgentMemoriesPerUpsert  = 20
	defaultAgentMemoryLimit    = 50
)

// AgentMemory represents a persisted memory entry scoped to an agent and optional workspace.
type AgentMemory struct {
	ID                string    `json:"id"`
	AgentID           string    `json:"agentId"`
	WorkspaceName     string    `json:"workspaceName,omitempty"`
	Key               string    `json:"key"`
	Content           string    `json:"content"`
	SourceTaskID      string    `json:"sourceTaskId,omitempty"`
	SourceExecutionID string    `json:"sourceExecutionId,omitempty"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// AgentMemoryInput describes a memory entry to upsert.
type AgentMemoryInput struct {
	Key     string
	Content string
}

// ListAgentMemories returns persisted memories for an agent (both global and workspace-scoped when workspaceName is set).
func (p *Postgres) ListAgentMemories(ctx context.Context, agentID, workspaceName string, limit int) ([]AgentMemory, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, nil
	}
	ws := strings.TrimSpace(workspaceName)
	if limit <= 0 || limit > defaultAgentMemoryLimit {
		limit = defaultAgentMemoryLimit
	}

	var query string
	var args []any
	if ws != "" {
		query = `
			SELECT id, agent_id, workspace_name, memory_key, content,
			       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
			       created_at, updated_at
			FROM agent_memories
			WHERE agent_id = $1 AND (workspace_name = $2 OR workspace_name = '')
			ORDER BY updated_at DESC, memory_key ASC
			LIMIT $3`
		args = []any{agentID, ws, limit}
	} else {
		query = `
			SELECT id, agent_id, workspace_name, memory_key, content,
			       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
			       created_at, updated_at
			FROM agent_memories
			WHERE agent_id = $1 AND workspace_name = ''
			ORDER BY updated_at DESC, memory_key ASC
			LIMIT $2`
		args = []any{agentID, limit}
	}

	rows, err := p.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list agent memories: %w", err)
	}
	defer rows.Close()

	var out []AgentMemory
	for rows.Next() {
		var m AgentMemory
		if err := rows.Scan(
			&m.ID, &m.AgentID, &m.WorkspaceName, &m.Key, &m.Content,
			&m.SourceTaskID, &m.SourceExecutionID, &m.CreatedAt, &m.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan agent memory: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate agent memories: %w", err)
	}
	return out, nil
}

// UpsertAgentMemories validates and upserts proposed memories for an agent and optional workspace.
func (p *Postgres) UpsertAgentMemories(ctx context.Context, agentID, workspaceName, taskID, execID string, memories []AgentMemoryInput) error {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" || len(memories) == 0 {
		return nil
	}
	ws := strings.TrimSpace(workspaceName)

	count := 0
	for _, m := range memories {
		if count >= maxAgentMemoriesPerUpsert {
			break
		}
		key := strings.TrimSpace(m.Key)
		content := strings.TrimSpace(m.Content)
		if key == "" || content == "" {
			continue
		}
		if len(key) > maxAgentMemoryKeyBytes {
			key = key[:maxAgentMemoryKeyBytes]
		}
		if len(content) > maxAgentMemoryContentBytes {
			content = content[:maxAgentMemoryContentBytes]
		}

		id := newMemoryID()
		_, err := p.Pool.Exec(ctx, `
			INSERT INTO agent_memories (id, agent_id, workspace_name, memory_key, content, source_task_id, source_execution_id)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''))
			ON CONFLICT (agent_id, workspace_name, memory_key) DO UPDATE SET
				content = EXCLUDED.content,
				source_task_id = EXCLUDED.source_task_id,
				source_execution_id = EXCLUDED.source_execution_id,
				updated_at = now()`,
			id, agentID, ws, key, content, taskID, execID,
		)
		if err != nil {
			return fmt.Errorf("upsert agent memory %q: %w", key, err)
		}
		count++
	}
	return nil
}

func newMemoryID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "mem-" + hex.EncodeToString(b[:])
}
