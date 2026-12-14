package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

var (
	// ErrNamespaceConflict indicates a namespace or account cannot be deleted in its current state.
	ErrNamespaceConflict = errors.New("namespace deletion conflict")
	// ErrUserNotFound indicates the target user does not exist.
	ErrUserNotFound = errors.New("user not found")
)

// DeleteNamespace verifies owner permissions, runs preDBCleanup (e.g. Kubernetes Tenant CR deletion),
// and removes all database records for the namespace while reassigning any affected user's default namespace.
func (s *Store) DeleteNamespace(ctx context.Context, namespace, actorID string, preDBCleanup func(context.Context) error) error {
	ns := strings.TrimSpace(namespace)
	if ns == "" || ns == "default" {
		return fmt.Errorf("%w: cannot delete system namespace %q", ErrForbiddenNamespaceAction, ns)
	}

	if err := s.lockAndMarkNamespaceDeleting(ctx, ns, actorID); err != nil {
		return err
	}

	if preDBCleanup != nil {
		if err := preDBCleanup(ctx); err != nil {
			_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE namespace_registry SET deleting_at = NULL WHERE name = $1`, ns)
			return err
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete namespace tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := reassignDefaultNamespaceTx(ctx, tx, ns); err != nil {
		return err
	}

	if err := deleteNamespaceResourcesTx(ctx, tx, ns); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded) VALUES($1, 'namespace.deleted', $2, true)`, actorID, ns); err != nil {
		return fmt.Errorf("audit namespace deletion: %w", err)
	}

	return tx.Commit(ctx)
}

// DeleteUserAccount verifies the caller can self-delete, cleans up solely-owned Kubernetes namespaces
// and pending provisioning reservations via preDBCleanup, and removes the user, tokens, identities, provisioning slots, and owned namespaces.
func (s *Store) DeleteUserAccount(ctx context.Context, userID string, preDBCleanup func(context.Context, []string, []string) error) error {
	var userRole Role
	if err := s.pool.QueryRow(ctx, `SELECT role FROM users WHERE id = $1`, userID).Scan(&userRole); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		return fmt.Errorf("lookup user for deletion: %w", err)
	}
	if userRole == RoleAdmin {
		return fmt.Errorf("%w: system admin accounts cannot be self-deleted", ErrForbiddenNamespaceAction)
	}

	if _, err := s.pool.Exec(ctx, `UPDATE users SET deleting_at = COALESCE(deleting_at, now()) WHERE id = $1`, userID); err != nil {
		return fmt.Errorf("mark user deleting: %w", err)
	}
	userDeleted := false
	defer func() {
		if !userDeleted {
			_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE users SET deleting_at = NULL WHERE id = $1`, userID)
		}
	}()

	ownedNamespaces, err := s.collectSolelyOwnedNamespaces(ctx, userID)
	if err != nil {
		return err
	}

	if err := s.lockAndRevokeOwnedNamespaces(ctx, ownedNamespaces, userID); err != nil {
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE users SET deleting_at = NULL WHERE id = $1`, userID)
		return err
	}

	pendingNamespaces, activeLease, err := s.fencePendingProvisioningNamespaces(ctx, userID)
	if err != nil {
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE users SET deleting_at = NULL WHERE id = $1`, userID)
		return err
	}
	if activeLease {
		if len(ownedNamespaces) > 0 {
			_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE namespace_registry SET deleting_at = NULL WHERE name = ANY($1)`, ownedNamespaces)
		}
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE users SET deleting_at = NULL WHERE id = $1`, userID)
		return fmt.Errorf("%w: namespace provisioning is currently in progress; please retry shortly", ErrNamespaceConflict)
	}
	pendingNamespaces = excludeStrings(pendingNamespaces, ownedNamespaces)

	if preDBCleanup != nil {
		if err := preDBCleanup(ctx, ownedNamespaces, pendingNamespaces); err != nil {
			if len(ownedNamespaces) > 0 {
				_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE namespace_registry SET deleting_at = NULL WHERE name = ANY($1)`, ownedNamespaces)
			}
			_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE users SET deleting_at = NULL WHERE id = $1`, userID)
			return err
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete user tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := verifyAccountDeletionNamespacesTx(ctx, tx, ownedNamespaces, userID); err != nil {
		return err
	}

	for _, stmt := range []string{
		`DELETE FROM external_identities WHERE user_id = $1`,
		`DELETE FROM ws_tickets WHERE user_id = $1`,
		`DELETE FROM auth_tokens WHERE user_id = $1`,
		`DELETE FROM cli_device_authorizations WHERE approved_user_id = $1`,
		`SELECT public.buddy_cleanup_provisioning_records($1::text, ''::text)`,
		`DELETE FROM users WHERE id = $1`,
	} {
		if _, err := tx.Exec(ctx, stmt, userID); err != nil {
			return fmt.Errorf("cleanup user records: %w", err)
		}
	}

	for _, ns := range ownedNamespaces {
		if err := reassignDefaultNamespaceTx(ctx, tx, ns); err != nil {
			return err
		}
		if err := deleteNamespaceResourcesTx(ctx, tx, ns); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded) VALUES($1, 'user.deleted', $1, true)`, userID); err != nil {
		return fmt.Errorf("audit user deletion: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	userDeleted = true
	return nil
}

func (s *Store) collectSolelyOwnedNamespaces(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.namespace,
			EXISTS (SELECT 1 FROM tenant_memberships o WHERE o.namespace = m.namespace AND o.user_id <> $1) AS has_other_members
		FROM tenant_memberships m
		WHERE m.user_id = $1 AND m.role = 'owner'`, userID)
	if err != nil {
		return nil, fmt.Errorf("list owned namespaces: %w", err)
	}
	var ownedNamespaces []string
	var sharedOwned []string
	for rows.Next() {
		var ns string
		var hasOthers bool
		if scanErr := rows.Scan(&ns, &hasOthers); scanErr != nil {
			rows.Close()
			return nil, fmt.Errorf("scan owned namespace: %w", scanErr)
		}
		if hasOthers {
			sharedOwned = append(sharedOwned, ns)
		} else if ns != "" && ns != "default" {
			ownedNamespaces = append(ownedNamespaces, ns)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate owned namespaces: %w", err)
	}
	rows.Close()

	if len(sharedOwned) > 0 {
		return nil, fmt.Errorf("%w: transfer ownership or remove other members from %s before deleting your account",
			ErrNamespaceConflict, strings.Join(sharedOwned, ", "))
	}
	for _, ns := range ownedNamespaces {
		hasOrphaned, err := s.hasOrphanedDependentUser(ctx, ns, userID)
		if err != nil {
			return nil, err
		}
		if hasOrphaned {
			return nil, fmt.Errorf("%w: other users still depend on namespace %q as their default namespace", ErrNamespaceConflict, ns)
		}
	}
	hasActiveTasks, err := hasActiveExternalTasks(ctx, s.pool, userID, ownedNamespaces)
	if err != nil {
		return nil, err
	}
	if hasActiveTasks {
		return nil, fmt.Errorf("%w: cancel or wait for active tasks in shared namespaces before deleting your account", ErrNamespaceConflict)
	}
	return ownedNamespaces, nil
}

func verifyAccountDeletionNamespacesTx(ctx context.Context, tx pgx.Tx, ownedNamespaces []string, userID string) error {
	if len(ownedNamespaces) > 0 {
		var concurrentShared bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM tenant_memberships
				WHERE namespace = ANY($1) AND user_id <> $2
			)`, ownedNamespaces, userID).Scan(&concurrentShared); err != nil {
			return fmt.Errorf("verify owned namespace members: %w", err)
		}
		if concurrentShared {
			return fmt.Errorf("%w: another user joined an owned namespace during deletion", ErrNamespaceConflict)
		}
	}
	var unexpectedOwned bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM tenant_memberships
			WHERE user_id = $1 AND role = 'owner' AND NOT (namespace = ANY($2))
		)`, userID, ownedNamespaces).Scan(&unexpectedOwned); err != nil {
		return fmt.Errorf("verify no incoming ownership transfer: %w", err)
	}
	if unexpectedOwned {
		return fmt.Errorf("%w: an ownership transfer occurred during account deletion", ErrNamespaceConflict)
	}
	hasActiveTasks, err := hasActiveExternalTasks(ctx, tx, userID, ownedNamespaces)
	if err != nil {
		return err
	}
	if hasActiveTasks {
		return fmt.Errorf("%w: cancel or wait for active tasks in shared namespaces before deleting your account", ErrNamespaceConflict)
	}
	return nil
}

func hasActiveExternalTasks(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, userID string, ownedNamespaces []string) (bool, error) {
	var hasActive bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM tasks
			WHERE user_id = $1
			  AND status IN ('pending', 'running')
			  AND NOT (namespace = ANY($2))
		)`, userID, ownedNamespaces).Scan(&hasActive); err != nil {
		return false, fmt.Errorf("check active tasks: %w", err)
	}
	return hasActive, nil
}

func (s *Store) lockAndMarkNamespaceDeleting(ctx context.Context, ns, actorID string) error {
	prepTx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin namespace deletion prep tx: %w", err)
	}
	defer func() { _ = prepTx.Rollback(ctx) }()

	var lockedName string
	err = prepTx.QueryRow(ctx, `SELECT name FROM namespace_registry WHERE name = $1 FOR UPDATE`, ns).Scan(&lockedName)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMembershipNotFound
	}
	if err != nil {
		return fmt.Errorf("lock namespace for deletion: %w", err)
	}

	var role string
	err = prepTx.QueryRow(ctx, `SELECT role FROM tenant_memberships WHERE namespace = $1 AND user_id = $2 FOR UPDATE`, ns, actorID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMembershipNotFound
	}
	if err != nil {
		return fmt.Errorf("check namespace ownership: %w", err)
	}
	if role != NamespaceRoleOwner {
		return fmt.Errorf("%w: only namespace owners can delete a namespace", ErrForbiddenNamespaceAction)
	}

	hasOrphanedUser, err := hasOrphanedDependentUser(ctx, prepTx, ns, "")
	if err != nil {
		return err
	}
	if hasOrphanedUser {
		return fmt.Errorf("%w: cannot delete your only namespace; delete your account instead", ErrNamespaceConflict)
	}

	if _, err := prepTx.Exec(ctx, `UPDATE namespace_registry SET deleting_at = COALESCE(deleting_at, now()) WHERE name = $1`, ns); err != nil {
		return fmt.Errorf("mark namespace deleting: %w", err)
	}
	if err := prepTx.Commit(ctx); err != nil {
		return fmt.Errorf("commit namespace deletion prep tx: %w", err)
	}
	return nil
}

func (s *Store) lockAndRevokeOwnedNamespaces(ctx context.Context, ownedNamespaces []string, userID string) error {
	if len(ownedNamespaces) == 0 {
		return nil
	}
	prepTx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin account deletion prep tx: %w", err)
	}
	defer func() { _ = prepTx.Rollback(ctx) }()

	if _, err := prepTx.Exec(ctx, `SELECT name FROM namespace_registry WHERE name = ANY($1) ORDER BY name FOR UPDATE`, ownedNamespaces); err != nil {
		return fmt.Errorf("lock owned namespaces: %w", err)
	}
	if _, err := prepTx.Exec(ctx, `
		UPDATE namespace_invitations
		SET revoked_at = now()
		WHERE namespace = ANY($1) AND accepted_at IS NULL AND revoked_at IS NULL`, ownedNamespaces); err != nil {
		return fmt.Errorf("revoke pending namespace invitations: %w", err)
	}
	var concurrentShared bool
	if err := prepTx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM tenant_memberships
			WHERE namespace = ANY($1) AND user_id <> $2
		)`, ownedNamespaces, userID).Scan(&concurrentShared); err != nil {
		return fmt.Errorf("recheck owned namespace members: %w", err)
	}
	if concurrentShared {
		return fmt.Errorf("%w: another user joined an owned namespace; transfer ownership or remove them before deleting your account", ErrNamespaceConflict)
	}
	for _, ns := range ownedNamespaces {
		hasOrphaned, err := hasOrphanedDependentUser(ctx, prepTx, ns, userID)
		if err != nil {
			return err
		}
		if hasOrphaned {
			return fmt.Errorf("%w: other users still depend on namespace %q as their default namespace", ErrNamespaceConflict, ns)
		}
	}
	if _, err := prepTx.Exec(ctx, `UPDATE namespace_registry SET deleting_at = COALESCE(deleting_at, now()) WHERE name = ANY($1)`, ownedNamespaces); err != nil {
		return fmt.Errorf("mark owned namespaces deleting: %w", err)
	}
	if err := prepTx.Commit(ctx); err != nil {
		return fmt.Errorf("commit account deletion prep tx: %w", err)
	}
	return nil
}

func (s *Store) hasOrphanedDependentUser(ctx context.Context, ns, excludeUserID string) (bool, error) {
	return hasOrphanedDependentUser(ctx, s.pool, ns, excludeUserID)
}

func hasOrphanedDependentUser(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, ns, excludeUserID string) (bool, error) {
	var hasOrphaned bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM users u
			WHERE u.namespace = $1
			  AND ($2 = '' OR u.id <> $2)
			  AND NOT EXISTS (
				SELECT 1 FROM tenant_memberships m
				JOIN namespace_registry nr ON nr.name = m.namespace
				WHERE m.user_id = u.id
				  AND m.namespace <> $1
				  AND nr.ready = true
				  AND nr.deleting_at IS NULL
				  AND (nr.verified_until IS NULL OR nr.verified_until > now())
			  )
		)`, ns, excludeUserID).Scan(&hasOrphaned); err != nil {
		return false, fmt.Errorf("check dependent users: %w", err)
	}
	return hasOrphaned, nil
}

func reassignDefaultNamespaceTx(ctx context.Context, tx pgx.Tx, ns string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE users u
		SET namespace = (
			SELECT m.namespace
			FROM tenant_memberships m
			JOIN namespace_registry nr ON nr.name = m.namespace
			WHERE m.user_id = u.id
			  AND m.namespace <> $1
			  AND nr.ready = true
			  AND nr.deleting_at IS NULL
			  AND (nr.verified_until IS NULL OR nr.verified_until > now())
			ORDER BY CASE WHEN m.role = 'owner' THEN 0 WHEN m.role = 'admin' THEN 1 ELSE 2 END, m.created_at ASC
			LIMIT 1
		)
		WHERE u.namespace = $1`, ns); err != nil {
		return fmt.Errorf("reassign default namespace: %w", err)
	}
	return nil
}

func deleteNamespaceResourcesTx(ctx context.Context, tx pgx.Tx, ns string) error {
	for _, stmt := range []string{
		`DELETE FROM tasks WHERE namespace = $1 OR agent_id IN (SELECT id FROM agents WHERE owner_kind IN ('user', 'namespace') AND owner_namespace = $1)`,
		`DELETE FROM agents WHERE owner_kind IN ('user', 'namespace') AND owner_namespace = $1`,
		`DELETE FROM sandbox_sessions WHERE namespace = $1`,
		`DELETE FROM broker_capabilities WHERE namespace = $1`,
		`DELETE FROM git_sandbox_bindings WHERE namespace = $1`,
		`DELETE FROM service_credentials WHERE namespace = $1`,
		`SELECT public.buddy_cleanup_provisioning_records(''::text, $1::text)`,
		`DELETE FROM namespace_registry WHERE name = $1`,
	} {
		if _, err := tx.Exec(ctx, stmt, ns); err != nil {
			return fmt.Errorf("delete namespace %q records: %w", ns, err)
		}
	}
	return nil
}

func (s *Store) fencePendingProvisioningNamespaces(ctx context.Context, userID string) ([]string, bool, error) {
	rows, err := s.pool.Query(ctx, `WITH target AS (
			SELECT p.id, p.lease_expires_at
			FROM personal_tenant_operations p
			WHERE p.user_id = $1
			AND (p.status IN ('pending', 'retry_backoff', 'repair_required') OR (p.status = 'cancelled' AND p.failure_code = 'account_deleted'))
			AND NOT EXISTS (
				SELECT 1 FROM tenant_memberships tm
				WHERE tm.namespace = p.namespace AND tm.role = 'owner' AND tm.user_id <> $1
			)
			FOR UPDATE
		)
		UPDATE personal_tenant_operations p
		SET status = 'cancelled',
			stage = 'cancelled',
			failure_code = 'account_deleted',
			updated_at = now()
		FROM target
		WHERE p.id = target.id
		RETURNING p.namespace, COALESCE(target.lease_expires_at > now(), false)`, userID)
	if err != nil {
		return nil, false, fmt.Errorf("fence pending provisioning namespaces: %w", err)
	}
	defer rows.Close()
	var namespaces []string
	activeLease := false
	for rows.Next() {
		var ns string
		var leased bool
		if err := rows.Scan(&ns, &leased); err != nil {
			return nil, false, fmt.Errorf("scan fenced provisioning namespace: %w", err)
		}
		if leased {
			activeLease = true
		}
		if ns != "" {
			namespaces = append(namespaces, ns)
		}
	}
	return namespaces, activeLease, rows.Err()
}

func excludeStrings(items, exclude []string) []string {
	excluded := make(map[string]struct{}, len(exclude))
	for _, s := range exclude {
		if s != "" {
			excluded[s] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, s := range items {
		if s == "" {
			continue
		}
		if _, skip := excluded[s]; skip {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
