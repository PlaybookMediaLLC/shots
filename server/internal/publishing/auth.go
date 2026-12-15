package publishing

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/apikey"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/predicate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/session"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/supportaccessgrant"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacedeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/workspaceroles"
)

// AuthorizePublishing verifies the web session and role against Ent. Headers
// from the web tier provide identifiers, but do not establish authorization.
func (r *Repository) AuthorizePublishing(ctx context.Context, organizationID, userID, sessionID string) error {
	return r.AuthorizeRole(ctx, organizationID, userID, sessionID, "owner", "admin", "publisher")
}

// AuthorizeConnections reserves account administration for owners and admins.
func (r *Repository) AuthorizeConnections(ctx context.Context, organizationID, userID, sessionID string) error {
	return r.AuthorizeRole(ctx, organizationID, userID, sessionID, "owner", "admin")
}

type recordAuthorizationKey struct{}
type replayAuthorizationKey struct{}

// AuthorizationMemo carries the role, session, API key or support grant a
// middleware's check read to later checks on the same ent.Client, avoiding
// repeated session, user, membership, API-key and workspace-deletion queries.
type AuthorizationMemo struct {
	last      atomic.Pointer[authorizedRole]
	session   atomic.Pointer[authorizedSession]
	apiKey    atomic.Pointer[authorizedAPIKey]
	support   atomic.Pointer[authorizedSupportGrant]
	workspace atomic.Pointer[authorizedWorkspace]
}

type authorizedWorkspace struct {
	client         *ent.Client
	organizationID string
}

// authorizedRole is an actor AuthorizeRole admitted, and the client it read with.
type authorizedRole struct {
	client                                  *ent.Client
	organizationID, userID, sessionID, role string
}

// authorizedSession is a session AuthorizeSession admitted, and the client it read with.
type authorizedSession struct {
	client            *ent.Client
	userID, sessionID string
	current           *ent.Session
}

type authorizedAPIKey struct {
	client                *ent.Client
	organizationID, keyID string
	key                   *ent.Apikey
}

type authorizedSupportGrant struct {
	client                          *ent.Client
	organizationID, userID, grantID string
	expiresAt                       time.Time
}

// startedRunKey marks work a person already authorized when they started it.
type startedRunKey struct{}

// ForStartedRun is for background work a person started from a real session. It
// may finish after they sign out or move to another workspace, as a post they
// queued would, so AuthorizeRole under ctx asks for neither. Every other check
// still applies each time: the account exists and is not banned, and it holds the
// role in a workspace that is not being deleted.
func ForStartedRun(ctx context.Context) context.Context {
	return context.WithValue(ctx, startedRunKey{}, true)
}

// delegatedSessionKey marks a session acting through an OAuth client whose live grant was checked.
type delegatedSessionKey struct{}

// ForDelegatedSession is for an OAuth client, such as Founder Hub, acting for a
// person's live session after the caller verified the client's grant. The client
// names its workspace on each request, so AuthorizeRole under ctx does not hold
// it to the browser's active workspace. Every other check still applies: the
// session is live, the account is active, and it holds the role in a workspace
// that is not being deleted.
func ForDelegatedSession(ctx context.Context) context.Context {
	return context.WithValue(ctx, delegatedSessionKey{}, true)
}

// IsDelegatedSession reports whether ctx is marked by ForDelegatedSession.
func IsDelegatedSession(ctx context.Context) bool {
	delegated, _ := ctx.Value(delegatedSessionKey{}).(bool)
	return delegated
}

// RecordAuthorization keeps what AuthorizeRole or AuthorizeSession admits
// under ctx in memo.
func RecordAuthorization(ctx context.Context, memo *AuthorizationMemo) context.Context {
	return context.WithValue(ctx, recordAuthorizationKey{}, memo)
}

// ReplayAuthorization lets the first AuthorizeRole, and the first
// AuthorizeSession, under ctx reuse memo for the same actor and client. Every
// later check reads again, so a change the handler makes is always seen, and a
// transaction's repository has its own client, so a check under a row lock
// reads again too.
func ReplayAuthorization(ctx context.Context, memo *AuthorizationMemo) context.Context {
	return context.WithValue(ctx, replayAuthorizationKey{}, memo)
}

// AuthorizeRole rechecks the session, active workspace, membership, and
// deletion state in the backend. A forwarded role header is never trusted.
func (r *Repository) AuthorizeRole(ctx context.Context, organizationID, userID, sessionID string, allowedRoles ...string) error {
	_, err := r.AuthorizedRole(ctx, organizationID, userID, sessionID, allowedRoles...)
	return err
}

// AuthorizedRole is AuthorizeRole, returning the member's stored role.
func (r *Repository) AuthorizedRole(ctx context.Context, organizationID, userID, sessionID string, allowedRoles ...string) (string, error) {
	startedRun, _ := ctx.Value(startedRunKey{}).(bool)
	if organizationID == "" || userID == "" || (sessionID == "" && !startedRun) {
		return "", ErrUnauthorized
	}
	if memo, _ := ctx.Value(replayAuthorizationKey{}).(*AuthorizationMemo); memo != nil {
		last := memo.last.Swap(nil)
		if last != nil && last.client == r.client && last.organizationID == organizationID &&
			last.userID == userID && last.sessionID == sessionID {
			if !workspaceroles.Allows(last.role, allowedRoles...) {
				return "", ErrForbidden
			}
			r.recordRole(ctx, organizationID, userID, sessionID, last.role)
			return last.role, nil
		}
	}
	var (
		role string
		err  error
	)
	if startedRun {
		role, err = r.evaluateStartedRunRole(ctx, organizationID, userID, allowedRoles...)
	} else {
		role, err = r.evaluateSessionRole(ctx, organizationID, userID, sessionID, allowedRoles...)
	}
	if err != nil {
		return "", err
	}
	r.recordRole(ctx, organizationID, userID, sessionID, role)
	return role, nil
}

// evaluateSessionRole checks a live session, active account, active workspace
// (unless delegated), unique membership, allowed role, and workspace deletion
// state in one query on both admission and refusal paths.
func (r *Repository) evaluateSessionRole(ctx context.Context, organizationID, userID, sessionID string, allowedRoles ...string) (string, error) {
	type roleCheckRow struct {
		banned    bool
		activeOrg sql.NullString
		role      sql.NullString
		deleting  bool
	}
	var rows []roleCheckRow
	err := r.client.PlatformQuery(ctx, `SELECT coalesce(u.banned,false), s."activeOrganizationId", m.role,
		EXISTS (SELECT 1 FROM workspace_deletion d WHERE d."organizationId"=$1 AND d.status<>'CANCELLED')
		FROM session s
		JOIN "user" u ON u.id=s."userId"
		LEFT JOIN member m ON m."userId"=u.id AND m."organizationId"=$1
		WHERE s.id=$2 AND s."userId"=$3 AND s."expiresAt">$4`,
		[]any{organizationID, sessionID, userID, time.Now().UTC()}, func(row entsql.ColumnScanner) error {
			var item roleCheckRow
			if err := row.Scan(&item.banned, &item.activeOrg, &item.role, &item.deleting); err != nil {
				return err
			}
			rows = append(rows, item)
			return nil
		})
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", ErrUnauthorized
	}
	if len(rows) != 1 {
		return "", ErrForbidden
	}
	item := rows[0]
	if item.banned {
		return "", ErrForbidden
	}
	if item.activeOrg.Valid && item.activeOrg.String != organizationID && !IsDelegatedSession(ctx) {
		return "", ErrForbidden
	}
	if !item.role.Valid || !workspaceroles.Allows(item.role.String, allowedRoles...) {
		return "", ErrForbidden
	}
	if item.deleting {
		return "", ErrForbidden
	}
	return item.role.String, nil
}

// evaluateStartedRunRole checks an active account, unique membership, allowed
// role, and workspace deletion state in one query for background runs.
func (r *Repository) evaluateStartedRunRole(ctx context.Context, organizationID, userID string, allowedRoles ...string) (string, error) {
	type startedRoleRow struct {
		banned   bool
		role     sql.NullString
		deleting bool
	}
	var rows []startedRoleRow
	err := r.client.PlatformQuery(ctx, `SELECT coalesce(u.banned,false), m.role,
		EXISTS (SELECT 1 FROM workspace_deletion d WHERE d."organizationId"=$1 AND d.status<>'CANCELLED')
		FROM "user" u
		LEFT JOIN member m ON m."userId"=u.id AND m."organizationId"=$1
		WHERE u.id=$2`,
		[]any{organizationID, userID}, func(row entsql.ColumnScanner) error {
			var item startedRoleRow
			if err := row.Scan(&item.banned, &item.role, &item.deleting); err != nil {
				return err
			}
			rows = append(rows, item)
			return nil
		})
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", ErrUnauthorized
	}
	if len(rows) != 1 {
		return "", ErrForbidden
	}
	item := rows[0]
	if item.banned || !item.role.Valid || !workspaceroles.Allows(item.role.String, allowedRoles...) || item.deleting {
		return "", ErrForbidden
	}
	return item.role.String, nil
}

// recordRole keeps an admitted role for the handler's first check.
func (r *Repository) recordRole(ctx context.Context, organizationID, userID, sessionID, role string) {
	if memo, _ := ctx.Value(recordAuthorizationKey{}).(*AuthorizationMemo); memo != nil {
		memo.last.Store(&authorizedRole{r.client, organizationID, userID, sessionID, role})
	}
}

// requireOperational rejects a workspace that is scheduled for deletion.
func (r *Repository) requireOperational(ctx context.Context, organizationID string) error {
	ctx = withSystemViewer(ctx, "auth:workspace-operational")
	deleting, err := r.client.WorkspaceDeletion.Query().Where(
		workspacedeletion.OrganizationID(organizationID),
		workspacedeletion.StatusNEQ(workspacedeletion.StatusCANCELLED),
	).Exist(ctx)
	if err != nil {
		return err
	}
	if deleting {
		return ErrForbidden
	}
	return nil
}

// AuthorizeSession validates a user session without requiring an active
// workspace. Workspace creation and switching use this entry point. Its first
// call under ReplayAuthorization can return the middleware's session unread.
func (r *Repository) AuthorizeSession(ctx context.Context, userID, sessionID string) (*ent.Session, error) {
	if memo, _ := ctx.Value(replayAuthorizationKey{}).(*AuthorizationMemo); memo != nil {
		last := memo.session.Swap(nil)
		if last != nil && last.client == r.client && last.userID == userID && last.sessionID == sessionID {
			if rec, _ := ctx.Value(recordAuthorizationKey{}).(*AuthorizationMemo); rec != nil {
				rec.session.Store(&authorizedSession{r.client, userID, sessionID, last.current})
			}
			return last.current, nil
		}
	}
	current, err := r.authorizeSession(ctx, userID, sessionID)
	if err != nil {
		return nil, err
	}
	if memo, _ := ctx.Value(recordAuthorizationKey{}).(*AuthorizationMemo); memo != nil {
		memo.session.Store(&authorizedSession{r.client, userID, sessionID, current})
	}
	return current, nil
}

// authorizeSession reads the session and its account. AuthorizedRole calls it
// directly, so a role check never records or replays a session check.
func (r *Repository) authorizeSession(ctx context.Context, userID, sessionID string) (*ent.Session, error) {
	if userID == "" || sessionID == "" {
		return nil, ErrUnauthorized
	}
	ctx = withSystemViewer(ctx, "auth:session-lookup")
	now := time.Now().UTC()
	// One query admits a live session of an active account. A refusal classifies
	// expired/missing vs banned in a single lightweight lookup.
	activeAccount := predicate.Session(func(s *entsql.Selector) {
		s.Where(entsql.ExprP(`EXISTS (SELECT 1 FROM "user" u WHERE u.id=` + s.C(session.FieldUserID) + ` AND coalesce(u.banned,false)=false)`))
	})
	current, err := r.client.Session.Query().Where(
		session.ID(sessionID), session.UserID(userID), session.ExpiresAtGT(now), activeAccount,
	).Only(ctx)
	if err == nil || !ent.IsNotFound(err) {
		return current, err
	}
	var (
		found  bool
		banned bool
	)
	err = r.client.PlatformQuery(ctx, `SELECT coalesce(u.banned,false)
		FROM session s JOIN "user" u ON u.id=s."userId"
		WHERE s.id=$1 AND s."userId"=$2 AND s."expiresAt">$3`,
		[]any{sessionID, userID, now}, func(row entsql.ColumnScanner) error {
			found = true
			return row.Scan(&banned)
		})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrUnauthorized
	}
	if banned {
		return nil, ErrForbidden
	}
	// Concurrent unban between queries: re-fetch the live session once.
	current, err = r.client.Session.Query().Where(
		session.ID(sessionID), session.UserID(userID), session.ExpiresAtGT(now),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrUnauthorized
	}
	return current, err
}

// AuthorizeWorkspace admits a service caller acting for an existing,
// operational workspace. The web facade authenticated the caller with a
// webhook signature, render token, or job identity before forwarding it.
func (r *Repository) AuthorizeWorkspace(ctx context.Context, organizationID string) error {
	if organizationID == "" {
		return ErrUnauthorized
	}
	if memo, _ := ctx.Value(replayAuthorizationKey{}).(*AuthorizationMemo); memo != nil {
		if last := memo.workspace.Swap(nil); last != nil && last.client == r.client && last.organizationID == organizationID {
			return nil
		}
	}
	operational := false
	err := r.client.PlatformQuery(ctx,
		`SELECT EXISTS(SELECT 1 FROM organization o WHERE o.id=$1 AND NOT EXISTS (SELECT 1 FROM workspace_deletion d WHERE d."organizationId"=o.id AND d.status<>'CANCELLED'))`,
		[]any{organizationID},
		func(row entsql.ColumnScanner) error { return row.Scan(&operational) },
	)
	if err != nil {
		return err
	}
	if !operational {
		return ErrForbidden
	}
	if memo, _ := ctx.Value(recordAuthorizationKey{}).(*AuthorizationMemo); memo != nil {
		memo.workspace.Store(&authorizedWorkspace{client: r.client, organizationID: organizationID})
	}
	return nil
}

// AuthorizeAPIKey rechecks that an organization API key is still enabled,
// unexpired, and issued for this workspace. The facade checked its scope.
func (r *Repository) AuthorizeAPIKey(ctx context.Context, organizationID, keyID string) error {
	_, err := r.apiKey(ctx, organizationID, keyID)
	return err
}

// AuthorizeAPIKeyScope also requires the key to hold scope, read from Better
// Auth's {"resource": ["action"]} permissions. Scheduling uses it so the
// backend checks the scope itself rather than trust the facade (RFC 026).
func (r *Repository) AuthorizeAPIKeyScope(ctx context.Context, organizationID, keyID, scope string) error {
	key, err := r.apiKey(ctx, organizationID, keyID)
	if err != nil {
		return err
	}
	var permissions map[string][]string
	if key.Permissions != nil {
		_ = json.Unmarshal([]byte(*key.Permissions), &permissions)
	}
	resource, action, _ := strings.Cut(scope, ":")
	if !slices.Contains(permissions[resource], action) {
		return ErrForbidden
	}
	return nil
}

// AuthorizeVerifiedAPIKey validates an already-loaded API key row's enabled,
// expiry, and workspace operational state once and records it in the request's
// AuthorizationMemo when present.
func (r *Repository) AuthorizeVerifiedAPIKey(ctx context.Context, key *ent.Apikey) error {
	if key == nil || key.ReferenceID == "" || key.ID == "" {
		return ErrUnauthorized
	}
	if (key.Enabled != nil && !*key.Enabled) || (key.ExpiresAt != nil && !key.ExpiresAt.After(time.Now().UTC())) {
		return ErrUnauthorized
	}
	if err := r.requireOperational(ctx, key.ReferenceID); err != nil {
		return err
	}
	if memo, _ := ctx.Value(recordAuthorizationKey{}).(*AuthorizationMemo); memo != nil {
		memo.apiKey.Store(&authorizedAPIKey{
			client:         r.client,
			organizationID: key.ReferenceID,
			keyID:          key.ID,
			key:            key,
		})
	}
	return nil
}

func (r *Repository) apiKey(ctx context.Context, organizationID, keyID string) (*ent.Apikey, error) {
	if organizationID == "" || keyID == "" {
		return nil, ErrUnauthorized
	}
	if memo, _ := ctx.Value(replayAuthorizationKey{}).(*AuthorizationMemo); memo != nil {
		if last := memo.apiKey.Swap(nil); last != nil && last.client == r.client &&
			last.organizationID == organizationID && last.keyID == keyID {
			if last.key.ExpiresAt != nil && !last.key.ExpiresAt.After(time.Now().UTC()) {
				return nil, ErrUnauthorized
			}
			return last.key, nil
		}
	}
	key, err := r.client.Apikey.Query().Where(apikey.ID(keyID), apikey.ReferenceID(organizationID)).Only(withSystemViewer(ctx, "auth:api-key-lookup"))
	if ent.IsNotFound(err) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if err := r.AuthorizeVerifiedAPIKey(ctx, key); err != nil {
		return nil, err
	}
	return key, nil
}

// AuthorizeSupportGrant rechecks a time-bound support grant for its user.
func (r *Repository) AuthorizeSupportGrant(ctx context.Context, organizationID, userID, grantID string) error {
	if organizationID == "" || userID == "" || grantID == "" {
		return ErrUnauthorized
	}
	now := time.Now().UTC()
	if memo, _ := ctx.Value(replayAuthorizationKey{}).(*AuthorizationMemo); memo != nil {
		if last := memo.support.Swap(nil); last != nil && last.client == r.client &&
			last.organizationID == organizationID && last.userID == userID && last.grantID == grantID {
			if !last.expiresAt.After(now) {
				return ErrForbidden
			}
			return nil
		}
	}
	grant, err := r.client.SupportAccessGrant.Query().Where(
		supportaccessgrant.ID(grantID), supportaccessgrant.OrganizationID(organizationID),
		supportaccessgrant.UserID(userID), supportaccessgrant.ExpiresAtGT(now),
		supportaccessgrant.RevokedAtIsNil(),
	).Select(supportaccessgrant.FieldID, supportaccessgrant.FieldExpiresAt).Only(withSystemViewer(ctx, "auth:support-grant-lookup"))
	if ent.IsNotFound(err) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if memo, _ := ctx.Value(recordAuthorizationKey{}).(*AuthorizationMemo); memo != nil {
		memo.support.Store(&authorizedSupportGrant{
			client:         r.client,
			organizationID: organizationID,
			userID:         userID,
			grantID:        grantID,
			expiresAt:      grant.ExpiresAt,
		})
	}
	return nil
}
