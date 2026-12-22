package identity

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultNamespaceAuditRetentionDays = 90
	maxNamespaceAuditPageLimit         = 100
	defaultNamespaceAuditPageLimit     = 50
	auditReaperBatchSize               = 5000

	AuditOutcomeSucceeded = "succeeded"
	AuditOutcomeDenied    = "denied"
	AuditOutcomeFailed    = "failed"
)

var ErrInvalidAuditCursor = errors.New("invalid audit cursor")

// NamespaceAuditRecord defines an append-only namespace audit event to persist.
type NamespaceAuditRecord struct {
	Namespace        string
	OccurredAt       time.Time
	ActorUserID      string
	ActorDisplayName string
	ActorEmail       string
	ActorType        string
	RequestID        string
	SourceIP         string
	UserAgent        string
	Action           string
	Outcome          string
	StatusCode       int
	Reason           string
	ResourceType     string
	ResourceID       string
	ResourceName     string
	ChangedFields    []string
	Metadata         map[string]any
}

// NamespaceAuditEvent represents a persisted namespace audit event.
type NamespaceAuditEvent struct {
	ID               int64          `json:"-"`
	EventID          string         `json:"eventId"`
	Namespace        string         `json:"namespace"`
	OccurredAt       time.Time      `json:"occurredAt"`
	CreatedAt        time.Time      `json:"-"`
	ActorUserID      string         `json:"actorUserId,omitempty"`
	ActorDisplayName string         `json:"actorDisplayName,omitempty"`
	ActorEmail       string         `json:"actorEmail,omitempty"`
	ActorType        string         `json:"actorType"`
	RequestID        string         `json:"requestId,omitempty"`
	SourceIP         string         `json:"sourceIp,omitempty"`
	UserAgent        string         `json:"userAgent,omitempty"`
	Action           string         `json:"action"`
	Outcome          string         `json:"outcome"`
	StatusCode       int            `json:"statusCode"`
	Reason           string         `json:"reason,omitempty"`
	ResourceType     string         `json:"resourceType"`
	ResourceID       string         `json:"resourceId,omitempty"`
	ResourceName     string         `json:"resourceName,omitempty"`
	ChangedFields    []string       `json:"changedFields,omitempty"`
	Metadata         map[string]any `json:"metadata,omitempty"`
}

// NamespaceAuditFilter filters cursor-paginated namespace audit queries.
type NamespaceAuditFilter struct {
	Namespace    string
	Action       string
	ResourceType string
	ActorUserID  string
	Outcome      string
	Search       string
	IncludeTotal bool
	From         *time.Time
	To           *time.Time
	Cursor       string
	Limit        int
}

// NamespaceAuditPage holds a page of namespace audit events.
type NamespaceAuditPage struct {
	Items      []NamespaceAuditEvent
	NextCursor string
	HasMore    bool
	Total      *int
}

func escapeAuditILIKEPattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

func buildNamespaceAuditWhere(filter NamespaceAuditFilter, includeCursor bool) ([]string, []any, error) {
	ns := strings.TrimSpace(filter.Namespace)
	args := []any{ns}
	clauses := []string{"namespace = $1"}
	addArg := func(val any) string {
		args = append(args, val)
		return fmt.Sprintf("$%d", len(args))
	}

	if v := strings.TrimSpace(filter.Action); v != "" {
		clauses = append(clauses, "action = "+addArg(v))
	}
	if v := strings.TrimSpace(filter.ResourceType); v != "" {
		clauses = append(clauses, "resource_type = "+addArg(v))
	}
	if v := strings.TrimSpace(filter.ActorUserID); v != "" {
		clauses = append(clauses, "actor_user_id = "+addArg(v))
	}
	if v := strings.TrimSpace(filter.Outcome); v != "" {
		clauses = append(clauses, "outcome = "+addArg(v))
	}
	if q := strings.TrimSpace(filter.Search); q != "" {
		ph := addArg(escapeAuditILIKEPattern(q))
		clauses = append(clauses, fmt.Sprintf(
			`(action ILIKE %s ESCAPE '\' OR resource_type ILIKE %s ESCAPE '\' OR resource_id ILIKE %s ESCAPE '\' OR resource_name ILIKE %s ESCAPE '\' OR actor_display_name ILIKE %s ESCAPE '\' OR actor_email ILIKE %s ESCAPE '\' OR request_id ILIKE %s ESCAPE '\' OR reason ILIKE %s ESCAPE '\')`,
			ph, ph, ph, ph, ph, ph, ph, ph,
		))
	}
	if filter.From != nil {
		clauses = append(clauses, "created_at >= "+addArg(*filter.From))
	}
	if filter.To != nil {
		clauses = append(clauses, "created_at <= "+addArg(*filter.To))
	}
	if includeCursor && strings.TrimSpace(filter.Cursor) != "" {
		curTS, curID, err := decodeAuditCursor(filter.Cursor)
		if err != nil {
			return nil, nil, err
		}
		tsPh := addArg(curTS)
		idPh := addArg(curID)
		clauses = append(clauses, fmt.Sprintf("(created_at, id) < (%s, %s)", tsPh, idPh))
	}
	return clauses, args, nil
}

// RecordNamespaceAudit persists an append-only event in namespace_audit_events.
func (s *Store) RecordNamespaceAudit(ctx context.Context, rec NamespaceAuditRecord) error {
	ns := strings.TrimSpace(rec.Namespace)
	if ns == "" || strings.TrimSpace(rec.Action) == "" || strings.TrimSpace(rec.ResourceType) == "" {
		return nil
	}
	eventID, err := randomID()
	if err != nil {
		return fmt.Errorf("generate audit event id: %w", err)
	}
	eventID = "evt_" + eventID
	occurredAt := rec.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = s.now().UTC()
	}
	actorType := rec.ActorType
	if actorType == "" {
		actorType = "user"
	}
	outcome := rec.Outcome
	if outcome == "" {
		outcome = AuditOutcomeSucceeded
	}
	statusCode := rec.StatusCode
	if statusCode == 0 {
		statusCode = 200
	}
	changedFields := rec.ChangedFields
	if changedFields == nil {
		changedFields = []string{}
	}
	if len(changedFields) > 64 {
		changedFields = changedFields[:64]
	}
	metaBytes := []byte("{}")
	if len(rec.Metadata) > 0 {
		if encoded, marshalErr := json.Marshal(rec.Metadata); marshalErr == nil && len(encoded) <= 16384 {
			metaBytes = encoded
		}
	}
	actorID := strings.TrimSpace(rec.ActorUserID)
	_, err = s.pool.Exec(ctx, `
		INSERT INTO namespace_audit_events (
			event_id, namespace, occurred_at, created_at,
			actor_user_id, actor_display_name, actor_email, actor_type,
			request_id, source_ip, user_agent,
			action, outcome, status_code, reason,
			resource_type, resource_id, resource_name,
			changed_fields, metadata
		) VALUES (
			$1, $2, $3, $4,
			$5, $6, $7, $8,
			$9, $10, $11,
			$12, $13, $14, $15,
			$16, $17, $18,
			$19, $20::jsonb
		)`,
		eventID, ns, occurredAt, occurredAt,
		actorID, rec.ActorDisplayName, rec.ActorEmail, actorType,
		rec.RequestID, rec.SourceIP, truncateString(rec.UserAgent, 512),
		rec.Action, outcome, statusCode, truncateString(rec.Reason, 512),
		rec.ResourceType, rec.ResourceID, rec.ResourceName,
		changedFields, string(metaBytes),
	)
	if err != nil {
		return fmt.Errorf("insert namespace audit event: %w", err)
	}
	return nil
}

// ListNamespaceAuditEvents returns cursor-paginated namespace audit events.
func (s *Store) ListNamespaceAuditEvents(ctx context.Context, filter NamespaceAuditFilter) (NamespaceAuditPage, error) {
	ns := strings.TrimSpace(filter.Namespace)
	if ns == "" {
		return NamespaceAuditPage{}, fmt.Errorf("namespace is required")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultNamespaceAuditPageLimit
	}
	if limit > maxNamespaceAuditPageLimit {
		limit = maxNamespaceAuditPageLimit
	}

	clauses, args, err := buildNamespaceAuditWhere(filter, true)
	if err != nil {
		return NamespaceAuditPage{}, err
	}

	limitPh := fmt.Sprintf("$%d", len(args)+1)
	queryArgs := append(args, limit+1)
	query := fmt.Sprintf(`
		SELECT id, event_id, namespace, occurred_at, created_at,
			COALESCE(actor_user_id, ''), actor_display_name, actor_email, actor_type,
			request_id, source_ip, user_agent,
			action, outcome, status_code, reason,
			resource_type, resource_id, resource_name,
			changed_fields, metadata
		FROM namespace_audit_events
		WHERE %s
		ORDER BY created_at DESC, id DESC
		LIMIT %s`, strings.Join(clauses, " AND "), limitPh)

	rows, err := s.pool.Query(ctx, query, queryArgs...)
	if err != nil {
		return NamespaceAuditPage{}, fmt.Errorf("list namespace audit events: %w", err)
	}
	defer rows.Close()

	items := make([]NamespaceAuditEvent, 0, limit)
	for rows.Next() {
		var evt NamespaceAuditEvent
		var metaRaw []byte
		if scanErr := rows.Scan(
			&evt.ID, &evt.EventID, &evt.Namespace, &evt.OccurredAt, &evt.CreatedAt,
			&evt.ActorUserID, &evt.ActorDisplayName, &evt.ActorEmail, &evt.ActorType,
			&evt.RequestID, &evt.SourceIP, &evt.UserAgent,
			&evt.Action, &evt.Outcome, &evt.StatusCode, &evt.Reason,
			&evt.ResourceType, &evt.ResourceID, &evt.ResourceName,
			&evt.ChangedFields, &metaRaw,
		); scanErr != nil {
			return NamespaceAuditPage{}, fmt.Errorf("scan namespace audit event: %w", scanErr)
		}
		if len(metaRaw) > 0 && string(metaRaw) != "{}" {
			_ = json.Unmarshal(metaRaw, &evt.Metadata)
		}
		items = append(items, evt)
	}
	if err := rows.Err(); err != nil {
		return NamespaceAuditPage{}, fmt.Errorf("iterate namespace audit events: %w", err)
	}

	hasMore := len(items) > limit
	var nextCursor string
	if hasMore {
		items = items[:limit]
		last := items[len(items)-1]
		nextCursor = encodeAuditCursor(last.CreatedAt, last.ID)
	}
	var totalPtr *int
	if strings.TrimSpace(filter.Cursor) == "" || filter.IncludeTotal {
		countClauses, countArgs, countErr := buildNamespaceAuditWhere(filter, false)
		if countErr != nil {
			return NamespaceAuditPage{}, countErr
		}
		var total int
		countQuery := fmt.Sprintf("SELECT COUNT(*) FROM namespace_audit_events WHERE %s", strings.Join(countClauses, " AND "))
		if err := s.pool.QueryRow(ctx, countQuery, countArgs...).Scan(&total); err != nil {
			return NamespaceAuditPage{}, fmt.Errorf("count namespace audit events: %w", err)
		}
		totalPtr = &total
	}
	return NamespaceAuditPage{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    hasMore,
		Total:      totalPtr,
	}, nil
}

// PruneExpiredNamespaceAuditEvents deletes expired namespace audit rows in bounded batches.
func (s *Store) PruneExpiredNamespaceAuditEvents(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		retentionDays = DefaultNamespaceAuditRetentionDays
	}
	cutoff := s.now().UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	tag, err := s.pool.Exec(ctx, `
		WITH doomed AS (
			SELECT id FROM namespace_audit_events
			WHERE created_at < $1
			ORDER BY created_at ASC, id ASC
			LIMIT $2
		)
		DELETE FROM namespace_audit_events e
		USING doomed
		WHERE e.id = doomed.id`, cutoff, auditReaperBatchSize)
	if err != nil {
		return 0, fmt.Errorf("prune expired namespace audit events: %w", err)
	}
	return tag.RowsAffected(), nil
}

// RunNamespaceAuditReaper periodically prunes expired namespace audit events until ctx is cancelled.
func RunNamespaceAuditReaper(ctx context.Context, store *Store, retentionDays int) {
	if store == nil {
		return
	}
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pruneCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			deleted, err := store.PruneExpiredNamespaceAuditEvents(pruneCtx, retentionDays)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Error("prune namespace audit events", "error", err)
			} else if deleted > 0 {
				slog.Info("pruned expired namespace audit events", "deleted", deleted)
			}
		}
	}
}

func encodeAuditCursor(createdAt time.Time, id int64) string {
	raw := fmt.Sprintf("%d:%d", createdAt.UTC().UnixNano(), id)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeAuditCursor(cursor string) (time.Time, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if err != nil {
		return time.Time{}, 0, ErrInvalidAuditCursor
	}
	parts := strings.SplitN(string(raw), ":", 2)
	if len(parts) != 2 {
		return time.Time{}, 0, ErrInvalidAuditCursor
	}
	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, 0, ErrInvalidAuditCursor
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return time.Time{}, 0, ErrInvalidAuditCursor
	}
	return time.Unix(0, nanos).UTC(), id, nil
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
