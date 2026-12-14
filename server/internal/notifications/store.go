// Package notifications owns workspace activity policy, recipient inbox state and delivery.
package notifications

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/activity"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/lucsky/cuid"
)

var ErrInvalid = errors.New("invalid notification input")
var ErrUnavailable = errors.New("notification provider is not configured")
var ErrRateLimit = errors.New("wait a minute before sending another test")

type Principal struct{ OrganizationID, UserID, SessionID, Kind string }
type Channels struct {
	InApp bool `json:"inApp"`
	Email bool `json:"email"`
	Slack bool `json:"slack"`
}
type Policy struct {
	SocialSetSlackChannels map[string]SlackDestination `json:"socialSetSlackChannels"`
	Availability           *Channels                   `json:"availability"`
	Events                 map[string]Channels         `json:"events"`
	Generation             int                         `json:"generation"`
	SlackConnectionID      string                      `json:"slackConnectionId"`
	SlackChannelID         string                      `json:"slackChannelId"`
	SlackChannelName       string                      `json:"slackChannelName"`
}

// SlackDestination uses the policy's connected Slack workspace. An empty
// channel explicitly disables shared-channel delivery for this social set.
type SlackDestination struct {
	ChannelID   string `json:"channelId"`
	ChannelName string `json:"channelName"`
}
type Preferences struct {
	SlackEnabled      *bool               `json:"slackEnabled"`
	SocialSetChannels SocialSetChannels   `json:"socialSetChannels"`
	Events            map[string]Channels `json:"events"`
	Generation        int                 `json:"generation"`
	// SocialSets turns activity kinds off for one social set (RFC 024): set
	// ID, then kind, false for off. A kind not listed follows Events.
	SocialSets map[string]map[string]bool `json:"socialSets"`
}

// socialSetAllows reports whether the person wants kind for the set.
func (p Preferences) socialSetAllows(setID, kind string) bool {
	if setID == "" {
		return true
	}
	on, listed := p.SocialSets[setID][kind]
	return !listed || on
}

type Settings struct {
	PersonalSlack  *SlackConnection                      `json:"personalSlack"`
	Effective      map[string]map[string]ChannelDecision `json:"effective"`
	Catalogue      []activity.Definition                 `json:"catalogue"`
	Policy         Policy                                `json:"policy"`
	Preferences    Preferences                           `json:"preferences"`
	CanManage      bool                                  `json:"canManage"`
	EmailAvailable bool                                  `json:"emailAvailable"`
	SlackAvailable bool                                  `json:"slackAvailable"`
	Connections    []SlackConnection                     `json:"connections"`
}
type Item struct {
	SourceSocialSet                             *SourceSocialSet `json:"sourceSocialSet"`
	Category                                    string           `json:"category"`
	ReadAt                                      *time.Time       `json:"readAt"`
	ArchivedAt                                  *time.Time       `json:"archivedAt"`
	ID                                          string           `json:"id"`
	Kind                                        string           `json:"kind"`
	Description                                 string           `json:"description"`
	Href                                        string           `json:"href"`
	WorkspaceID                                 string           `json:"workspaceId"`
	WorkspaceName                               string           `json:"workspaceName"`
	CreatedAt                                   time.Time        `json:"createdAt"`
	resourceType, resourceID, sourceSocialSetID string
}
type Page struct {
	Items       []Item `json:"items"`
	NextCursor  string `json:"nextCursor"`
	UnseenCount int    `json:"unseenCount"`
}
type SeenResult struct {
	Deleted     int `json:"deleted"`
	UnseenCount int `json:"unseenCount"`
}
type Service struct {
	DB              *sql.DB
	auth            *publishing.Repository
	HTTP            *http.Client
	SlackBase       string
	EmailBase       string
	Send            func(context.Context, Delivery, Envelope) (Outcome, error)
	DispatchWorkers int
}

func New(db *sql.DB, client *ent.Client) *Service {
	s := &Service{DB: db, auth: publishing.NewRepository(client), HTTP: &http.Client{Timeout: 15 * time.Second}, SlackBase: "https://slack.com", EmailBase: "https://api.resend.com"}
	configureTestProviders(s)
	s.Send = s.send
	return s
}

func (s *Service) Authorize(ctx context.Context, p Principal, admin bool) error {
	if _, ok := tenantctx.FromContext(ctx); !ok && (p.OrganizationID != "" || p.UserID != "") {
		kind := p.Kind
		if kind == "" && p.UserID != "" {
			kind = tenantctx.ActorKindSession
		}
		ctx = tenantctx.WithTenantViewer(ctx, tenantctx.TenantViewer{
			OrganizationID: p.OrganizationID,
			UserID:         p.UserID,
			SessionID:      p.SessionID,
			ActorKind:      kind,
			Source:         "notifications",
		})
	}
	if p.Kind != "" && p.Kind != "session" {
		return publishing.ErrForbidden
	}
	roles := []string{"owner", "admin", "creator", "approver", "publisher", "writer_publisher", "viewer", "member"}
	if admin {
		roles = []string{"owner", "admin"}
	}
	return s.auth.AuthorizeRole(ctx, p.OrganizationID, p.UserID, p.SessionID, roles...)
}

func defaultPolicy() Policy {
	p := Policy{Availability: &Channels{InApp: true, Email: true, Slack: true}, Events: map[string]Channels{}, Generation: 1, SocialSetSlackChannels: map[string]SlackDestination{}}
	for _, d := range activity.Catalogue {
		p.Events[d.ID] = Channels{InApp: true, Email: d.EmailDefault, Slack: d.ID == "post.published"}
	}
	return p
}
func defaultPreferences() Preferences {
	p := Preferences{Events: map[string]Channels{}, Generation: 1, SocialSets: map[string]map[string]bool{}, SocialSetChannels: SocialSetChannels{}}
	enabled := true
	p.SlackEnabled = &enabled
	for _, d := range activity.Catalogue {
		p.Events[d.ID] = Channels{InApp: true, Email: true}
	}
	return p
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func policy(ctx context.Context, db queryer, org string) (Policy, error) {
	p := defaultPolicy()
	var raw, available, setChannels []byte
	err := db.QueryRowContext(ctx, `SELECT events,availability,generation,slack_connection_id,slack_channel_id,slack_channel_name,social_set_slack_channels FROM platform_notification_policy WHERE "organizationId"=$1`, org).
		Scan(&raw, &available, &p.Generation, &p.SlackConnectionID, &p.SlackChannelID, &p.SlackChannelName, &setChannels)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(available, p.Availability); err != nil {
		return p, err
	}
	if err = json.Unmarshal(setChannels, &p.SocialSetSlackChannels); err != nil {
		return p, err
	}
	var overrides map[string]Channels
	if err = json.Unmarshal(raw, &overrides); err != nil {
		return p, err
	}
	for k, v := range overrides {
		p.Events[k] = v
	}
	return p, nil
}
func preferences(ctx context.Context, db queryer, org, user string) (Preferences, error) {
	p := defaultPreferences()
	var raw, sets, setChannels []byte
	err := db.QueryRowContext(ctx, `SELECT events,generation,social_sets,social_set_channels,slack_enabled FROM platform_notification_preference WHERE "organizationId"=$1 AND "userId"=$2`, org, user).Scan(&raw, &p.Generation, &sets, &setChannels, p.SlackEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err = applyPreferenceRow(&p, raw, sets, setChannels); err != nil {
		return p, err
	}
	return p, nil
}

func applyPreferenceRow(p *Preferences, raw, sets, setChannels []byte) error {
	var overrides map[string]Channels
	if err := json.Unmarshal(raw, &overrides); err != nil {
		return err
	}
	for k, v := range overrides {
		p.Events[k] = v
	}
	if len(sets) > 0 {
		if err := json.Unmarshal(sets, &p.SocialSets); err != nil {
			return err
		}
	}
	return json.Unmarshal(setChannels, &p.SocialSetChannels)
}

func preferencesBatch(ctx context.Context, db queryer, org string, users []string) (map[string]Preferences, error) {
	out := make(map[string]Preferences, len(users))
	if len(users) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT "userId",events,generation,social_sets,social_set_channels,slack_enabled FROM platform_notification_preference WHERE "organizationId"=$1 AND "userId"=ANY($2)`, org, users)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var userID string
		var raw, sets, setChannels []byte
		p := defaultPreferences()
		if err = rows.Scan(&userID, &raw, &p.Generation, &sets, &setChannels, p.SlackEnabled); err != nil {
			return nil, err
		}
		if err = applyPreferenceRow(&p, raw, sets, setChannels); err != nil {
			return nil, err
		}
		out[userID] = p
	}
	return out, rows.Err()
}

// emailWanted reads the person's email master switch (RFC 024); off, no
// notification email reaches them in any workspace.
func emailWanted(ctx context.Context, db queryer, user string) (bool, error) {
	prefs, err := userEmailPrefs(ctx, db, user)
	return prefs.EmailNotifications, err
}

func userEmailPrefs(ctx context.Context, db queryer, user string) (UserEmailPreferences, error) {
	prefs := defaultUserEmailPrefs()
	err := db.QueryRowContext(ctx, `SELECT "emailNotifications","postFailureAlerts","postSummaryEmails" FROM user_preference WHERE "userId"=$1`, user).
		Scan(&prefs.EmailNotifications, &prefs.PostFailureAlerts, &prefs.PostSummaryEmails)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultUserEmailPrefs(), nil
	}
	return prefs, err
}

func userEmailPrefsBatch(ctx context.Context, db queryer, users []string) (map[string]UserEmailPreferences, error) {
	out := make(map[string]UserEmailPreferences, len(users))
	if len(users) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT "userId","emailNotifications","postFailureAlerts","postSummaryEmails" FROM user_preference WHERE "userId"=ANY($1)`, users)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var userID string
		prefs := defaultUserEmailPrefs()
		if err = rows.Scan(&userID, &prefs.EmailNotifications, &prefs.PostFailureAlerts, &prefs.PostSummaryEmails); err != nil {
			return nil, err
		}
		out[userID] = prefs
	}
	return out, rows.Err()
}

func personalSlackBatch(ctx context.Context, db queryer, org string, users []string) (map[string]*SlackConnection, error) {
	out := make(map[string]*SlackConnection, len(users))
	if len(users) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT c."userId",c.id,c.slack_user_id,i.team_id,i.team_name,i.app_id,i.health,i.scopes FROM platform_slack_personal_connection c JOIN platform_slack_installation i ON i.id=c.installation_id JOIN member m ON m.id=c.member_id AND m."organizationId"=c."organizationId" AND m."userId"=c."userId" WHERE c."organizationId"=$1 AND c."userId"=ANY($2)`, org, users)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var userID string
		var c SlackConnection
		var raw []byte
		if err = rows.Scan(&userID, &c.ID, &c.SlackUserID, &c.TeamID, &c.TeamName, &c.AppID, &c.Health, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &c.Scopes); err != nil {
			return nil, err
		}
		conn := c
		out[userID] = &conn
	}
	return out, rows.Err()
}

// socialSetOf names the social set a resource row belongs to, if any.
func socialSetOf(row map[string]any) string {
	return textValue(row, "socialSetId")
}

// privateSocialSet reports whether a set is private, and to whom. A referenced
// set that is missing, deleted or outside the workspace has no authorized owner.
func privateSocialSet(ctx context.Context, db queryer, org, setID string) (bool, string, error) {
	if setID == "" {
		return false, "", nil
	}
	var visibility string
	var owner sql.NullString
	err := db.QueryRowContext(ctx, `SELECT visibility,"ownerUserId" FROM social_set WHERE id=$1 AND "organizationId"=$2 AND "deletedAt" IS NULL`, setID, org).Scan(&visibility, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		return true, "", nil
	}
	return visibility == "PRIVATE", owner.String, err
}
func (s *Service) Settings(ctx context.Context, p Principal) (*Settings, error) {
	if err := s.Authorize(ctx, p, false); err != nil {
		return nil, err
	}
	pol, err := policy(ctx, s.DB, p.OrganizationID)
	if err != nil {
		return nil, err
	}
	pref, err := preferences(ctx, s.DB, p.OrganizationID, p.UserID)
	if err != nil {
		return nil, err
	}
	connections, err := s.Connections(ctx, p.OrganizationID)
	if err != nil {
		return nil, err
	}
	personal, err := personalSlack(ctx, s.DB, p.OrganizationID, p.UserID)
	if err != nil {
		return nil, err
	}
	emailPrefs, err := userEmailPrefs(ctx, s.DB, p.UserID)
	if err != nil {
		return nil, err
	}
	_, keyErr := encryptionKey("PLATFORM_NOTIFICATION_ENCRYPTION_KEY")
	available := emailConfigured() && keyErr == nil
	return &Settings{PersonalSlack: personal, Catalogue: activity.Catalogue, Policy: pol, Preferences: pref, CanManage: s.Authorize(ctx, p, true) == nil, EmailAvailable: available, SlackAvailable: s.slackConfigured(), Connections: connections, Effective: effectiveSettings(pol, pref, available, emailPrefs, connections, personal)}, nil
}
func validEvents(events map[string]Channels, personal bool) bool {
	if len(events) > len(activity.Catalogue) {
		return false
	}
	for k, v := range events {
		d, ok := activity.Lookup(k)
		if !ok || !personal && d.Restricted && v.Slack {
			return false
		}
	}
	return true
}
func (s *Service) SavePolicy(ctx context.Context, p Principal, input Policy) (*Settings, error) {
	if err := s.Authorize(ctx, p, true); err != nil {
		return nil, err
	}
	if !validEvents(input.Events, false) {
		return nil, ErrInvalid
	}
	// Older clients omit this additive field; keep their existing routes.
	if input.SocialSetSlackChannels == nil {
		current, err := policy(ctx, s.DB, p.OrganizationID)
		if err != nil {
			return nil, err
		}
		input.SocialSetSlackChannels = current.SocialSetSlackChannels
	}
	if len(input.SocialSetSlackChannels) > 100 {
		return nil, ErrInvalid
	}
	for id, destination := range input.SocialSetSlackChannels {
		if !socialSetIDPattern.MatchString(id) {
			return nil, ErrInvalid
		}
		if destination.ChannelID != "" {
			channel, err := s.ValidateChannel(ctx, p.OrganizationID, input.SlackConnectionID, destination.ChannelID)
			if err != nil {
				return nil, err
			}
			destination.ChannelName = channel.Name
		} else {
			destination.ChannelName = ""
		}
		input.SocialSetSlackChannels[id] = destination
	}
	if input.SlackChannelID != "" {
		ch, err := s.ValidateChannel(ctx, p.OrganizationID, input.SlackConnectionID, input.SlackChannelID)
		if err != nil {
			return nil, err
		}
		input.SlackChannelName = ch.Name
	} else {
		input.SlackChannelName = ""
		if input.SlackConnectionID != "" {
			if _, err := s.Token(ctx, p.OrganizationID, input.SlackConnectionID); err != nil {
				return nil, err
			}
		}
	}
	raw, _ := json.Marshal(input.Events)
	if input.Availability == nil {
		input.Availability = &Channels{InApp: true, Email: true, Slack: true}
	}
	available, _ := json.Marshal(input.Availability)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockSessionMember(ctx, tx, p, true); err != nil {
		return nil, err
	}
	for id := range input.SocialSetSlackChannels {
		var found string
		if err = tx.QueryRowContext(ctx, `SELECT id FROM social_set WHERE id=$1 AND "organizationId"=$2 AND visibility='WORKSPACE' AND "deletedAt" IS NULL FOR SHARE`, id, p.OrganizationID).Scan(&found); errors.Is(err, sql.ErrNoRows) {
			return nil, publishing.ErrNotFound
		} else if err != nil {
			return nil, err
		}
	}
	if input.SocialSetSlackChannels == nil {
		input.SocialSetSlackChannels = map[string]SlackDestination{}
	}
	setChannels, _ := json.Marshal(input.SocialSetSlackChannels)
	_, err = tx.ExecContext(ctx, `INSERT INTO platform_notification_policy ("organizationId",events,slack_connection_id,slack_channel_id,slack_channel_name,generation,availability,social_set_slack_channels) VALUES ($1,$2,$3,$4,$5,2,$6,$7)
	 ON CONFLICT ("organizationId") DO UPDATE SET availability=EXCLUDED.availability,events=EXCLUDED.events,slack_connection_id=EXCLUDED.slack_connection_id,slack_channel_id=EXCLUDED.slack_channel_id,slack_channel_name=EXCLUDED.slack_channel_name,social_set_slack_channels=EXCLUDED.social_set_slack_channels,generation=platform_notification_policy.generation+1,enabled_at=now(),updated_at=now()`, p.OrganizationID, raw, input.SlackConnectionID, input.SlackChannelID, input.SlackChannelName, available, setChannels)
	if err != nil {
		return nil, err
	}
	if err = audit(ctx, tx, p, "notification.policy_updated", p.OrganizationID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return s.Settings(ctx, p)
}
func (s *Service) SavePreferences(ctx context.Context, p Principal, input Preferences) (*Settings, error) {
	if err := s.Authorize(ctx, p, false); err != nil {
		return nil, err
	}
	if !validEvents(input.Events, true) || !validSocialSetPreferences(input.SocialSets) || !validSocialSetChannels(input.SocialSetChannels) {
		return nil, ErrInvalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockSessionMember(ctx, tx, p, false); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "notification-preferences:"+p.OrganizationID+":"+p.UserID); err != nil {
		return nil, err
	}
	current, err := preferences(ctx, tx, p.OrganizationID, p.UserID)
	if err != nil {
		return nil, err
	}
	if input.Generation != current.Generation {
		return nil, publishing.ErrConflict
	}
	if input.SlackEnabled == nil {
		input.SlackEnabled = current.SlackEnabled
	}
	if input.SocialSetChannels == nil {
		input.SocialSetChannels = current.SocialSetChannels
	}
	if input.SocialSets == nil {
		input.SocialSets = current.SocialSets
	}
	if err = validatePreferenceSets(ctx, tx, p, current, input); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(input.Events)
	if input.SocialSets == nil {
		input.SocialSets = map[string]map[string]bool{}
	}
	sets, _ := json.Marshal(input.SocialSets)
	setChannels, _ := json.Marshal(input.SocialSetChannels)
	_, err = tx.ExecContext(ctx, `INSERT INTO platform_notification_preference(id,"organizationId","userId",events,generation,social_sets,social_set_channels,slack_enabled) VALUES($1,$2,$3,$4,2,$5,$6,$7)
	ON CONFLICT("organizationId","userId") DO UPDATE SET events=EXCLUDED.events,social_sets=EXCLUDED.social_sets,social_set_channels=EXCLUDED.social_set_channels,slack_enabled=EXCLUDED.slack_enabled,generation=platform_notification_preference.generation+1,updated_at=now()`, cuid.New(), p.OrganizationID, p.UserID, raw, sets, setChannels, *input.SlackEnabled)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return s.Settings(ctx, p)
}
func audit(ctx context.Context, tx *sql.Tx, p Principal, action, id string) error {
	auditID := cuid.New()
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_log(id,"organizationId","requestId","actorType","actorUserId","actorDisplay",action,outcome,"entityType","entityId",metadata,"searchText") VALUES($1,$2,$1,'USER',NULLIF($3,''),'workspace member',$4,'SUCCEEDED','notification',$5,'{}',$4)`, auditID, p.OrganizationID, p.UserID, action, id)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM audit_drain WHERE "organizationId"=$1 AND enabled`, p.OrganizationID)
	if err != nil {
		return err
	}
	var drains []string
	for rows.Next() {
		var drain string
		if err = rows.Scan(&drain); err != nil {
			rows.Close()
			return err
		}
		drains = append(drains, drain)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(drains) == 0 {
		return err
	}
	outbox := cuid.New()
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_outbox(id,"auditLogId") VALUES($1,$2)`, outbox, auditID); err != nil {
		return err
	}
	for _, drain := range drains {
		if _, err = tx.ExecContext(ctx, `INSERT INTO audit_drain_delivery(id,"drainId","outboxId","updatedAt") VALUES($1,$2,$3,now())`, cuid.New(), drain, outbox); err != nil {
			return err
		}
	}
	return nil
}

var resourceTables = map[string]string{"frontend_source": "frontend_source", "frontend_activation": "frontend_activation", "campaign": "campaign", "release": "release", "source_change": "source_change", "source_app": "source_app", "deployment_event": "deployment_event", "asset": "asset", "creative_variant": "creative_variant", "release_spec": "release_spec", "campaign_plan": "campaign_plan", "launch_run": "launch_run", "content_draft": "content_draft", "store_review": "store_review", "product_surface": "product_surface", "scheduled_post": "scheduled_post", "project": "project", "release_automation_run": "release_automation_run"}

func (s *Service) resource(ctx context.Context, org, user, kind, id string) (bool, map[string]any, error) {
	role, err := s.resourceRole(ctx, org, user)
	if err != nil || role == "" {
		return false, nil, err
	}
	return s.resourceForRole(ctx, org, user, role, kind, id, nil)
}

// resourceRole is the recipient's role, or "" when they can see nothing in the workspace.
func (s *Service) resourceRole(ctx context.Context, org, user string) (string, error) {
	var role string
	err := s.DB.QueryRowContext(ctx, `SELECT m.role FROM member m JOIN "user" u ON u.id=m."userId" WHERE m."organizationId"=$1 AND m."userId"=$2 AND COALESCE(u.banned,false)=false AND NOT EXISTS(SELECT 1 FROM workspace_deletion WHERE "organizationId"=$1 AND status<>'CANCELLED')`, org, user).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return role, err
}

// resourceReads answers a feed page's or fanout's resource rows and social sets
// from a few batched queries. A nil value, or anything it did not load, reads the database.
type resourceReads struct {
	rows             map[string]map[string][]byte      // table, then id: the row, absent when missing
	sets             map[string]*feedSet               // id: the set, nil when missing or deleted
	conns            map[string]map[string]*connRecord // table, then id: connection owner & set
	releaseCampaigns map[string]string                 // releaseId -> latest campaignId
	memberIDs        map[string]string                 // userId -> memberId
}

type feedSet struct{ name, visibility, owner string }
type connRecord struct{ owner, setID string }

// loadResourceReads reads every table row and social set the items reference.
func loadResourceReads(ctx context.Context, db queryer, org string, items []Item) (*resourceReads, error) {
	reads := &resourceReads{
		rows:             map[string]map[string][]byte{},
		sets:             map[string]*feedSet{},
		conns:            map[string]map[string]*connRecord{},
		releaseCampaigns: map[string]string{},
	}
	ids := map[string][]string{}
	connIDs := map[string][]string{}
	for _, item := range items {
		if item.resourceType == "integration_connection" || item.resourceType == "channel_connection" {
			connIDs[item.resourceType] = append(connIDs[item.resourceType], item.resourceID)
			continue
		}
		if table, ok := resourceTables[item.resourceType]; ok {
			ids[table] = append(ids[table], item.resourceID)
		}
	}
	setIDs := []string{}
	releaseIDs := []string{}
	for table, tableIDs := range ids {
		reads.rows[table] = map[string][]byte{}
		rows, err := db.QueryContext(ctx, `SELECT id, to_jsonb(r) - 'document' FROM `+table+` r WHERE id = ANY($1) AND "organizationId"=$2`, tableIDs, org)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var raw []byte
			if err = rows.Scan(&id, &raw); err != nil {
				rows.Close()
				return nil, err
			}
			reads.rows[table][id] = raw
			var row map[string]any
			if json.Unmarshal(raw, &row) == nil {
				if sid := socialSetOf(row); sid != "" {
					setIDs = append(setIDs, sid)
				}
				if table == "release_spec" {
					if rid := textValue(row, "releaseId"); rid != "" {
						releaseIDs = append(releaseIDs, rid)
					}
				}
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	for table, tableIDs := range connIDs {
		reads.conns[table] = map[string]*connRecord{}
		rows, err := db.QueryContext(ctx, `SELECT id, "createdByUserId", COALESCE(to_jsonb(c)->>'socialSetId','') FROM `+table+` c WHERE id = ANY($1) AND "organizationId"=$2`, tableIDs, org)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, setID string
			var owner sql.NullString
			if err = rows.Scan(&id, &owner, &setID); err != nil {
				rows.Close()
				return nil, err
			}
			reads.conns[table][id] = &connRecord{owner: owner.String, setID: setID}
			if setID != "" {
				setIDs = append(setIDs, setID)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	if len(releaseIDs) > 0 {
		for _, rid := range releaseIDs {
			reads.releaseCampaigns[rid] = ""
		}
		rows, err := db.QueryContext(ctx, `SELECT DISTINCT ON ("releaseId") "releaseId", id FROM campaign WHERE "organizationId"=$1 AND "releaseId" = ANY($2) ORDER BY "releaseId", "createdAt" DESC, id DESC`, org, releaseIDs)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rid, cid string
			if err = rows.Scan(&rid, &cid); err != nil {
				rows.Close()
				return nil, err
			}
			reads.releaseCampaigns[rid] = cid
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	for _, item := range items {
		if item.sourceSocialSetID != "" {
			setIDs = append(setIDs, item.sourceSocialSetID)
		}
	}
	if len(setIDs) == 0 {
		return reads, nil
	}
	for _, id := range setIDs {
		reads.sets[id] = nil
	}
	rows, err := db.QueryContext(ctx, `SELECT id, name, visibility, COALESCE("ownerUserId",'') FROM social_set WHERE id = ANY($1) AND "organizationId"=$2 AND "deletedAt" IS NULL`, setIDs, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var set feedSet
		if err = rows.Scan(&id, &set.name, &set.visibility, &set.owner); err != nil {
			return nil, err
		}
		reads.sets[id] = &set
	}
	return reads, rows.Err()
}

// row is a resource row as JSON, or found=false when it does not exist in org.
func (r *resourceReads) row(ctx context.Context, db queryer, table, id, org string) ([]byte, bool, error) {
	if r != nil {
		if byID, ok := r.rows[table]; ok {
			raw, found := byID[id]
			return raw, found, nil
		}
	}
	var raw []byte
	// A project's document can be a megabyte, and no caller reads it.
	err := db.QueryRowContext(ctx, `SELECT to_jsonb(r) - 'document' FROM `+table+` r WHERE id=$1 AND "organizationId"=$2`, id, org).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return raw, err == nil, err
}

// privateSet is privateSocialSet, answered from the loaded sets when it can be.
func (r *resourceReads) privateSet(ctx context.Context, db queryer, org, setID string) (bool, string, error) {
	if r != nil && setID != "" {
		if set, loaded := r.sets[setID]; loaded {
			if set == nil {
				return true, "", nil
			}
			return set.visibility == "PRIVATE", set.owner, nil
		}
	}
	return privateSocialSet(ctx, db, org, setID)
}

// sourceSet is sourceSocialSet, answered from the loaded sets when it can be.
func (r *resourceReads) sourceSet(ctx context.Context, db queryer, org, user, id string) (*SourceSocialSet, bool, error) {
	if r != nil && id != "" {
		if set, loaded := r.sets[id]; loaded {
			if set == nil || set.visibility == "PRIVATE" && set.owner != user {
				return nil, false, nil
			}
			return &SourceSocialSet{ID: id, Name: set.name}, true, nil
		}
	}
	return sourceSocialSet(ctx, db, org, user, id)
}

// resourceForRole applies resource's rules for a role resourceRole already read.
// reads may be nil; a feed page passes the rows and sets it loaded in batches.
func (s *Service) resourceForRole(ctx context.Context, org, user, role, kind, id string, reads *resourceReads) (bool, map[string]any, error) {
	return s.resourceForRoleDB(ctx, s.DB, org, user, role, kind, id, reads)
}

func (s *Service) resourceForRoleDB(ctx context.Context, db queryer, org, user, role, kind, id string, reads *resourceReads) (bool, map[string]any, error) {
	if kind == "legacy_activity" {
		return true, map[string]any{}, nil
	}
	if kind == "member" && role != "owner" && role != "admin" {
		if reads != nil && reads.memberIDs != nil {
			return reads.memberIDs[user] == id, map[string]any{}, nil
		}
		var owned bool
		err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM member WHERE id=$1 AND "organizationId"=$2 AND "userId"=$3)`, id, org, user).Scan(&owned)
		return owned, map[string]any{}, err
	}
	if kind == "integration_connection" || kind == "channel_connection" {
		var owner, setID string
		if reads != nil && reads.conns[kind] != nil {
			rec, found := reads.conns[kind][id]
			if !found {
				return false, nil, nil
			}
			owner, setID = rec.owner, rec.setID
		} else {
			var ownerNull sql.NullString
			err := db.QueryRowContext(ctx, `SELECT "createdByUserId",COALESCE(to_jsonb(c)->>'socialSetId','') FROM `+kind+` c WHERE id=$1 AND "organizationId"=$2`, id, org).Scan(&ownerNull, &setID)
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil, nil
			}
			if err != nil {
				return false, nil, err
			}
			owner = ownerNull.String
		}
		if private, setOwner, err := reads.privateSet(ctx, db, org, setID); err != nil || private && setOwner != user {
			return false, nil, err
		}
		return role == "owner" || role == "admin" || owner == user, map[string]any{"createdByUserId": owner, "socialSetId": setID}, nil
	}
	if slices.Contains([]string{"member", "invitation", "organization", "workspace"}, kind) {
		return role == "owner" || role == "admin", map[string]any{}, nil
	}
	table, ok := resourceTables[kind]
	if !ok {
		return false, nil, nil
	}
	raw, found, err := reads.row(ctx, db, table, id, org)
	if err != nil || !found {
		return false, nil, err
	}
	var row map[string]any
	if err = json.Unmarshal(raw, &row); err != nil {
		return false, nil, err
	}
	if row["deletedAt"] != nil || row["status"] == "DELETED" {
		return false, row, nil
	}
	// A private social set's drafts and posts are its owner's alone (RFC 024).
	if private, owner, err := reads.privateSet(ctx, db, org, socialSetOf(row)); err != nil {
		return false, nil, err
	} else if private && owner != user {
		return false, row, nil
	}
	if kind == "release_spec" {
		releaseID := textValue(row, "releaseId")
		if reads != nil {
			if cid, ok := reads.releaseCampaigns[releaseID]; ok {
				row["campaignId"] = cid
				return true, row, nil
			}
		}
		var campaignID string
		err = db.QueryRowContext(ctx, `SELECT id FROM campaign WHERE "organizationId"=$1 AND "releaseId"=$2 ORDER BY "createdAt" DESC,id DESC LIMIT 1`, org, releaseID).Scan(&campaignID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, nil, err
		}
		row["campaignId"] = campaignID
	}
	return true, row, nil
}
func href(kind, id string, row map[string]any) string {
	id = url.PathEscape(id)
	switch kind {
	case "legacy_activity":
		return ""
	case "campaign":
		return "/campaigns/" + id + "/copy"
	case "release":
		return "/releases/" + id
	case "frontend_source":
		return "/workflows/deployments?source=" + url.QueryEscape(id)
	case "frontend_activation":
		return "/workflows/deployments?source=" + url.QueryEscape(textValue(row, "sourceId"))
	case "release_automation_run":
		return "/workflows/runs/" + id
	case "content_draft":
		return "/publish/" + id
	case "scheduled_post":
		if d, _ := row["contentDraftId"].(string); d != "" {
			return "/publish/" + url.PathEscape(d)
		}
		return "/publish/calendar"
	case "launch_run", "campaign_plan", "release_spec", "creative_variant":
		if c, _ := row["campaignId"].(string); c != "" {
			step := ""
			if kind == "creative_variant" {
				step = "/assets"
			}
			if kind == "campaign_plan" {
				step = "/plan"
			}
			if kind == "release_spec" {
				step = "/spec"
			}
			return "/campaigns/" + url.PathEscape(c) + step
		}
		return "/campaigns"
	case "asset":
		return "/library?view=assets"
	case "project", "store_review":
		return "/library"
	case "product_surface", "deployment_event":
		return "/settings/product-pages"
	case "integration_connection", "channel_connection", "source_app":
		return "/settings/integrations"
	case "member", "invitation", "organization", "workspace":
		return "/settings/members"
	default:
		return "/product/release-intake"
	}
}
func appURL(path string) string {
	u, err := url.Parse(os.Getenv("BETTER_AUTH_URL"))
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return ""
	}
	target, err := url.ParseRequestURI(path)
	if err != nil || target.Host != "" || target.Scheme != "" {
		return ""
	}
	u.Path, u.RawPath, u.RawQuery, u.Fragment = target.Path, target.RawPath, target.RawQuery, ""
	return u.String()
}
func textValue(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func invalid(message string) error                { return fmt.Errorf("%w: %s", ErrInvalid, message) }

// socialSetIDPattern is a social set's ID.
var socialSetIDPattern = regexp.MustCompile(`^[a-z0-9]{10,32}$`)

// validSocialSetPreferences checks per-set choices: set IDs and catalogue kinds.
func validSocialSetPreferences(sets map[string]map[string]bool) bool {
	if len(sets) > 200 {
		return false
	}
	for id, kinds := range sets {
		if !socialSetIDPattern.MatchString(id) {
			return false
		}
		for kind := range kinds {
			if _, ok := activity.Lookup(kind); !ok {
				return false
			}
		}
	}
	return true
}
