package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/gateway"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func mapConnectorError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, connectors.ErrNotFound):
		return fmt.Errorf("%w: %s", store.ErrNotFound, err.Error())
	case errors.Is(err, connectors.ErrCredentialInUse), errors.Is(err, connectors.ErrConflict):
		return fmt.Errorf("%w: %s", store.ErrConflict, err.Error())
	case errors.Is(err, connectors.ErrInvalidInput):
		return fmt.Errorf("%w: %s", store.ErrInvalidInput, err.Error())
	default:
		return err
	}
}

type connectorStoreAdapter struct {
	store *connectors.Store
}

func newConnectorStoreAdapter(store *connectors.Store) gateway.ConnectorStore {
	if store == nil {
		return nil
	}
	return &connectorStoreAdapter{store: store}
}

func (a *connectorStoreAdapter) CreateConnectorCredential(ctx context.Context, in gateway.CreateConnectorCredentialInput) (*gateway.ConnectorCredentialRecord, error) {
	// Deliberately omit in.ID so connectors.Store owns ccred_ ID generation.
	cred, err := a.store.CreateCredential(ctx, connectors.CreateCredentialInput{
		Namespace:  in.Namespace,
		Name:       in.Name,
		AuthType:   in.AuthType,
		HeaderName: in.HeaderName,
		QueryParam: in.QueryParam,
		Username:   in.Username,
		Secret:     in.Value,
		CreatedBy:  in.ActorUserID,
	})
	if err != nil {
		return nil, mapConnectorError(err)
	}
	return toGatewayCredentialRecord(cred), nil
}

func (a *connectorStoreAdapter) ListConnectorCredentials(ctx context.Context, namespace string) ([]gateway.ConnectorCredentialRecord, error) {
	creds, err := a.store.ListCredentials(ctx, namespace)
	if err != nil {
		return nil, mapConnectorError(err)
	}
	out := make([]gateway.ConnectorCredentialRecord, 0, len(creds))
	for i := range creds {
		out = append(out, *toGatewayCredentialRecord(&creds[i]))
	}
	return out, nil
}

func (a *connectorStoreAdapter) UpdateConnectorCredential(ctx context.Context, namespace, id string, in gateway.UpdateConnectorCredentialInput) (*gateway.ConnectorCredentialRecord, error) {
	cred, err := a.store.UpdateCredential(ctx, connectors.UpdateCredentialInput{
		Namespace:  namespace,
		ID:         id,
		Name:       in.Name,
		AuthType:   in.AuthType,
		HeaderName: in.HeaderName,
		QueryParam: in.QueryParam,
		Username:   in.Username,
		Secret:     in.Value,
		UpdatedBy:  in.ActorUserID,
	})
	if err != nil {
		return nil, mapConnectorError(err)
	}
	return toGatewayCredentialRecord(cred), nil
}

func (a *connectorStoreAdapter) DeleteConnectorCredential(ctx context.Context, namespace, id string) error {
	return mapConnectorError(a.store.DeleteCredential(ctx, namespace, id))
}

func (a *connectorStoreAdapter) ResolveSecret(ctx context.Context, namespace, credentialID string) (connectors.CredentialSecret, error) {
	return a.store.ResolveSecret(ctx, namespace, credentialID)
}

func (a *connectorStoreAdapter) CreateOAuthState(ctx context.Context, in connectors.OAuthStateInput) error {
	return mapConnectorError(a.store.CreateOAuthState(ctx, in))
}

func (a *connectorStoreAdapter) ConsumeOAuthState(ctx context.Context, stateHash []byte) (*connectors.OAuthStateRecord, error) {
	return a.store.ConsumeOAuthState(ctx, stateHash)
}

func (a *connectorStoreAdapter) SaveConnectedOAuthToken(ctx context.Context, in connectors.OAuthConnectedTokenInput) error {
	return mapConnectorError(a.store.SaveConnectedOAuthToken(ctx, in))
}

func (a *connectorStoreAdapter) DisconnectOAuthToken(ctx context.Context, namespace, credentialID string) error {
	return mapConnectorError(a.store.DisconnectOAuthToken(ctx, namespace, credentialID))
}

func (a *connectorStoreAdapter) CreateConnector(ctx context.Context, in gateway.CreateConnectorInput) (*gateway.ConnectorRecord, error) {
	enabled := in.Enabled
	rps := 0
	if in.RateLimitRPS != nil {
		rps = *in.RateLimitRPS
	}
	conn, err := a.store.CreateConnector(ctx, connectors.CreateConnectorInput{
		Namespace:       in.Namespace,
		Slug:            in.Slug,
		DisplayName:     in.DisplayName,
		Description:     in.Description,
		IconKey:         in.IconKey,
		IconURL:         in.IconURL,
		UpstreamURL:     in.UpstreamURL,
		CredentialID:    in.CredentialID,
		CatalogSlug:     in.CatalogSlug,
		Enabled:         &enabled,
		Kind:            in.Kind,
		ToolLoadingMode: in.ToolLoadingMode,
		Rules:           in.Rules,
		AllowedTools:    in.AllowedTools,
		RateLimitRPS:    rps,
		CreatedBy:       in.ActorUserID,
	})
	if err != nil {
		return nil, mapConnectorError(err)
	}
	return toGatewayConnectorRecord(conn), nil
}

func (a *connectorStoreAdapter) ListConnectors(ctx context.Context, namespace string) ([]gateway.ConnectorRecord, error) {
	conns, err := a.store.ListConnectors(ctx, namespace)
	if err != nil {
		return nil, mapConnectorError(err)
	}
	out := make([]gateway.ConnectorRecord, 0, len(conns))
	for i := range conns {
		out = append(out, *toGatewayConnectorRecord(&conns[i]))
	}
	return out, nil
}

func (a *connectorStoreAdapter) GetConnectorBySlug(ctx context.Context, namespace, slug string) (*gateway.ConnectorRecord, error) {
	conn, err := a.store.GetConnector(ctx, namespace, slug)
	if err != nil {
		return nil, mapConnectorError(err)
	}
	return toGatewayConnectorRecord(conn), nil
}

func (a *connectorStoreAdapter) UpdateConnector(ctx context.Context, namespace, slug string, in gateway.UpdateConnectorInput) (*gateway.ConnectorRecord, error) {
	conn, err := a.store.UpdateConnector(ctx, connectors.UpdateConnectorInput{
		Namespace:       namespace,
		Slug:            slug,
		DisplayName:     in.DisplayName,
		Description:     in.Description,
		IconKey:         in.IconKey,
		IconURL:         in.IconURL,
		UpstreamURL:     in.UpstreamURL,
		CredentialID:    in.CredentialID,
		Enabled:         in.Enabled,
		Kind:            in.Kind,
		ToolLoadingMode: in.ToolLoadingMode,
		Rules:           in.Rules,
		AllowedTools:    in.AllowedTools,
		RateLimitRPS:    in.RateLimitRPS,
		UpdatedBy:       in.ActorUserID,
	})
	if err != nil {
		return nil, mapConnectorError(err)
	}
	return toGatewayConnectorRecord(conn), nil
}

func (a *connectorStoreAdapter) DeleteConnector(ctx context.Context, namespace, slug string) error {
	return mapConnectorError(a.store.DeleteConnector(ctx, namespace, slug))
}

func (a *connectorStoreAdapter) ReplaceDiscoveredTools(ctx context.Context, namespace, connectorID string, tools []connectors.DiscoveredTool) error {
	return mapConnectorError(a.store.ReplaceDiscoveredTools(ctx, namespace, connectorID, tools))
}

func (a *connectorStoreAdapter) CreateConnectorBinding(ctx context.Context, in gateway.CreateConnectorBindingInput) (*gateway.ConnectorBindingRecord, error) {
	connectorID := strings.TrimSpace(in.ConnectorID)
	connectorSlug := strings.TrimSpace(in.ConnectorSlug)
	if connectorID == "" && connectorSlug != "" {
		conn, err := a.store.GetConnector(ctx, in.Namespace, connectorSlug)
		if err != nil {
			return nil, mapConnectorError(err)
		}
		connectorID = conn.ID
		connectorSlug = conn.Slug
	} else if connectorID != "" && connectorSlug == "" {
		if conn, err := a.store.GetConnectorByID(ctx, in.Namespace, connectorID); err == nil {
			connectorSlug = conn.Slug
		}
	}
	b, err := a.store.CreateBinding(ctx, connectors.CreateBindingInput{
		Namespace:    in.Namespace,
		ConnectorID:  connectorID,
		TargetType:   in.TargetType,
		TargetID:     in.TargetID,
		Rules:        in.Rules,
		AllowedTools: in.AllowedTools,
		CreatedBy:    in.ActorUserID,
	})
	if err != nil {
		return nil, mapConnectorError(err)
	}
	return &gateway.ConnectorBindingRecord{
		ID:            b.ID,
		Namespace:     b.Namespace,
		ConnectorID:   b.ConnectorID,
		ConnectorSlug: connectorSlug,
		TargetType:    b.TargetType,
		TargetID:      b.TargetID,
		Rules:         b.Rules,
		AllowedTools:  b.AllowedTools,
		CreatedBy:     b.CreatedBy,
		CreatedAt:     b.CreatedAt,
	}, nil
}

func (a *connectorStoreAdapter) ListConnectorBindings(ctx context.Context, namespace string, filter gateway.ConnectorBindingFilter) ([]gateway.ConnectorBindingRecord, error) {
	bindings, err := a.store.ListBindings(ctx, namespace, filter.TargetType, filter.TargetID)
	if err != nil {
		return nil, mapConnectorError(err)
	}
	slugByID := make(map[string]string)
	if conns, err := a.store.ListConnectors(ctx, namespace); err == nil {
		for _, c := range conns {
			slugByID[c.ID] = c.Slug
		}
	}
	out := make([]gateway.ConnectorBindingRecord, 0, len(bindings))
	for _, b := range bindings {
		out = append(out, gateway.ConnectorBindingRecord{
			ID:            b.ID,
			Namespace:     b.Namespace,
			ConnectorID:   b.ConnectorID,
			ConnectorSlug: slugByID[b.ConnectorID],
			TargetType:    b.TargetType,
			TargetID:      b.TargetID,
			Rules:         b.Rules,
			AllowedTools:  b.AllowedTools,
			CreatedBy:     b.CreatedBy,
			CreatedAt:     b.CreatedAt,
		})
	}
	return out, nil
}

func (a *connectorStoreAdapter) DeleteConnectorBinding(ctx context.Context, namespace, id string) error {
	return mapConnectorError(a.store.DeleteBinding(ctx, namespace, id))
}

func (a *connectorStoreAdapter) ListConnectorAuditEvents(ctx context.Context, namespace string, filter gateway.ConnectorAuditFilter) ([]gateway.ConnectorAuditEventRecord, string, error) {
	page, err := a.store.ListAuditEvents(ctx, connectors.AuditEventFilter{
		Namespace: namespace,
		Slug:      filter.Slug,
		TaskID:    filter.TaskID,
		Decision:  filter.Decision,
		Limit:     filter.Limit,
		Cursor:    filter.Cursor,
	})
	if err != nil {
		return nil, "", mapConnectorError(err)
	}
	out := make([]gateway.ConnectorAuditEventRecord, 0, len(page.Events))
	for _, ev := range page.Events {
		out = append(out, gateway.ConnectorAuditEventRecord{
			ID:            strconv.FormatInt(ev.ID, 10),
			Namespace:     ev.Namespace,
			ConnectorSlug: ev.ConnectorSlug,
			TaskID:        ev.TaskID,
			ExecutionID:   ev.ExecutionID,
			Method:        ev.Method,
			Path:          ev.Path,
			Decision:      ev.Decision,
			StatusCode:    ev.StatusCode,
			Reason:        ev.Reason,
			CreatedAt:     ev.CreatedAt,
		})
	}
	return out, page.NextCursor, nil
}

func (a *connectorStoreAdapter) ListToolApprovalsPageForAgent(ctx context.Context, namespace, status, agentID, userID string, includeAll bool, cursor string, limit int) ([]connectors.ToolApproval, string, error) {
	return a.store.ListToolApprovalsPageForAgent(ctx, namespace, status, agentID, userID, includeAll, cursor, limit)
}

func (a *connectorStoreAdapter) ListToolApprovalsPage(ctx context.Context, namespace, status, userID string, includeAll bool, cursor string, limit int) ([]connectors.ToolApproval, string, error) {
	return a.store.ListToolApprovalsPage(ctx, namespace, status, userID, includeAll, cursor, limit)
}

func (a *connectorStoreAdapter) ListToolApprovals(ctx context.Context, namespace, status, userID string, includeAll bool, limit int) ([]connectors.ToolApproval, error) {
	return a.store.ListToolApprovals(ctx, namespace, status, userID, includeAll, limit)
}

func (a *connectorStoreAdapter) GetToolApproval(ctx context.Context, namespace, id string) (connectors.ToolApproval, error) {
	return a.store.GetToolApproval(ctx, namespace, id)
}

func (a *connectorStoreAdapter) GetToolApprovalTaskOwner(ctx context.Context, namespace, id string) (string, error) {
	return a.store.GetToolApprovalTaskOwner(ctx, namespace, id)
}

func (a *connectorStoreAdapter) ResolveToolApproval(ctx context.Context, namespace, id, newStatus, decisionBy, decisionReason string) (connectors.ToolApproval, error) {
	return a.store.ResolveToolApproval(ctx, namespace, id, newStatus, decisionBy, decisionReason)
}

func (a *connectorStoreAdapter) ResolveToolApprovalWithGrant(ctx context.Context, namespace, id, decision, grantScope, decisionBy, decisionReason string) (connectors.ToolApproval, *connectors.ToolGrant, error) {
	return a.store.ResolveToolApprovalWithGrant(ctx, namespace, id, decision, grantScope, decisionBy, decisionReason)
}

func (a *connectorStoreAdapter) ReissueExpiredToolApproval(ctx context.Context, namespace, id string, newExpiresAt time.Time) (connectors.ToolApproval, error) {
	return a.store.ReissueExpiredToolApproval(ctx, namespace, id, newExpiresAt)
}

func (a *connectorStoreAdapter) ListToolGrantsForAgent(ctx context.Context, namespace, agentID string, includeRevoked bool, limit int) ([]connectors.ToolGrant, error) {
	return a.store.ListToolGrantsForAgent(ctx, namespace, agentID, includeRevoked, limit)
}

func (a *connectorStoreAdapter) ListToolGrants(ctx context.Context, namespace string, includeRevoked bool, limit int) ([]connectors.ToolGrant, error) {
	return a.store.ListToolGrants(ctx, namespace, includeRevoked, limit)
}

func (a *connectorStoreAdapter) RevokeToolGrant(ctx context.Context, namespace, id, revokedBy string) error {
	return a.store.RevokeToolGrant(ctx, namespace, id, revokedBy)
}

func (a *connectorStoreAdapter) ListApprovalEventsAfter(ctx context.Context, namespace string, afterID int64, limit int) ([]connectors.ApprovalOutboxEvent, error) {
	return a.store.ListApprovalEventsAfter(ctx, namespace, afterID, limit)
}

func (a *connectorStoreAdapter) LatestApprovalEventID(ctx context.Context, namespace string) (int64, error) {
	return a.store.LatestApprovalEventID(ctx, namespace)
}

func (a *connectorStoreAdapter) ExpireStaleToolApprovals(ctx context.Context) (int, error) {
	return a.store.ExpireStaleToolApprovals(ctx)
}

func (a *connectorStoreAdapter) ClaimApprovalExecution(ctx context.Context, namespace, id string) (connectors.ToolApproval, error) {
	return a.store.ClaimApprovalExecution(ctx, namespace, id)
}

func (a *connectorStoreAdapter) FinishApprovalExecution(ctx context.Context, id, state string, summary json.RawMessage) error {
	return a.store.FinishApprovalExecution(ctx, id, state, summary)
}

func (a *connectorStoreAdapter) WriteAuditEvent(ctx context.Context, event connectors.AuditEvent) error {
	return a.store.WriteAuditEvent(ctx, event)
}

func toGatewayCredentialRecord(c *connectors.Credential) *gateway.ConnectorCredentialRecord {
	if c == nil {
		return nil
	}
	return &gateway.ConnectorCredentialRecord{
		ID:             c.ID,
		Namespace:      c.Namespace,
		Name:           c.Name,
		AuthType:       c.AuthType,
		HeaderName:     c.HeaderName,
		QueryParam:     c.QueryParam,
		Username:       c.Username,
		KeyVersion:     c.KeyVersion,
		OAuthStatus:    c.OAuthStatus,
		OAuthExpiresAt: c.OAuthExpiresAt,
		OAuthScope:     c.OAuthScope,
		LastUsedAt:     c.LastUsedAt,
		CreatedBy:      c.CreatedBy,
		UpdatedBy:      c.UpdatedBy,
		CreatedAt:      c.CreatedAt,
		UpdatedAt:      c.UpdatedAt,
	}
}

func toGatewayConnectorRecord(c *connectors.Connector) *gateway.ConnectorRecord {
	if c == nil {
		return nil
	}
	var rateLimitRPS *int
	if c.RateLimitRPS > 0 {
		v := c.RateLimitRPS
		rateLimitRPS = &v
	}
	return &gateway.ConnectorRecord{
		ID:                c.ID,
		Namespace:         c.Namespace,
		Slug:              c.Slug,
		DisplayName:       c.DisplayName,
		Description:       c.Description,
		IconKey:           c.IconKey,
		IconURL:           c.IconURL,
		UpstreamURL:       c.UpstreamURL,
		CredentialID:      c.CredentialID,
		CatalogSlug:       c.CatalogSlug,
		Kind:              c.Kind,
		ToolLoadingMode:   c.ToolLoadingMode,
		ToolsCount:        c.ToolsCount,
		ToolsDiscoveredAt: c.ToolsDiscoveredAt,
		Rules:             c.Rules,
		AllowedTools:      c.AllowedTools,
		Enabled:           c.Enabled,
		RateLimitRPS:      rateLimitRPS,
		CreatedBy:         c.CreatedBy,
		UpdatedBy:         c.UpdatedBy,
		CreatedAt:         c.CreatedAt,
		UpdatedAt:         c.UpdatedAt,
	}
}
