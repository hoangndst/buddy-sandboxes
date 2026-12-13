package identity

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

const (
	NamespaceRoleOwner  = "owner"
	NamespaceRoleAdmin  = "admin"
	NamespaceRoleMember = "member"

	DefaultInvitationTTL     = 72 * time.Hour
	MaxNamespaceDisplayName  = 64
	invitationIDPrefix       = "inv_"
	invitationTokenByteCount = 32
)

var (
	ErrMembershipNotFound          = errors.New("namespace membership not found")
	ErrForbiddenNamespaceAction    = errors.New("forbidden namespace action")
	ErrInvitationNotFound          = errors.New("invitation is invalid or has expired")
	ErrInvitationEmailMismatch     = errors.New("invitation email does not match authenticated user")
	ErrAlreadyMember               = errors.New("user is already a member of this namespace")
	ErrCannotRemoveOwner           = errors.New("cannot remove namespace owner")
	ErrInvalidNamespaceDisplayName = errors.New("invalid namespace display name")
	ErrInvalidNamespaceRole        = errors.New("invalid namespace role")
)

type NamespaceMembership struct {
	Namespace string    `json:"namespace"`
	UserID    string    `json:"userId"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}

type NamespaceSummary struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
	Role        string `json:"role"`
	IsDefault   bool   `json:"isDefault"`
	MemberCount int    `json:"memberCount,omitempty"`
	IsShared    bool   `json:"isShared,omitempty"`
}

type NamespaceMember struct {
	UserID      string    `json:"userId"`
	Email       string    `json:"email"`
	DisplayName string    `json:"displayName,omitempty"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"createdAt"`
}

type NamespaceInvitation struct {
	ID           string     `json:"id"`
	Namespace    string     `json:"namespace"`
	InvitedEmail string     `json:"invitedEmail"`
	Role         string     `json:"role"`
	InvitedBy    string     `json:"invitedBy,omitempty"`
	ExpiresAt    time.Time  `json:"expiresAt"`
	AcceptedBy   string     `json:"acceptedBy,omitempty"`
	AcceptedAt   *time.Time `json:"acceptedAt,omitempty"`
	RevokedAt    *time.Time `json:"revokedAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
}

type NamespaceInvitationPreview struct {
	Namespace            string    `json:"namespace"`
	NamespaceDisplayName string    `json:"namespaceDisplayName,omitempty"`
	InvitedEmail         string    `json:"invitedEmail"`
	Role                 string    `json:"role"`
	ExpiresAt            time.Time `json:"expiresAt"`
}

func IsValidNamespaceRole(role string) bool {
	switch role {
	case NamespaceRoleOwner, NamespaceRoleAdmin, NamespaceRoleMember:
		return true
	default:
		return false
	}
}

func IsValidInvitationRole(role string) bool {
	return role == NamespaceRoleAdmin || role == NamespaceRoleMember
}

func CanManageNamespaceResources(role string) bool {
	return role == NamespaceRoleOwner || role == NamespaceRoleAdmin
}

func CanInviteNamespaceRole(actorRole, targetRole string) bool {
	if !IsValidInvitationRole(targetRole) {
		return false
	}
	switch actorRole {
	case NamespaceRoleOwner:
		return true
	case NamespaceRoleAdmin:
		return targetRole == NamespaceRoleMember
	default:
		return false
	}
}

func CanRemoveNamespaceMember(actorRole, targetRole string, self bool) bool {
	if targetRole == NamespaceRoleOwner {
		return false
	}
	if self {
		return IsValidNamespaceRole(targetRole)
	}
	switch actorRole {
	case NamespaceRoleOwner:
		return targetRole == NamespaceRoleAdmin || targetRole == NamespaceRoleMember
	case NamespaceRoleAdmin:
		return targetRole == NamespaceRoleMember
	default:
		return false
	}
}

func normalizeNamespaceDisplayName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > MaxNamespaceDisplayName {
		return "", ErrInvalidNamespaceDisplayName
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return "", ErrInvalidNamespaceDisplayName
		}
	}
	return trimmed, nil
}

func newInvitationToken() (string, []byte, error) {
	raw := make([]byte, invitationTokenByteCount)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate invitation token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, hashToken(token), nil
}

func newInvitationID() (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate invitation id: %w", err)
	}
	return invitationIDPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

func (s *Store) GetNamespaceMembership(ctx context.Context, namespace, userID string) (NamespaceMembership, error) {
	var membership NamespaceMembership
	err := s.pool.QueryRow(ctx, `SELECT namespace, user_id, role, created_at
		FROM tenant_memberships WHERE namespace = $1 AND user_id = $2`,
		strings.TrimSpace(namespace), strings.TrimSpace(userID)).
		Scan(&membership.Namespace, &membership.UserID, &membership.Role, &membership.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceMembership{}, ErrMembershipNotFound
	}
	if err != nil {
		return NamespaceMembership{}, fmt.Errorf("get namespace membership: %w", err)
	}
	return membership, nil
}

// ResolveActiveNamespaceMembership returns the user's membership only if the namespace is ready and un-expired.
func (s *Store) ResolveActiveNamespaceMembership(ctx context.Context, namespace, userID string) (NamespaceMembership, error) {
	var membership NamespaceMembership
	err := s.pool.QueryRow(ctx, `SELECT m.namespace, m.user_id, m.role, m.created_at
		FROM tenant_memberships m
		JOIN namespace_registry n ON n.name = m.namespace
		WHERE m.namespace = $1 AND m.user_id = $2
		  AND n.ready = true
		  AND (n.verified_until IS NULL OR n.verified_until > $3)`,
		strings.TrimSpace(namespace), strings.TrimSpace(userID), s.now()).
		Scan(&membership.Namespace, &membership.UserID, &membership.Role, &membership.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceMembership{}, ErrMembershipNotFound
	}
	if err != nil {
		return NamespaceMembership{}, fmt.Errorf("resolve active namespace membership: %w", err)
	}
	return membership, nil
}

func (s *Store) ListUserNamespaces(ctx context.Context, userID string) ([]NamespaceSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.namespace, COALESCE(nr.display_name, ''), m.role, (COALESCE(u.namespace, '') = m.namespace) AS is_default,
			(SELECT COUNT(*) FROM tenant_memberships m2 WHERE m2.namespace = m.namespace) AS member_count
		FROM tenant_memberships m
		JOIN namespace_registry nr ON nr.name = m.namespace
		JOIN users u ON u.id = m.user_id
		WHERE m.user_id = $1
		ORDER BY is_default DESC, m.created_at ASC, m.namespace ASC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list user namespaces: %w", err)
	}
	defer rows.Close()
	items := make([]NamespaceSummary, 0)
	for rows.Next() {
		var item NamespaceSummary
		if err := rows.Scan(&item.Name, &item.DisplayName, &item.Role, &item.IsDefault, &item.MemberCount); err != nil {
			return nil, fmt.Errorf("scan user namespace: %w", err)
		}
		item.IsShared = item.MemberCount > 1
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read user namespaces: %w", err)
	}
	return items, nil
}

func (s *Store) UpdateNamespaceDisplayName(ctx context.Context, namespace, displayName, actorID string) (NamespaceSummary, error) {
	normalized, err := normalizeNamespaceDisplayName(displayName)
	if err != nil {
		return NamespaceSummary{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return NamespaceSummary{}, fmt.Errorf("begin namespace update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var membershipRole string
	var isDefault bool
	err = tx.QueryRow(ctx, `SELECT m.role, (COALESCE(u.namespace, '') = m.namespace)
		FROM tenant_memberships m
		JOIN users u ON u.id = m.user_id
		WHERE m.namespace = $1 AND m.user_id = $2`, namespace, actorID).
		Scan(&membershipRole, &isDefault)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceSummary{}, ErrMembershipNotFound
	}
	if err != nil {
		return NamespaceSummary{}, fmt.Errorf("check namespace membership: %w", err)
	}
	if !CanManageNamespaceResources(membershipRole) {
		return NamespaceSummary{}, ErrForbiddenNamespaceAction
	}

	var updatedDisplay string
	err = tx.QueryRow(ctx, `UPDATE namespace_registry
		SET display_name = NULLIF($2, '')
		WHERE name = $1
		RETURNING COALESCE(display_name, '')`, namespace, normalized).Scan(&updatedDisplay)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceSummary{}, ErrMembershipNotFound
	}
	if err != nil {
		return NamespaceSummary{}, fmt.Errorf("update namespace display name: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES($1, 'namespace.update_display_name', $2, true)`, actorID, namespace); err != nil {
		return NamespaceSummary{}, fmt.Errorf("audit namespace update: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return NamespaceSummary{}, fmt.Errorf("commit namespace update: %w", err)
	}
	return NamespaceSummary{
		Name:        namespace,
		DisplayName: updatedDisplay,
		Role:        membershipRole,
		IsDefault:   isDefault,
	}, nil
}

func (s *Store) ListNamespaceMembers(ctx context.Context, namespace string) ([]NamespaceMember, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.user_id, u.email, u.display_name, m.role, m.created_at
		FROM tenant_memberships m
		JOIN users u ON u.id = m.user_id
		WHERE m.namespace = $1
		ORDER BY CASE m.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END, m.created_at ASC, m.user_id ASC`,
		namespace)
	if err != nil {
		return nil, fmt.Errorf("list namespace members: %w", err)
	}
	defer rows.Close()
	members := make([]NamespaceMember, 0)
	for rows.Next() {
		var member NamespaceMember
		if err := rows.Scan(&member.UserID, &member.Email, &member.DisplayName, &member.Role, &member.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan namespace member: %w", err)
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read namespace members: %w", err)
	}
	return members, nil
}

func (s *Store) UpdateNamespaceMemberRole(ctx context.Context, namespace, targetUserID, nextRole, actorID string) (NamespaceMember, error) {
	if !IsValidNamespaceRole(nextRole) {
		return NamespaceMember{}, ErrInvalidNamespaceRole
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return NamespaceMember{}, fmt.Errorf("begin role update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var deleting bool
	err = tx.QueryRow(ctx, `SELECT (deleting_at IS NOT NULL) FROM namespace_registry WHERE name = $1 FOR UPDATE`, namespace).Scan(&deleting)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceMember{}, ErrMembershipNotFound
	}
	if err != nil {
		return NamespaceMember{}, fmt.Errorf("lock namespace for role update: %w", err)
	}
	if deleting {
		return NamespaceMember{}, fmt.Errorf("%w: namespace %q is being deleted", ErrNamespaceConflict, namespace)
	}

	var actorRole string
	err = tx.QueryRow(ctx, `SELECT role FROM tenant_memberships WHERE namespace = $1 AND user_id = $2 FOR UPDATE`, namespace, actorID).
		Scan(&actorRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceMember{}, ErrMembershipNotFound
	}
	if err != nil {
		return NamespaceMember{}, fmt.Errorf("read actor membership: %w", err)
	}
	if actorRole != NamespaceRoleOwner {
		return NamespaceMember{}, ErrForbiddenNamespaceAction
	}

	var targetRole string
	err = tx.QueryRow(ctx, `SELECT role FROM tenant_memberships WHERE namespace = $1 AND user_id = $2 FOR UPDATE`, namespace, targetUserID).
		Scan(&targetRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceMember{}, ErrMembershipNotFound
	}
	if err != nil {
		return NamespaceMember{}, fmt.Errorf("read target membership: %w", err)
	}

	if targetUserID == actorID && nextRole != NamespaceRoleOwner {
		return NamespaceMember{}, ErrForbiddenNamespaceAction
	}

	if nextRole == NamespaceRoleOwner && targetUserID != actorID {
		var targetDeleting bool
		if err := tx.QueryRow(ctx, `SELECT (deleting_at IS NOT NULL) FROM users WHERE id = $1 FOR SHARE`, targetUserID).Scan(&targetDeleting); err != nil {
			return NamespaceMember{}, fmt.Errorf("check target user deletion state: %w", err)
		}
		if targetDeleting {
			return NamespaceMember{}, fmt.Errorf("%w: target user is being deleted", ErrNamespaceConflict)
		}
		if _, err := tx.Exec(ctx, `UPDATE tenant_memberships SET role = $3 WHERE namespace = $1 AND user_id = $2`,
			namespace, actorID, NamespaceRoleAdmin); err != nil {
			return NamespaceMember{}, fmt.Errorf("demote previous owner: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE tenant_memberships SET role = $3 WHERE namespace = $1 AND user_id = $2`,
		namespace, targetUserID, nextRole); err != nil {
		return NamespaceMember{}, fmt.Errorf("update member role: %w", err)
	}

	var updated NamespaceMember
	err = tx.QueryRow(ctx, `SELECT m.user_id, u.email, u.display_name, m.role, m.created_at
		FROM tenant_memberships m
		JOIN users u ON u.id = m.user_id
		WHERE m.namespace = $1 AND m.user_id = $2`, namespace, targetUserID).
		Scan(&updated.UserID, &updated.Email, &updated.DisplayName, &updated.Role, &updated.CreatedAt)
	if err != nil {
		return NamespaceMember{}, fmt.Errorf("read updated member: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES($1, 'namespace.member.update_role', $2, true)`, actorID, namespace+":"+targetUserID+":"+nextRole); err != nil {
		return NamespaceMember{}, fmt.Errorf("audit member role update: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return NamespaceMember{}, fmt.Errorf("commit member role update: %w", err)
	}
	return updated, nil
}

func (s *Store) RemoveNamespaceMember(ctx context.Context, namespace, targetUserID, actorID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin member removal: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var actorRole string
	err = tx.QueryRow(ctx, `SELECT role FROM tenant_memberships WHERE namespace = $1 AND user_id = $2`, namespace, actorID).
		Scan(&actorRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMembershipNotFound
	}
	if err != nil {
		return fmt.Errorf("read actor membership: %w", err)
	}

	var targetRole string
	err = tx.QueryRow(ctx, `SELECT role FROM tenant_memberships WHERE namespace = $1 AND user_id = $2 FOR UPDATE`, namespace, targetUserID).
		Scan(&targetRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMembershipNotFound
	}
	if err != nil {
		return fmt.Errorf("read target membership: %w", err)
	}
	if targetRole == NamespaceRoleOwner {
		return ErrCannotRemoveOwner
	}
	if !CanRemoveNamespaceMember(actorRole, targetRole, targetUserID == actorID) {
		return ErrForbiddenNamespaceAction
	}

	if _, err := tx.Exec(ctx, `DELETE FROM tenant_memberships WHERE namespace = $1 AND user_id = $2`, namespace, targetUserID); err != nil {
		return fmt.Errorf("remove namespace member: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES($1, 'namespace.member.remove', $2, true)`, actorID, namespace+":"+targetUserID); err != nil {
		return fmt.Errorf("audit member removal: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit member removal: %w", err)
	}
	return nil
}

func (s *Store) CreateNamespaceInvitation(
	ctx context.Context,
	namespace, invitedEmail, role, invitedBy string,
	ttl time.Duration,
) (NamespaceInvitation, string, error) {
	normalizedEmail, err := NormalizeAndValidateEmail(invitedEmail)
	if err != nil {
		return NamespaceInvitation{}, "", err
	}
	if !IsValidInvitationRole(role) {
		return NamespaceInvitation{}, "", ErrInvalidNamespaceRole
	}
	if ttl <= 0 {
		ttl = DefaultInvitationTTL
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return NamespaceInvitation{}, "", fmt.Errorf("begin create invitation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var actorRole string
	err = tx.QueryRow(ctx, `SELECT role FROM tenant_memberships WHERE namespace = $1 AND user_id = $2`, namespace, invitedBy).
		Scan(&actorRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceInvitation{}, "", ErrMembershipNotFound
	}
	if err != nil {
		return NamespaceInvitation{}, "", fmt.Errorf("read inviter membership: %w", err)
	}
	if !CanInviteNamespaceRole(actorRole, role) {
		return NamespaceInvitation{}, "", ErrForbiddenNamespaceAction
	}

	var alreadyMember bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM tenant_memberships m
		JOIN users u ON u.id = m.user_id
		WHERE m.namespace = $1 AND lower(u.email) = lower($2)
	)`, namespace, normalizedEmail).Scan(&alreadyMember); err != nil {
		return NamespaceInvitation{}, "", fmt.Errorf("check existing member: %w", err)
	}
	if alreadyMember {
		return NamespaceInvitation{}, "", ErrAlreadyMember
	}

	now := s.now()
	if _, err := tx.Exec(ctx, `UPDATE namespace_invitations
		SET revoked_at = $3
		WHERE namespace = $1 AND lower(invited_email) = lower($2) AND accepted_at IS NULL AND revoked_at IS NULL`,
		namespace, normalizedEmail, now); err != nil {
		return NamespaceInvitation{}, "", fmt.Errorf("supersede pending invitation: %w", err)
	}

	id, err := newInvitationID()
	if err != nil {
		return NamespaceInvitation{}, "", err
	}
	rawToken, tokenHash, err := newInvitationToken()
	if err != nil {
		return NamespaceInvitation{}, "", err
	}
	expiresAt := now.Add(ttl)

	var inv NamespaceInvitation
	err = tx.QueryRow(ctx, `INSERT INTO namespace_invitations(id, namespace, invited_email, token_hash, role, invited_by, expires_at, created_at)
		VALUES($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, namespace, invited_email, role, COALESCE(invited_by, ''), expires_at, created_at`,
		id, namespace, normalizedEmail, tokenHash, role, invitedBy, expiresAt, now).
		Scan(&inv.ID, &inv.Namespace, &inv.InvitedEmail, &inv.Role, &inv.InvitedBy, &inv.ExpiresAt, &inv.CreatedAt)
	if err != nil {
		return NamespaceInvitation{}, "", fmt.Errorf("create invitation: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES($1, 'namespace.invitation.create', $2, true)`, invitedBy, namespace+":"+inv.ID); err != nil {
		return NamespaceInvitation{}, "", fmt.Errorf("audit create invitation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return NamespaceInvitation{}, "", fmt.Errorf("commit create invitation: %w", err)
	}
	return inv, rawToken, nil
}

func (s *Store) ListNamespaceInvitations(ctx context.Context, namespace string) ([]NamespaceInvitation, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, namespace, invited_email, role, COALESCE(invited_by, ''), expires_at, COALESCE(accepted_by, ''), accepted_at, revoked_at, created_at
		FROM namespace_invitations
		WHERE namespace = $1
		ORDER BY created_at DESC, id DESC`, namespace)
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}
	defer rows.Close()
	items := make([]NamespaceInvitation, 0)
	for rows.Next() {
		var inv NamespaceInvitation
		if err := rows.Scan(&inv.ID, &inv.Namespace, &inv.InvitedEmail, &inv.Role, &inv.InvitedBy, &inv.ExpiresAt, &inv.AcceptedBy, &inv.AcceptedAt, &inv.RevokedAt, &inv.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan invitation: %w", err)
		}
		items = append(items, inv)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read invitations: %w", err)
	}
	return items, nil
}

func (s *Store) RevokeNamespaceInvitation(ctx context.Context, namespace, invitationID, actorID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin revoke invitation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var actorRole string
	err = tx.QueryRow(ctx, `SELECT role FROM tenant_memberships WHERE namespace = $1 AND user_id = $2`, namespace, actorID).
		Scan(&actorRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMembershipNotFound
	}
	if err != nil {
		return fmt.Errorf("read actor membership: %w", err)
	}
	if !CanManageNamespaceResources(actorRole) {
		return ErrForbiddenNamespaceAction
	}

	tag, err := tx.Exec(ctx, `UPDATE namespace_invitations
		SET revoked_at = $3
		WHERE id = $1 AND namespace = $2 AND accepted_at IS NULL AND revoked_at IS NULL`,
		invitationID, namespace, s.now())
	if err != nil {
		return fmt.Errorf("revoke invitation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvitationNotFound
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES($1, 'namespace.invitation.revoke', $2, true)`, actorID, namespace+":"+invitationID); err != nil {
		return fmt.Errorf("audit revoke invitation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit revoke invitation: %w", err)
	}
	return nil
}

func (s *Store) VerifyNamespaceInvitation(ctx context.Context, rawToken string) (NamespaceInvitationPreview, error) {
	trimmed := strings.TrimSpace(rawToken)
	if trimmed == "" {
		return NamespaceInvitationPreview{}, ErrInvitationNotFound
	}
	var preview NamespaceInvitationPreview
	err := s.pool.QueryRow(ctx, `SELECT i.namespace, COALESCE(nr.display_name, ''), i.invited_email, i.role, i.expires_at
		FROM namespace_invitations i
		JOIN namespace_registry nr ON nr.name = i.namespace
		WHERE i.token_hash = $1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > $2`,
		hashToken(trimmed), s.now()).
		Scan(&preview.Namespace, &preview.NamespaceDisplayName, &preview.InvitedEmail, &preview.Role, &preview.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceInvitationPreview{}, ErrInvitationNotFound
	}
	if err != nil {
		return NamespaceInvitationPreview{}, fmt.Errorf("verify invitation: %w", err)
	}
	return preview, nil
}

func (s *Store) AcceptNamespaceInvitation(ctx context.Context, rawToken string, principal Principal) (NamespaceMembership, error) {
	trimmed := strings.TrimSpace(rawToken)
	if trimmed == "" || strings.TrimSpace(principal.ID) == "" {
		return NamespaceMembership{}, ErrInvitationNotFound
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return NamespaceMembership{}, fmt.Errorf("begin accept invitation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := s.now()
	var namespace string
	err = tx.QueryRow(ctx, `SELECT namespace
		FROM namespace_invitations
		WHERE token_hash = $1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > $2`,
		hashToken(trimmed), now).
		Scan(&namespace)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceMembership{}, ErrInvitationNotFound
	}
	if err != nil {
		return NamespaceMembership{}, fmt.Errorf("lookup invitation namespace: %w", err)
	}
	var deleting bool
	if err := tx.QueryRow(ctx, `SELECT (deleting_at IS NOT NULL) FROM namespace_registry WHERE name = $1 FOR UPDATE`, namespace).Scan(&deleting); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return NamespaceMembership{}, ErrInvitationNotFound
		}
		return NamespaceMembership{}, fmt.Errorf("lock namespace for invitation: %w", err)
	}
	if deleting {
		return NamespaceMembership{}, fmt.Errorf("%w: namespace %q is being deleted", ErrNamespaceConflict, namespace)
	}
	var invID, invitedEmail, role string
	err = tx.QueryRow(ctx, `SELECT id, invited_email, role
		FROM namespace_invitations
		WHERE token_hash = $1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > $2
		FOR UPDATE`,
		hashToken(trimmed), now).
		Scan(&invID, &invitedEmail, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespaceMembership{}, ErrInvitationNotFound
	}
	if err != nil {
		return NamespaceMembership{}, fmt.Errorf("load invitation: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(principal.Email), strings.TrimSpace(invitedEmail)) {
		return NamespaceMembership{}, ErrInvitationEmailMismatch
	}

	tag, err := tx.Exec(ctx, `UPDATE namespace_invitations
		SET accepted_by = $2, accepted_at = $3
		WHERE id = $1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > $3`,
		invID, principal.ID, now)
	if err != nil {
		return NamespaceMembership{}, fmt.Errorf("mark invitation accepted: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return NamespaceMembership{}, ErrInvitationNotFound
	}

	var membership NamespaceMembership
	err = tx.QueryRow(ctx, `INSERT INTO tenant_memberships(namespace, user_id, role, created_at)
		VALUES($1, $2, $3, $4)
		ON CONFLICT (namespace, user_id) DO UPDATE SET role = tenant_memberships.role
		RETURNING namespace, user_id, role, created_at`,
		namespace, principal.ID, role, now).
		Scan(&membership.Namespace, &membership.UserID, &membership.Role, &membership.CreatedAt)
	if err != nil {
		return NamespaceMembership{}, fmt.Errorf("create accepted membership: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES($1, 'namespace.invitation.accept', $2, true)`, principal.ID, namespace+":"+invID); err != nil {
		return NamespaceMembership{}, fmt.Errorf("audit accept invitation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return NamespaceMembership{}, fmt.Errorf("commit accept invitation: %w", err)
	}
	return membership, nil
}
