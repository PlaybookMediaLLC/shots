package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/captureattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/capturejob"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/capturerecipe"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/deploymentevent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/githubinstallation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/outboxevent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformappconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformenvironmentprofile"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/predicate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/productsurface"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/sourceapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/surfacecapture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/activity"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/sessionstate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/webhooks"
	"github.com/lucsky/cuid"
)

const (
	// EventCaptureJobDispatch and EventCaptureConnectionFinish start durable
	// capture work; their payloads hold only IDs.
	EventCaptureJobDispatch      = "capture_job.dispatch"
	EventCaptureConnectionFinish = "capture_connection.finish"

	captureLease        = 5 * time.Minute
	captureRunKeepAlive = 3 * time.Minute
	captureJobDeadline  = 30 * time.Minute
	// A person may take days to reconnect; no browser or lease waits for them.
	captureAuthDeadline = 7 * 24 * time.Hour
	// Default per-workspace and global concurrent browser capture limits.
	defaultCaptureTenantLimit = 3
	defaultCaptureGlobalLimit = 10
	captureMaxBackoff         = 2 * time.Minute
)

func captureTenantLimit() int {
	if raw := strings.TrimSpace(os.Getenv("PLATFORM_CAPTURE_TENANT_CONCURRENCY")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 20 {
			return n
		}
	}
	return defaultCaptureTenantLimit
}

func captureGlobalLimit() int {
	if raw := strings.TrimSpace(os.Getenv("PLATFORM_CAPTURE_GLOBAL_CONCURRENCY")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 200 {
			return n
		}
	}
	return defaultCaptureGlobalLimit
}

func captureOutbox(ctx context.Context, tx *ent.Tx, org, kind, aggregateType, id, key string) error {
	return tx.OutboxEvent.Create().SetID(cuid.New()).SetOrganizationID(org).SetType(kind).SetAggregateType(aggregateType).SetAggregateID(id).
		SetPayload(map[string]any{"id": id}).SetIdempotencyKey(kind + ":" + id + ":" + key).Exec(ctx)
}

// captureOutboxIfAbsent inserts a cooldown-deduplicated outbox row without
// aborting the enclosing PostgreSQL transaction (25P02) on duplicate keys.
func captureOutboxIfAbsent(ctx context.Context, tx *ent.Tx, org, kind, aggregateType, id, key string) (bool, error) {
	idem := kind + ":" + id + ":" + key
	exists, err := tx.OutboxEvent.Query().Where(outboxevent.IdempotencyKey(idem)).Exist(ctx)
	if err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}
	if _, spErr := tx.PlatformExec(ctx, `SAVEPOINT capture_outbox_idem`); spErr != nil {
		return false, spErr
	}
	err = captureOutbox(ctx, tx, org, kind, aggregateType, id, key)
	if err != nil {
		_, _ = tx.PlatformExec(ctx, `ROLLBACK TO SAVEPOINT capture_outbox_idem`)
		_, _ = tx.PlatformExec(ctx, `RELEASE SAVEPOINT capture_outbox_idem`)
		if ent.IsConstraintError(err) {
			return false, nil
		}
		return false, err
	}
	_, _ = tx.PlatformExec(ctx, `RELEASE SAVEPOINT capture_outbox_idem`)
	return true, nil
}

func (c *Configuration) dispatchCaptureJob(ctx context.Context, org, id string) error {
	if c.captureDispatcher == nil {
		return ErrAuthenticatedCaptureUnavailable
	}
	job, err := c.client.CaptureJob.Query().Where(capturejob.ID(id), capturejob.OrganizationID(org)).Only(ctx)
	if ent.IsNotFound(err) {
		return ErrNotEligible
	}
	if err != nil {
		return err
	}
	return c.captureDispatcher.StartCaptureJob(ctx, org, id, job.ResumeCount)
}

func (c *Configuration) dispatchCaptureConnection(ctx context.Context, org, id string) error {
	if c.captureDispatcher == nil {
		return ErrAuthenticatedCaptureUnavailable
	}
	return c.captureDispatcher.StartCaptureConnection(ctx, org, id)
}

// CaptureAttemptRecord exposes no session identifiers, URLs, account data or runner IDs.
type CaptureAttemptRecord struct {
	AttemptNumber int                          `json:"attemptNumber"`
	Provider      string                       `json:"provider"`
	Status        string                       `json:"status"`
	FailureStage  *captureattempt.FailureStage `json:"failureStage"`
	FailureCode   *string                      `json:"failureCode"`
	CacheHit      bool                         `json:"cacheHit"`
}

// CaptureJobRecord is a job's status: IDs and safe codes, no browser state.
type CaptureJobRecord struct {
	ID                string                 `json:"id"`
	RecipeID          string                 `json:"recipeId"`
	RecipeVersion     int                    `json:"recipeVersion"`
	Kind              string                 `json:"kind"`
	Phase             string                 `json:"phase"`
	SurfaceID         *string                `json:"surfaceId"`
	ConnectionID      *string                `json:"connectionId"`
	DeploymentEventID *string                `json:"deploymentEventId"`
	ExpectedRevision  *string                `json:"expectedRevision"`
	SurfaceCaptureID  *string                `json:"surfaceCaptureId"`
	AssetID           *string                `json:"assetId"`
	FailureCode       *string                `json:"failureCode"`
	AttemptHistory    []CaptureAttemptRecord `json:"attemptHistory,omitempty"`
	Attempts          int                    `json:"attempts"`
	CreatedAt         time.Time              `json:"createdAt"`
	UpdatedAt         time.Time              `json:"updatedAt"`
	// ReleaseChange is what a release-matched capture was steered to show.
	ReleaseChange *string `json:"releaseChange"`
	// NavigationActions is the newest attempt's AI path: control kinds and paths.
	NavigationActions []map[string]string `json:"navigationActions,omitempty"`
	// FocusBox is where the first marker sat in the captured viewport (0-1 fractions).
	FocusBox map[string]float64 `json:"focusBox,omitempty"`
	// SequenceAssetIDs lists ordered assets for multi-shot sequence captures (before -> interaction -> final).
	SequenceAssetIDs []string `json:"sequenceAssetIds,omitempty"`
	// TargetOriginOverride records a validated ephemeral PR preview origin when used.
	TargetOriginOverride *string `json:"targetOriginOverride,omitempty"`
	// MotionClipAssetID links an optional server-rendered branded MP4 launch clip.
	MotionClipAssetID *string `json:"motionClipAssetId,omitempty"`
}

func validCaptureRunnerFailure(code browser.Code) bool {
	switch code {
	case browser.NeedsAuth, browser.SignInIncomplete, browser.SessionRestoreFailed, browser.WrongAccount,
		browser.WaitingForDeployment, browser.DeploymentUnverified, browser.MarkerMissing, browser.ForbiddenView,
		browser.MaskMissing, browser.OriginRefused, browser.RecipeInvalid, browser.ImageInvalid, browser.PageFailed,
		browser.ProviderUnavailable, browser.NavigationUnavailable, browser.NavigationUnconfigured, browser.NavigationFailed,
		browser.NavigationInvalid, browser.NavigationLimit, browser.NavigationBudget, browser.NavigationRetryLimit, browser.CaptureUnverified:
		return true
	}
	return false
}

// Legacy private runners could send arbitrary text, including signed URLs.
// Filter stored diagnostics on read as well as new runner results on write.
func publicCaptureFailure(code *string) *string {
	if code == nil || validCaptureRunnerFailure(browser.Code(*code)) {
		return code
	}
	switch *code {
	case string(browser.StorageLimit), captureSuperseded, "cancelled", "deadline_exceeded",
		"connection_missing", "connection_revoked", "stale_authorization", "fenced", "fenced_by_write_lease",
		"lease_expired", "workspace_unavailable", "surface_missing", "recipe_missing", "recipe_archived",
		"deployment_missing", "source_inactive", "installation_suspended", "installation_deleted":
		return code
	}
	return nil
}

func captureJobRecord(row *ent.CaptureJob) CaptureJobRecord {
	return CaptureJobRecord{ID: row.ID, RecipeID: row.RecipeID, RecipeVersion: row.RecipeVersion, Kind: string(row.Kind), Phase: string(row.Phase), SurfaceID: row.SurfaceID, ConnectionID: row.AppConnectionID,
		DeploymentEventID: row.DeploymentEventID, ExpectedRevision: row.ExpectedRevision, SurfaceCaptureID: row.SurfaceCaptureID, AssetID: row.AssetID, FailureCode: publicCaptureFailure(row.FailureCode), Attempts: row.Attempts, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		ReleaseChange: row.ObjectiveEvidence, SequenceAssetIDs: row.SequenceAssetIds, TargetOriginOverride: row.TargetOriginOverride, MotionClipAssetID: row.MotionClipAssetID}
}

// withNavigation adds each job's newest recorded AI navigation path and focus box.
func (c *Configuration) withNavigation(ctx context.Context, org string, records []CaptureJobRecord) error {
	ids := make([]string, 0, len(records))
	for _, record := range records {
		ids = append(ids, record.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	attempts, err := c.client.CaptureAttempt.Query().Where(
		captureattempt.OrganizationID(org),
		captureattempt.CaptureJobIDIn(ids...),
	).Select(
		captureattempt.FieldCaptureJobID,
		captureattempt.FieldAttemptNumber,
		captureattempt.FieldProvider,
		captureattempt.FieldStatus,
		captureattempt.FieldFailureCode,
		captureattempt.FieldFailureStage,
		captureattempt.FieldCacheHit,
		captureattempt.FieldNavigationActions,
		captureattempt.FieldFocusBox,
	).Order(ent.Asc(captureattempt.FieldAttemptNumber)).All(ctx)
	if err != nil {
		return err
	}
	history := map[string][]CaptureAttemptRecord{}
	paths := map[string][]map[string]string{}
	focuses := map[string]map[string]float64{}
	for _, attempt := range attempts {
		provider, _, _ := strings.Cut(attempt.Provider, ":")
		if !browser.ValidRuntimeProvider(provider) || provider == "" {
			provider = "unknown"
		}
		history[attempt.CaptureJobID] = append(history[attempt.CaptureJobID], CaptureAttemptRecord{
			AttemptNumber: attempt.AttemptNumber, Provider: provider, Status: string(attempt.Status),
			FailureStage: attempt.FailureStage, FailureCode: publicCaptureFailure(attempt.FailureCode), CacheHit: attempt.CacheHit,
		})
		if len(attempt.NavigationActions) > 0 {
			paths[attempt.CaptureJobID] = attempt.NavigationActions
		}
		if len(attempt.FocusBox) > 0 {
			focuses[attempt.CaptureJobID] = attempt.FocusBox
		}
	}
	for i := range records {
		records[i].AttemptHistory = history[records[i].ID]
		records[i].NavigationActions = paths[records[i].ID]
		records[i].FocusBox = focuses[records[i].ID]
	}
	return nil
}

func decodeCaptureRecipe(row *ent.CaptureRecipe) (browser.Recipe, error) {
	var recipe browser.Recipe
	body, err := json.Marshal(row.Definition)
	if err != nil {
		return recipe, err
	}
	return recipe, json.Unmarshal(body, &recipe)
}

// admitCaptureJob is the one way a capture job is created: a test, a person's
// or agent's request, the deployment trigger, and the workflow action all arrive
// here. The same key always finds the same job. Evidence, when set, is the
// release change this job's AI navigation is steered toward.
func admitCaptureJob(ctx context.Context, tx *ent.Tx, actor Actor, recipe *ent.CaptureRecipe, connection *ent.PlatformAppConnection, kind capturejob.Kind, deployment *ent.DeploymentEvent, key string, triggerRunID *string, evidence *string) (*ent.CaptureJob, error) {
	existing, err := tx.CaptureJob.Query().Where(capturejob.OrganizationID(actor.OrganizationID), capturejob.IdempotencyKey(key)).Only(ctx)
	if err == nil {
		return existing, nil
	}
	if !ent.IsNotFound(err) {
		return nil, err
	}
	definition, err := decodeCaptureRecipe(recipe)
	if err != nil {
		return nil, err
	}
	create := tx.CaptureJob.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).SetRecipeID(recipe.ID).SetRecipeVersion(recipe.Version).SetKind(kind).SetIdempotencyKey(key).
		SetNillableSurfaceID(recipe.SurfaceID).SetNillableAppConnectionID(recipe.AppConnectionID).SetConnectionGeneration(connection.Generation).SetNillableRecipeHash(recipe.DefinitionHash).
		SetDeadlineAt(time.Now().UTC().Add(captureJobDeadline)).SetNillableTriggerRunID(triggerRunID).SetNillableObjectiveEvidence(evidence)
	if actor.UserID != "" {
		create.SetRequestedByUserID(actor.UserID)
	}
	unproven, superseded := false, false
	if deployment != nil {
		create.SetDeploymentEventID(deployment.ID)
		// Ephemeral PR preview override: only when the connection's environment profile
		// explicitly opts in AND the preview host matches approved PreviewHostPatterns.
		if deployment.URL != nil && *deployment.URL != "" && connection.EnvironmentProfileID != nil && *connection.EnvironmentProfileID != "" {
			if prof, pErr := tx.PlatformEnvironmentProfile.Query().Where(
				platformenvironmentprofile.ID(*connection.EnvironmentProfileID),
				platformenvironmentprofile.OrganizationID(actor.OrganizationID),
			).Only(ctx); pErr == nil && prof.AllowEphemeralPreviews && len(prof.PreviewHostPatterns) > 0 {
				if parsed, uErr := url.Parse(strings.TrimSpace(*deployment.URL)); uErr == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil && browser.HostApproved(parsed.Hostname(), prof.PreviewHostPatterns) {
					previewOrigin := parsed.Scheme + "://" + parsed.Host
					if capture.PublicPageURL(previewOrigin) {
						create.SetTargetOriginOverride(previewOrigin)
					}
				}
			}
		}
		// A release capture needs the deployed commit to compare the app against.
		if definition.Version != nil {
			if deployment.Sha == nil || *deployment.Sha == "" {
				unproven = true
			} else {
				create.SetExpectedRevision(*deployment.Sha)
			}
		}
		// A deployment arriving after a newer one is admitted already superseded.
		if superseded, err = deploymentSuperseded(ctx, tx.Client(), deployment); err != nil {
			return nil, err
		}
	}
	switch {
	case unproven:
		create.SetPhase(capturejob.PhaseFAILED).SetStatus(capturejob.StatusFAILED).SetFailureCode(string(browser.DeploymentUnverified))
	case superseded:
		create.SetPhase(capturejob.PhaseCANCELLED).SetStatus(capturejob.StatusCANCELLED).SetFailureCode(captureSuperseded)
	}
	job, err := create.Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, publishing.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.capture_job_admitted", "capture_job", job.ID, map[string]any{"kind": string(kind), "recipeVersion": recipe.Version}); err != nil {
		return nil, err
	}
	if deployment != nil && !superseded {
		if err := supersedeCaptureJobs(ctx, tx, recipe, deployment); err != nil {
			return nil, err
		}
	}
	if !unproven && !superseded {
		if err := captureOutbox(ctx, tx, actor.OrganizationID, EventCaptureJobDispatch, "capture_job", job.ID, "0"); err != nil {
			return nil, err
		}
	}
	return job, nil
}

// supersedeCaptureJobs cancels the recipe's jobs still waiting for an older
// deployment of the same source and environment, so a burst of deployments
// leaves one waiting job. A running attempt finishes, and the deployment order
// keeps its image from replacing a newer one. Only deployment jobs are touched.
func supersedeCaptureJobs(ctx context.Context, tx *ent.Tx, recipe *ent.CaptureRecipe, deployment *ent.DeploymentEvent) error {
	versions, err := tx.CaptureRecipe.Query().Where(capturerecipe.OrganizationID(recipe.OrganizationID), capturerecipe.Name(recipe.Name)).IDs(ctx)
	if err != nil {
		return err
	}
	waiting := []predicate.CaptureJob{capturejob.OrganizationID(recipe.OrganizationID), capturejob.KindEQ(capturejob.KindDeployment), capturejob.RecipeIDIn(versions...),
		capturejob.PhaseIn(capturejob.PhaseQUEUED, capturejob.PhaseWAITING_DEPLOYMENT, capturejob.PhaseNEEDS_AUTH), capturejob.DeploymentEventIDNEQ(deployment.ID)}
	deployments, err := tx.CaptureJob.Query().Where(waiting...).Select(capturejob.FieldDeploymentEventID).Strings(ctx)
	if err != nil || len(deployments) == 0 {
		return err
	}
	older, err := tx.DeploymentEvent.Query().Where(deploymentevent.IDIn(deployments...), deploymentevent.SourceAppID(deployment.SourceAppID),
		deploymentevent.Environment(deployment.Environment), deploymentevent.DeployedAtLT(deployment.DeployedAt)).IDs(ctx)
	if err != nil || len(older) == 0 {
		return err
	}
	return tx.CaptureJob.Update().Where(append(waiting, capturejob.DeploymentEventIDIn(older...))...).
		SetPhase(capturejob.PhaseCANCELLED).SetStatus(capturejob.StatusCANCELLED).SetFailureCode(captureSuperseded).Exec(ctx)
}

// cancelSuspendedCaptureJobs stops a suspended source's deployment jobs that have not
// started. Deployment jobs only ever use a connection bound to their source.
func cancelSuspendedCaptureJobs(ctx context.Context, tx *ent.Tx, org, sourceID string) error {
	connections, err := tx.PlatformAppConnection.Query().Where(platformappconnection.OrganizationID(org), platformappconnection.SourceAppID(sourceID)).IDs(ctx)
	if err != nil || len(connections) == 0 {
		return err
	}
	return tx.CaptureJob.Update().Where(capturejob.OrganizationID(org), capturejob.AppConnectionIDIn(connections...), capturejob.KindEQ(capturejob.KindDeployment),
		capturejob.PhaseIn(capturejob.PhaseQUEUED, capturejob.PhaseWAITING_DEPLOYMENT, capturejob.PhaseNEEDS_AUTH)).
		SetPhase(capturejob.PhaseCANCELLED).SetStatus(capturejob.StatusCANCELLED).SetFailureCode("installation_suspended").Exec(ctx)
}

// CaptureJobRequest asks for a capture now. Source and SourceID name an agent
// run, the same attribution a public capture records.
type CaptureJobRequest struct {
	Test     bool    `json:"test"`
	Source   string  `json:"source"`
	SourceID *string `json:"sourceId"`
}

// RequestCaptureJob runs a recipe now. A test may use a draft and never replaces
// the surface's current image; any other capture needs an active recipe.
func (c *Configuration) RequestCaptureJob(ctx context.Context, actor Actor, recipeID string, request CaptureJobRequest) (*CaptureJobRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if (request.Source != "" && request.Source != "manual" && request.Source != "agent") || (request.SourceID != nil && (*request.SourceID == "" || utf8.RuneCountInString(*request.SourceID) > 128)) {
		return nil, ErrInvalidInput
	}
	test := request.Test
	var err error
	if test {
		err = c.authorizeAutomationAdmin(ctx, actor)
	} else {
		err = c.authorizeRoles(ctx, actor, launchEditRoles...)
	}
	if err != nil {
		return nil, err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	recipe, err := tx.CaptureRecipe.Query().Where(capturerecipe.ID(recipeID), capturerecipe.OrganizationID(actor.OrganizationID), capturerecipe.AppConnectionIDNotNil()).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	kind := capturejob.KindManual
	if request.Source == "agent" {
		kind = capturejob.KindAgent
	}
	if test {
		kind = capturejob.KindTest
	}
	if recipe.Status == capturerecipe.StatusARCHIVED || (!test && recipe.Status != capturerecipe.StatusACTIVE) {
		return nil, publishing.ErrInvalidState
	}
	connection, err := tx.PlatformAppConnection.Query().Where(platformappconnection.ID(*recipe.AppConnectionID), platformappconnection.OrganizationID(actor.OrganizationID)).Only(ctx)
	if err != nil {
		return nil, err
	}
	if connection.Status == platformappconnection.StatusREVOKED {
		return nil, publishing.ErrInvalidState
	}
	job, err := admitCaptureJob(ctx, tx, actor, recipe, connection, kind, nil, string(kind)+":"+recipe.ID+":"+cuid.New(), request.SourceID, nil)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	record := captureJobRecord(job)
	return &record, nil
}

// activeRecipeVersion finds the version a workflow's recipe runs now. An owner
// activating a newer tested version replaces the one a workflow names; archiving
// leaves none, which stops the workflow. Each job still pins its version's exact
// bytes when it is admitted.
func activeRecipeVersion(ctx context.Context, recipes *ent.CaptureRecipeClient, org, id string) (*ent.CaptureRecipe, error) {
	named, err := recipes.Query().Where(capturerecipe.ID(id), capturerecipe.OrganizationID(org), capturerecipe.AppConnectionIDNotNil()).Only(ctx)
	if err != nil || named.Status == capturerecipe.StatusACTIVE {
		return named, err
	}
	return recipes.Query().Where(capturerecipe.OrganizationID(org), capturerecipe.Name(named.Name), capturerecipe.StatusEQ(capturerecipe.StatusACTIVE), capturerecipe.AppConnectionIDNotNil()).
		Order(ent.Desc(capturerecipe.FieldVersion)).First(ctx)
}

// admitDeploymentCaptures admits a job for each active recipe bound to the
// deployment's source and environment. A hostname match is never enough, and
// the payload's URL is never used. A redeploy skips the surfaces in captured.
// It returns the surfaces the jobs now own.
func (c *Configuration) admitDeploymentCaptures(ctx context.Context, deployment *ent.DeploymentEvent, captured map[string]bool) (map[string]bool, error) {
	owned := map[string]bool{}
	connections, err := c.client.PlatformAppConnection.Query().Where(platformappconnection.OrganizationID(deployment.OrganizationID), platformappconnection.SourceAppID(deployment.SourceAppID),
		platformappconnection.Environment(deployment.Environment), platformappconnection.StatusNEQ(platformappconnection.StatusREVOKED)).All(ctx)
	if err != nil || len(connections) == 0 {
		return owned, err
	}
	actor := Actor{OrganizationID: deployment.OrganizationID, Kind: "service", Display: "deployment", RequestID: deployment.ID}
	connIDs := make([]string, len(connections))
	for i, connection := range connections {
		connIDs[i] = connection.ID
	}
	allRecipes, err := c.client.CaptureRecipe.Query().Where(
		capturerecipe.OrganizationID(deployment.OrganizationID),
		capturerecipe.AppConnectionIDIn(connIDs...),
		capturerecipe.StatusEQ(capturerecipe.StatusACTIVE),
	).All(ctx)
	if err != nil {
		return nil, err
	}
	recipesByConn := make(map[string][]*ent.CaptureRecipe, len(connections))
	for _, r := range allRecipes {
		if r.AppConnectionID != nil {
			recipesByConn[*r.AppConnectionID] = append(recipesByConn[*r.AppConnectionID], r)
		}
	}
	for _, connection := range connections {
		for _, recipe := range recipesByConn[connection.ID] {
			if recipe.SurfaceID != nil && captured[*recipe.SurfaceID] {
				continue
			}
			tx, err := c.client.Tx(ctx)
			if err != nil {
				return nil, err
			}
			if _, err := admitCaptureJob(ctx, tx, actor, recipe, connection, capturejob.KindDeployment, deployment, captureDeploymentKey(deployment.ID, recipe.ID, connection.Generation), nil, nil); err != nil {
				_ = tx.Rollback()
				return nil, err
			}
			if err := tx.Commit(); err != nil {
				return nil, err
			}
			if recipe.SurfaceID != nil {
				owned[*recipe.SurfaceID] = true
			}
		}
	}
	return owned, nil
}

func captureDeploymentKey(deploymentID, recipeID string, generation int) string {
	return fmt.Sprintf("deployment:%s:%s:%d", deploymentID, recipeID, generation)
}

// ListCaptureJobs shows recent jobs to any member.
func (c *Configuration) ListCaptureJobs(ctx context.Context, actor Actor) ([]CaptureJobRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeRead(ctx, actor); err != nil {
		return nil, err
	}
	rows, err := c.client.CaptureJob.Query().Where(capturejob.OrganizationID(actor.OrganizationID), capturejob.AppConnectionIDNotNil()).Order(ent.Desc(capturejob.FieldCreatedAt)).Limit(50).All(ctx)
	if err != nil {
		return nil, err
	}
	records := make([]CaptureJobRecord, 0, len(rows))
	for _, row := range rows {
		records = append(records, captureJobRecord(row))
	}
	return records, c.withNavigation(ctx, actor.OrganizationID, records)
}

// GetCaptureJob reads one job in the workspace.
func (c *Configuration) GetCaptureJob(ctx context.Context, actor Actor, id string) (*CaptureJobRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeRead(ctx, actor); err != nil {
		return nil, err
	}
	row, err := c.client.CaptureJob.Query().Where(capturejob.ID(id), capturejob.OrganizationID(actor.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	records := []CaptureJobRecord{captureJobRecord(row)}
	if err := c.withNavigation(ctx, actor.OrganizationID, records); err != nil {
		return nil, err
	}
	return &records[0], nil
}

// CancelCaptureJob stops a job; a result arriving later cannot commit.
func (c *Configuration) CancelCaptureJob(ctx context.Context, actor Actor, id string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := tx.CaptureJob.Query().Where(capturejob.ID(id), capturejob.OrganizationID(actor.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return publishing.ErrNotFound
	}
	if err != nil {
		return err
	}
	n, err := tx.CaptureJob.Update().Where(capturejob.ID(id), capturejob.OrganizationID(actor.OrganizationID), capturejob.PhaseNotIn(capturejob.PhaseSUCCEEDED, capturejob.PhaseFAILED, capturejob.PhaseCANCELLED)).
		SetPhase(capturejob.PhaseCANCELLED).SetStatus(capturejob.StatusCANCELLED).SetFailureCode("cancelled").Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return tx.Commit()
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.capture_job_cancelled", "capture_job", id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.notifyCaptureCompleted(ctx, row)
	return nil
}

// CaptureJobOutcome tells the workflow whether to run the job again.
type CaptureJobOutcome struct {
	Done              bool                    `json:"done"`
	RetryAfterSeconds int                     `json:"retryAfterSeconds"`
	PrivateDispatch   *PrivateCaptureDispatch `json:"privateDispatch,omitempty"`
}

func captureDone() *CaptureJobOutcome { return &CaptureJobOutcome{Done: true} }

func captureRetry(attempts int) *CaptureJobOutcome {
	delay := 15 * time.Second << min(max(attempts-1, 0), 4)
	if delay > captureMaxBackoff {
		delay = captureMaxBackoff
	}
	return &CaptureJobOutcome{RetryAfterSeconds: int(delay / time.Second)}
}

// captureEligibility re-reads what authorizes a job. It runs before any
// external work and again before a result commits.
func (c *Configuration) captureEligibility(ctx context.Context, tx *ent.Tx, job *ent.CaptureJob) (string, error) {
	if err := c.auth.AuthorizeWorkspace(ctx, job.OrganizationID); err != nil {
		if errors.Is(err, publishing.ErrForbidden) || errors.Is(err, publishing.ErrUnauthorized) || errors.Is(err, publishing.ErrNotFound) {
			return "workspace_unavailable", nil
		}
		return "", err
	}
	if job.SurfaceID == nil {
		return "surface_missing", nil
	}
	surface, err := tx.ProductSurface.Query().Where(productsurface.ID(*job.SurfaceID), productsurface.OrganizationID(job.OrganizationID)).Exist(ctx)
	if err != nil {
		return "", err
	}
	if !surface {
		return "surface_missing", nil
	}
	recipe, err := tx.CaptureRecipe.Query().Where(capturerecipe.ID(job.RecipeID), capturerecipe.OrganizationID(job.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return "recipe_missing", nil
	}
	if err != nil {
		return "", err
	}
	if recipe.Status == capturerecipe.StatusARCHIVED {
		return "recipe_archived", nil
	}
	var sourceID *string
	if job.DeploymentEventID != nil {
		deployment, err := tx.DeploymentEvent.Query().Where(deploymentevent.ID(*job.DeploymentEventID), deploymentevent.OrganizationID(job.OrganizationID)).Only(ctx)
		if ent.IsNotFound(err) {
			return "deployment_missing", nil
		}
		if err != nil {
			return "", err
		}
		active, err := tx.SourceApp.Query().Where(sourceapp.ID(deployment.SourceAppID), sourceapp.OrganizationID(job.OrganizationID), sourceapp.StatusEQ(sourceapp.StatusACTIVE)).Exist(ctx)
		if err != nil {
			return "", err
		}
		if !active {
			return "source_inactive", nil
		}
		sourceID = &deployment.SourceAppID
	} else if job.AppConnectionID != nil {
		connection, err := tx.PlatformAppConnection.Query().Where(platformappconnection.ID(*job.AppConnectionID), platformappconnection.OrganizationID(job.OrganizationID)).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return "", err
		}
		if connection != nil {
			sourceID = connection.SourceAppID
		}
	}
	if sourceID == nil {
		return "", nil
	}
	// Every kind of job stops while the source's GitHub App is suspended or gone.
	source, err := tx.SourceApp.Query().Where(sourceapp.ID(*sourceID), sourceapp.OrganizationID(job.OrganizationID)).Only(ctx)
	if err != nil || source.GithubInstallationID == nil {
		return "", ent.MaskNotFound(err)
	}
	installation, err := tx.GitHubInstallation.Get(ctx, *source.GithubInstallationID)
	if ent.IsNotFound(err) {
		return "installation_deleted", nil
	}
	if err != nil {
		return "", err
	}
	if installation.Status != githubinstallation.StatusACTIVE {
		return "installation_" + strings.ToLower(string(installation.Status)), nil
	}
	return "", nil
}

// captureClaim is what an attempt holds while it works outside a transaction.
type captureClaim struct {
	job            *ent.CaptureJob
	attempt        *ent.CaptureAttempt
	connection     *ent.PlatformAppConnection
	recipe         *ent.CaptureRecipe
	stage          captureattempt.FailureStage
	replayRejected bool
	token          int64
	readShared     bool
	// reusedAsset is an image an earlier attempt stored but did not commit.
	reusedAsset *ent.CaptureAttempt
}

func setCaptureJobTerminal(update *ent.CaptureJobUpdateOne, phase capturejob.Phase, code string) *ent.CaptureJobUpdateOne {
	status := map[capturejob.Phase]capturejob.Status{capturejob.PhaseFAILED: capturejob.StatusFAILED, capturejob.PhaseCANCELLED: capturejob.StatusCANCELLED, capturejob.PhaseSUCCEEDED: capturejob.StatusSUCCEEDED}[phase]
	update.SetPhase(phase).SetStatus(status)
	if code != "" {
		update.SetFailureCode(code)
	}
	return update
}

func (c *Configuration) isPrivateRunnerConnection(ctx context.Context, tx *ent.Tx, connection *ent.PlatformAppConnection) bool {
	if connection == nil {
		return false
	}
	if connection.RuntimeProvider == browser.RuntimePrivateRunner {
		return true
	}
	if connection.RuntimeProvider == "" || connection.RuntimeProvider == browser.RuntimeCloudflare {
		if connection.EnvironmentProfileID != nil && *connection.EnvironmentProfileID != "" {
			if prof, err := tx.PlatformEnvironmentProfile.Query().Where(
				platformenvironmentprofile.ID(*connection.EnvironmentProfileID),
				platformenvironmentprofile.OrganizationID(connection.OrganizationID),
			).Only(ctx); err == nil && string(prof.RuntimeProvider) == browser.RuntimePrivateRunner {
				return true
			}
		}
	}
	return false
}

// triggerCaptureAuthRecovery runs the tiered unattended auth recovery cascade
// (bootstrap HMAC -> vault credentials -> email OTP -> human intervention webhook).
func (c *Configuration) triggerCaptureAuthRecovery(ctx context.Context, tx *ent.Tx, job *ent.CaptureJob, connection *ent.PlatformAppConnection, reason string, now time.Time) error {
	bootstrapped, err := c.admitBootstrapRecovery(ctx, tx, job)
	if err != nil {
		return err
	}
	if bootstrapped {
		return nil
	}
	vaulted, err := admitVaultRecovery(ctx, tx, connection, now)
	if err != nil {
		return err
	}
	if vaulted {
		return nil
	}
	if err := c.admitEmailAuthRecovery(ctx, tx, job); err != nil {
		return err
	}
	_ = webhooks.Emit(ctx, tx, webhooks.NewEnvelope(job.OrganizationID, webhooks.CaptureInterventionRequested, nil, webhooks.Resource{ID: connection.ID, Type: "capture_connection"}, map[string]any{
		"connectionId": connection.ID,
		"jobId":        job.ID,
		"reason":       reason,
	}))
	return nil
}

// claimCaptureJob checks eligibility and takes the connection's lease under one
// transaction. No remote call happens here.
func (c *Configuration) claimCaptureJob(ctx context.Context, org, id string) (*captureClaim, *CaptureJobOutcome, error) {
	now := time.Now().UTC()
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	job, err := tx.CaptureJob.Query().Where(capturejob.ID(id), capturejob.OrganizationID(org)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, captureDone(), nil
	}
	if err != nil {
		return nil, nil, err
	}
	switch job.Phase {
	case capturejob.PhaseSUCCEEDED, capturejob.PhaseFAILED, capturejob.PhaseCANCELLED, capturejob.PhaseNEEDS_AUTH:
		return nil, captureDone(), nil
	}
	end := func(phase capturejob.Phase, code string) (*captureClaim, *CaptureJobOutcome, error) {
		if err := setCaptureJobTerminal(job.Update(), phase, code).Exec(ctx); err != nil {
			return nil, nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, nil, err
		}
		c.notifyCaptureCompleted(ctx, job)
		return nil, captureDone(), nil
	}
	if job.DeadlineAt != nil && job.DeadlineAt.Before(now) {
		return end(capturejob.PhaseFAILED, "deadline_exceeded")
	}
	code, err := c.captureEligibility(ctx, tx, job)
	if err != nil {
		return nil, nil, err
	}
	if code != "" {
		return end(capturejob.PhaseCANCELLED, code)
	}
	if job.AppConnectionID == nil {
		return end(capturejob.PhaseFAILED, "connection_missing")
	}
	connection, err := lockCaptureConnection(ctx, tx, org, *job.AppConnectionID)
	if errors.Is(err, publishing.ErrNotFound) {
		return end(capturejob.PhaseCANCELLED, "connection_missing")
	}
	if err != nil {
		return nil, nil, err
	}
	isPrivate := c.isPrivateRunnerConnection(ctx, tx, connection)
	switch {
	case connection.Status == platformappconnection.StatusREVOKED:
		return end(capturejob.PhaseCANCELLED, "connection_revoked")
	case job.ConnectionGeneration != connection.Generation:
		return end(capturejob.PhaseFAILED, "stale_authorization")
	case !isPrivate && connection.StateExpiresAt != nil && connection.StateExpiresAt.Before(now):
		// Retention ends here: the state is deleted, not merely ignored.
		if err := connection.Update().SetStatus(platformappconnection.StatusNEEDS_AUTH).ClearStateCiphertext().ClearStateExpiresAt().Exec(ctx); err != nil {
			return nil, nil, err
		}
		fallthrough
	case (!isPrivate && (connection.Status != platformappconnection.StatusREADY || connection.StateCiphertext == nil)) || (isPrivate && connection.Status == platformappconnection.StatusNEEDS_AUTH):
		if err := parkCaptureJob(ctx, tx, job, "needs_auth", now); err != nil {
			return nil, nil, err
		}
		if err := c.triggerCaptureAuthRecovery(ctx, tx, job, connection, "needs_auth", now); err != nil {
			return nil, nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, nil, err
		}
		c.notifyCaptureCompleted(ctx, job)
		return nil, captureDone(), nil
	}
	busy := func() (*captureClaim, *CaptureJobOutcome, error) {
		return nil, captureRetry(job.Attempts + 1), tx.Commit()
	}
	// Shared read fan-out: Browserbase connections with a persistent context run
	// captures with PersistContext:false and can safely fan out up to the workspace
	// concurrency limit, blocked ONLY while an exclusive "write:" auth lease is held.
	readShared := connection.RuntimeProvider == browser.RuntimeBrowserbase && connection.BrowserbaseContextID != nil && *connection.BrowserbaseContextID != ""
	if connection.LeaseExpiresAt != nil && connection.LeaseExpiresAt.After(now) && connection.LeaseJobID != nil {
		isWriteLease := strings.HasPrefix(*connection.LeaseJobID, "write:")
		if isWriteLease || (!readShared && *connection.LeaseJobID != job.ID) {
			return busy()
		}
	}
	// The connection lock does not cover another connection's claim; this
	// workspace lock does, so the count below cannot miss one in flight.
	if _, err := tx.PlatformExec(ctx, `SELECT pg_advisory_xact_lock(hashtext('capture-claim:' || $1))`, org); err != nil {
		return nil, nil, err
	}
	var running, globalRunning int
	if err := tx.Client().PlatformQuery(ctx, `SELECT
		COUNT(*) FILTER (WHERE "organizationId" = $1 AND "captureJobId" <> $2),
		COUNT(*)
		FROM capture
		WHERE status = $3 AND "startedAt" > $4`,
		[]any{org, job.ID, string(captureattempt.StatusRUNNING), now.Add(-captureLease)},
		func(row entsql.ColumnScanner) error {
			return row.Scan(&running, &globalRunning)
		}); err != nil {
		return nil, nil, err
	}
	if running >= captureTenantLimit() {
		return busy()
	}
	if globalRunning >= captureGlobalLimit() {
		return busy()
	}
	recipe, err := tx.CaptureRecipe.Query().Where(capturerecipe.ID(job.RecipeID), capturerecipe.OrganizationID(org)).Only(ctx)
	if err != nil {
		return nil, nil, err
	}
	// The pinned version must still be the bytes that were admitted.
	if job.RecipeHash != nil && (recipe.DefinitionHash == nil || *recipe.DefinitionHash != *job.RecipeHash) {
		return end(capturejob.PhaseFAILED, string(browser.RecipeInvalid))
	}
	reused, err := tx.CaptureAttempt.Query().Where(captureattempt.CaptureJobID(job.ID), captureattempt.AssetIDNotNil(), captureattempt.StatusNEQ(captureattempt.StatusSUCCEEDED)).Order(ent.Desc(captureattempt.FieldAttemptNumber)).First(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, nil, err
	}
	token := connection.LeaseToken + 1
	connUpdate := connection.Update().SetLeaseToken(token)
	if !readShared {
		connUpdate.SetLeaseJobID(job.ID).SetLeaseExpiresAt(now.Add(captureLease))
	}
	if err := connUpdate.Exec(ctx); err != nil {
		return nil, nil, err
	}
	job, err = job.Update().SetPhase(capturejob.PhaseRUNNING).SetStatus(capturejob.StatusRUNNING).SetFencingToken(token).AddAttempts(1).Save(ctx)
	if err != nil {
		return nil, nil, err
	}
	provider := connection.RuntimeProvider
	if provider == "" {
		provider = browser.RuntimeCloudflare
	}
	if reused != nil {
		provider = reused.Provider
	}
	attempt, err := tx.CaptureAttempt.Create().SetID(cuid.New()).SetOrganizationID(org).SetCaptureJobID(job.ID).SetRecipeID(job.RecipeID).SetRecipeVersion(job.RecipeVersion).SetSourceURL(connection.Origin).
		SetProvider(provider).SetStatus(captureattempt.StatusRUNNING).SetStartedAt(now).SetAttemptNumber(job.Attempts).SetFencingToken(token).Save(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return &captureClaim{stage: captureattempt.FailureStageConfiguration, job: job, attempt: attempt, connection: connection, recipe: recipe, token: token, readShared: readShared, reusedAsset: reused}, nil, nil
}

// parkCaptureJob stops a job until a person signs in again. It holds no browser
// and no lease while it waits.
func parkCaptureJob(ctx context.Context, tx *ent.Tx, job *ent.CaptureJob, code string, now time.Time) error {
	if err := job.Update().SetPhase(capturejob.PhaseNEEDS_AUTH).SetStatus(capturejob.StatusQUEUED).SetFailureCode(code).SetDeadlineAt(now.Add(captureAuthDeadline)).Exec(ctx); err != nil {
		return err
	}
	// One lapsed sign-in parks every queued job; the people who can fix it hear once.
	if job.SurfaceID != nil && job.AppConnectionID != nil {
		key := fmt.Sprintf("connection:%s:%d:needs_auth", *job.AppConnectionID, job.ConnectionGeneration)
		return activity.Emit(ctx, tx, job.OrganizationID, "capture.needs_auth", "product_surface", *job.SurfaceID, "", key, map[string]any{"background": true})
	}
	return nil
}

// resumeCaptureJobs repins unfinished jobs to the connection's new generation
// after a validated sign-in. A job parked for sign-in starts a new workflow.
func resumeCaptureJobs(ctx context.Context, tx *ent.Tx, org, connectionID string, generation int) error {
	parked, err := tx.CaptureJob.Query().Where(capturejob.OrganizationID(org), capturejob.AppConnectionID(connectionID), capturejob.PhaseIn(capturejob.PhaseNEEDS_AUTH, capturejob.PhaseQUEUED, capturejob.PhaseWAITING_DEPLOYMENT)).All(ctx)
	if err != nil {
		return err
	}
	for _, job := range parked {
		update := job.Update().SetConnectionGeneration(generation)
		if job.Phase == capturejob.PhaseNEEDS_AUTH {
			update.SetPhase(capturejob.PhaseQUEUED).SetStatus(capturejob.StatusQUEUED).ClearFailureCode().SetDeadlineAt(time.Now().UTC().Add(captureJobDeadline)).AddResumeCount(1)
			if err := captureOutbox(ctx, tx, org, EventCaptureJobDispatch, "capture_job", job.ID, fmt.Sprint(job.ResumeCount+1)); err != nil {
				return err
			}
		}
		if err := update.Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

type captureQualityMeta struct {
	phashHex          string
	baselineDiffRatio *float64
	baselineCaptureID *string
	objectiveKey      string
	steps             []browser.CompiledStep
	cacheHit          bool
}

// RunCaptureJob performs one attempt: claim, browse, store, commit. Browser
// execution may repeat after a crash; the guarantee is one committed output.
func (c *Configuration) RunCaptureJob(ctx context.Context, org, id string) (*CaptureJobOutcome, error) {
	ctx = ensureOrgViewer(ctx, org)
	if !c.CaptureAvailable() {
		return nil, ErrAuthenticatedCaptureUnavailable
	}
	claim, outcome, err := c.claimCaptureJob(ctx, org, id)
	if err != nil || outcome != nil {
		return outcome, err
	}
	if claim.reusedAsset != nil {
		// Reconstruct any already-uploaded sequence frames linked to the prior attempt
		// so crash recovery preserves multi-shot captures cleanly.
		var reusedSeq []string
		if rows, qErr := c.client.Asset.Query().Where(asset.OrganizationID(org), asset.CaptureID(claim.reusedAsset.ID)).Order(ent.Asc(asset.FieldCreatedAt), ent.Asc(asset.FieldID)).IDs(ctx); qErr == nil && len(rows) > 1 {
			primary := *claim.reusedAsset.AssetID
			for _, id := range rows {
				if id != primary {
					reusedSeq = append(reusedSeq, id)
				}
			}
			reusedSeq = append(reusedSeq, primary)
		}
		return c.commitCapture(ctx, claim, nil, *claim.reusedAsset.AssetID, reusedSeq, claim.reusedAsset.ObservedRevision, false, nil)
	}
	previewOrigin := ""
	if claim.job.TargetOriginOverride != nil {
		previewOrigin = *claim.job.TargetOriginOverride
	}
	runtime, target, targetErr := c.resolveCaptureRuntimeAndTarget(ctx, claim.connection, previewOrigin)
	if runtime == "" {
		runtime = "unknown"
	}
	if runtime != claim.attempt.Provider {
		if err := c.client.CaptureAttempt.UpdateOneID(claim.attempt.ID).SetProvider(runtime).Exec(ctx); err != nil {
			return nil, err
		}
		claim.attempt.Provider = runtime
	}
	if targetErr != nil {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ProviderUnavailable})
	}
	recipe, err := decodeCaptureRecipe(claim.recipe)
	if err != nil {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.RecipeInvalid})
	}
	if previewOrigin != "" && target.PreviewOrigin != previewOrigin {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.OriginRefused})
	}
	claim.stage = captureattempt.FailureStageNavigation
	var cachedSteps []browser.CompiledStep
	objectiveKey := claim.routeKey(recipe, target.EffectiveOrigin())
	if objectiveKey != "" {
		// A rejected replay stays bypassed for this job, including after a
		// deployment wait or transient outage during fresh discovery.
		rejected := false
		if claim.job.Attempts > 1 {
			rejected, err = c.client.CaptureAttempt.Query().Where(captureattempt.OrganizationID(org), captureattempt.CaptureJobID(id), captureattempt.CacheHit(true), captureattempt.FailureCode(string(browser.CaptureUnverified))).Exist(ctx)
			if err != nil {
				return c.failCapture(ctx, claim, err)
			}
		}
		if !rejected {
			cachedSteps, err = c.loadCachedSteps(ctx, org, claim.recipe.ID, *claim.recipe.DefinitionHash, objectiveKey)
			if err != nil {
				return c.failCapture(ctx, claim, err)
			}
		}
	}
	if runtime == browser.RuntimePrivateRunner {
		claim.stage = captureattempt.FailureStageAllocation
		return c.preparePrivateCapture(ctx, claim, target, recipe, cachedSteps)
	}
	claim.stage = captureattempt.FailureStageAuthentication
	if claim.connection.StateCiphertext == nil {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.NeedsAuth})
	}
	binding := captureBinding(claim.connection)
	binding.Generation = claim.job.ConnectionGeneration
	body, stale, err := c.captureKeys.OpenContext(ctx, *claim.connection.StateCiphertext, binding)
	if err != nil {
		if errors.Is(err, sessionstate.ErrUnavailable) {
			return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ProviderUnavailable})
		}
		// Never fall back to anything: the person signs in again.
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.NeedsAuth})
	}
	state, err := browser.UnmarshalState(body)
	if err != nil {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.NeedsAuth})
	}
	navState := &captureNavigationState{}
	navigate := c.captureNavigator(claim, recipe.Navigation, navState)
	if recipe.Navigation != nil && navigate == nil && len(cachedSteps) == 0 {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.NavigationUnconfigured})
	}
	claim.stage = captureattempt.FailureStageDeployment
	if claim.job.DeploymentEventID != nil && (previewOrigin != "" || os.Getenv("PLATFORM_CAPTURE_READINESS_PROBES") == "true") {
		if !c.verifyDeploymentTargetReady(ctx, target) {
			return c.failCapture(ctx, claim, &browser.Failure{Code: browser.WaitingForDeployment})
		}
	}
	claim.stage = captureattempt.FailureStageAllocation
	var releaseSlot func()
	if c.browserSemaphore != nil {
		release, acquired, semErr := c.browserSemaphore.Acquire(ctx, captureLease)
		if semErr == nil && !acquired {
			return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ProviderUnavailable})
		}
		if semErr == nil && release != nil {
			releaseSlot = release
			defer func() {
				if releaseSlot != nil {
					releaseSlot()
					releaseSlot = nil
				}
			}()
		}
	}
	var session string
	if rr, ok := c.captureRunner.(runtimeCaptureRunner); ok {
		opts := browser.AllocateOptions{
			Hosts:          target.Hosts,
			KeepAlive:      captureRunKeepAlive,
			PersistContext: false, // Read-only fan-out: never mutate persistent Browserbase profile during captures.
		}
		if claim.connection.BrowserbaseContextID != nil {
			opts.ContextID = *claim.connection.BrowserbaseContextID
		}
		session, err = rr.AllocateForRuntime(ctx, runtime, opts)
	} else {
		session, err = c.captureRunner.Allocate(ctx, target.Hosts, captureRunKeepAlive)
	}
	if err != nil {
		return c.failCapture(ctx, claim, err)
	}
	// Recorded before browsing, so cleanup can reclaim it if this worker dies.
	if err := c.client.CaptureAttempt.UpdateOneID(claim.attempt.ID).SetBrowserSessionID(session).Exec(ctx); err != nil {
		_ = c.closeForRuntime(context.WithoutCancel(ctx), runtime, session)
		return nil, err
	}
	expected := ""
	if claim.job.ExpectedRevision != nil {
		expected = *claim.job.ExpectedRevision
	}
	runInput := browser.RunInput{
		LearnRoute:         objectiveKey != "",
		Target:             target,
		Recipe:             recipe,
		State:              state,
		ExpectedRevision:   expected,
		NextNavigation:     navigate,
		ReserveExternalRun: c.reserveExternalNavigation(claim, recipe.Navigation, navState),
		CachedSteps:        cachedSteps,
	}
	claim.stage = captureattempt.FailureStageCapture
	var result *browser.RunResult
	var runErr error
	if rr, ok := c.captureRunner.(runtimeCaptureRunner); ok {
		result, runErr = rr.RunForRuntime(ctx, runtime, session, runInput)
	} else {
		result, runErr = c.captureRunner.Run(ctx, session, runInput)
	}
	cleanup := context.WithoutCancel(ctx)
	closeErr := c.closeForRuntime(cleanup, runtime, session)
	if releaseSlot != nil {
		releaseSlot()
		releaseSlot = nil
	}
	if closeErr == nil {
		if err := c.client.CaptureAttempt.UpdateOneID(claim.attempt.ID).SetBrowserClosedAt(time.Now().UTC()).Exec(cleanup); err != nil {
			slog.Warn("capture browser close not recorded", "attempt", claim.attempt.ID)
		}
	}
	if runErr != nil {
		return c.failCapture(ctx, claim, runErr)
	}
	return c.evaluateAndCommitCapture(ctx, claim, recipe, result, state, target.EffectiveOrigin(), stale, objectiveKey, nil)
}

// A versioned recipe with a distinct marker or separate vision check may
// teach a route. Keep unverified changes isolated from other release goals.
func (claim *captureClaim) routeKey(recipe browser.Recipe, origin string) string {
	if recipe.Navigation == nil || claim.recipe.DefinitionHash == nil || (!recipe.HasFeatureMarker() && !recipe.VerifyWithVision) {
		return ""
	}
	change := ""
	if !recipe.VerifyWithVision {
		change = optionalText(claim.job.ObjectiveEvidence)
	}
	return fmt.Sprintf("v2:%s:%d:%s:%s:%s", claim.connection.ID, claim.job.ConnectionGeneration, claim.connection.Environment, origin, change)
}

func captureFailureStage(stage captureattempt.FailureStage, code browser.Code) captureattempt.FailureStage {
	if stage == captureattempt.FailureStageVerification || stage == captureattempt.FailureStageStorage {
		return stage
	}
	switch code {
	case browser.WrongAccount, browser.NeedsAuth, browser.SignInIncomplete, browser.SessionRestoreFailed:
		return captureattempt.FailureStageAuthentication
	case browser.DeploymentUnverified, browser.WaitingForDeployment:
		return captureattempt.FailureStageDeployment
	case browser.NavigationUnavailable, browser.NavigationUnconfigured, browser.NavigationFailed, browser.NavigationInvalid, browser.NavigationLimit, browser.NavigationBudget, browser.NavigationRetryLimit:
		return captureattempt.FailureStageNavigation
	case browser.MarkerMissing, browser.ForbiddenView, browser.ImageInvalid, browser.CaptureUnverified, browser.MaskMissing:
		return captureattempt.FailureStageVerification
	case browser.RecipeInvalid:
		return captureattempt.FailureStageConfiguration
	}
	if stage == "" {
		return captureattempt.FailureStageCapture
	}
	return stage
}

// A repeated completion can also arrive after the sweeper expired the
// attempt, before a fresh claim. Keep its workflow alive for that claim.
func completedAttemptOutcome(job *ent.CaptureJob, token int64) *CaptureJobOutcome {
	if job.FencingToken == token {
		switch job.Phase {
		case capturejob.PhaseQUEUED, capturejob.PhaseWAITING_DEPLOYMENT, capturejob.PhaseRUNNING:
			return captureRetry(job.Attempts)
		}
	}
	return captureDone()
}

// failCapture records why an attempt ended and releases the lease.
func (c *Configuration) failCapture(ctx context.Context, claim *captureClaim, cause error) (*CaptureJobOutcome, error) {
	code := browser.ProviderUnavailable
	var failure *browser.Failure
	if errors.As(cause, &failure) {
		code = failure.Code
	}
	ctx = context.WithoutCancel(ctx)
	now := time.Now().UTC()
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	connection, err := lockCaptureConnection(ctx, tx, claim.job.OrganizationID, claim.connection.ID)
	if err != nil {
		return nil, err
	}
	changed, err := tx.CaptureAttempt.Update().Where(captureattempt.ID(claim.attempt.ID), captureattempt.OrganizationID(claim.job.OrganizationID),
		captureattempt.CaptureJobID(claim.job.ID), captureattempt.FencingToken(claim.token), captureattempt.StatusEQ(captureattempt.StatusRUNNING)).
		SetStatus(captureattempt.StatusFAILED).SetFailureCode(string(code)).SetFailureStage(captureFailureStage(claim.stage, code)).
		SetCacheHit(claim.attempt.CacheHit).SetCompletedAt(now).Save(ctx)
	if err != nil {
		return nil, err
	}
	job, err := tx.CaptureJob.Get(ctx, claim.job.ID)
	if err != nil {
		return nil, err
	}
	if changed == 0 {
		return completedAttemptOutcome(job, claim.token), tx.Commit()
	}
	// Superseded by a cancellation, revocation, or a newer attempt: its record stands.
	if job.Phase != capturejob.PhaseRUNNING || job.FencingToken != claim.token {
		return captureDone(), tx.Commit()
	}
	if connection.LeaseJobID != nil && *connection.LeaseJobID == job.ID {
		if err := connection.Update().ClearLeaseJobID().ClearLeaseExpiresAt().Exec(ctx); err != nil {
			return nil, err
		}
	}
	// The app runs another commit and a newer deployment exists: this one will
	// never be live again, so waiting for it only holds the workspace's slot.
	superseded := false
	if code == browser.WaitingForDeployment && job.DeploymentEventID != nil {
		deployment, err := tx.DeploymentEvent.Query().Where(deploymentevent.ID(*job.DeploymentEventID), deploymentevent.OrganizationID(job.OrganizationID)).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		if deployment != nil {
			if superseded, err = deploymentSuperseded(ctx, tx.Client(), deployment); err != nil {
				return nil, err
			}
		}
	}
	outcome := captureDone()
	switch {
	case superseded:
		if err := setCaptureJobTerminal(job.Update(), capturejob.PhaseCANCELLED, captureSuperseded).Exec(ctx); err != nil {
			return nil, err
		}
	case code == browser.NeedsAuth:
		// A sign-in generation is only downgraded by the attempt that used it.
		if (connection.Status == platformappconnection.StatusREADY || (connection.Status == platformappconnection.StatusCONNECTING && c.isPrivateRunnerConnection(ctx, tx, connection))) && connection.Generation == job.ConnectionGeneration {
			if err := connection.Update().SetStatus(platformappconnection.StatusNEEDS_AUTH).SetFailureCode(string(code)).Exec(ctx); err != nil {
				return nil, err
			}
		}
		if err := parkCaptureJob(ctx, tx, job, string(code), now); err != nil {
			return nil, err
		}
		if err := c.triggerCaptureAuthRecovery(ctx, tx, job, connection, string(code), now); err != nil {
			return nil, err
		}
	case failure != nil && (failure.Retryable() || (claim.replayRejected && job.NavigationAttempts == 0)) && (job.DeadlineAt == nil || job.DeadlineAt.After(now)):
		phase := capturejob.PhaseQUEUED
		if code == browser.WaitingForDeployment || code == browser.DeploymentUnverified {
			phase = capturejob.PhaseWAITING_DEPLOYMENT
		}
		if err := job.Update().SetPhase(phase).SetStatus(capturejob.StatusQUEUED).SetFailureCode(string(code)).Exec(ctx); err != nil {
			return nil, err
		}
		outcome = captureRetry(job.Attempts)
	default:
		if err := setCaptureJobTerminal(job.Update(), capturejob.PhaseFAILED, string(code)).Exec(ctx); err != nil {
			return nil, err
		}
		// A capture steered toward one release change failing says nothing about the page.
		if job.SurfaceID != nil && job.ObjectiveEvidence == nil {
			if err := tx.ProductSurface.UpdateOneID(*job.SurfaceID).SetLastCaptureFailureCode(string(code)).Exec(ctx); err != nil && !ent.IsNotFound(err) {
				return nil, err
			}
			if err := activity.Emit(ctx, tx, job.OrganizationID, "capture.failed", "product_surface", *job.SurfaceID, "", "job:"+job.ID, map[string]any{"background": true}); err != nil {
				return nil, err
			}
		}
	}
	slog.Info("capture attempt failed", "job", job.ID, "code", string(code), "attempt", job.Attempts, "seconds", int(now.Sub(claim.job.CreatedAt).Seconds()))
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if outcome != nil && outcome.Done {
		c.notifyCaptureCompleted(ctx, job)
	}
	return outcome, nil
}

// commitCapture finalizes one canonical result, or nothing. The fencing token,
// generation, status, and eligibility are all checked in this transaction, so
// an attempt that lost its authority cannot write anything.
func (c *Configuration) commitCapture(ctx context.Context, claim *captureClaim, rotated *browser.State, assetID string, sequenceAssetIDs []string, observed *string, stale bool, qMeta *captureQualityMeta) (*CaptureJobOutcome, error) {
	org := claim.job.OrganizationID
	now := time.Now().UTC()

	// Seal rotated session state via AWS KMS BEFORE opening the DB transaction
	// so KMS network latency never holds PostgreSQL row locks or pool slots.
	var preSealedState string
	var preSealedKMS string
	// Shared readers never write the remote profile. A rotated portable
	// credential still needs to survive, subject to the revision CAS below.
	if rotated != nil {
		body, err := rotated.Marshal()
		if err != nil {
			return nil, err
		}
		defer clear(body)
		if claim.connection.KmsKeyID != nil {
			preSealedKMS = *claim.connection.KmsKeyID
		}
		binding := captureBinding(claim.connection)
		binding.Generation = claim.job.ConnectionGeneration
		sealed, err := c.captureKeys.SealContext(ctx, body, binding, preSealedKMS)
		if err != nil {
			return nil, err
		}
		preSealedState = sealed
	}

	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	connection, err := lockCaptureConnection(ctx, tx, org, claim.connection.ID)
	if err != nil {
		return nil, err
	}
	job, err := tx.CaptureJob.Query().Where(capturejob.ID(claim.job.ID), capturejob.OrganizationID(org)).Only(ctx)
	if err != nil {
		return nil, err
	}
	// An attempt that lost its authority writes nothing but its own failure. It
	// still gives back a lease it holds, so other jobs need not wait for it to expire.
	lost := func(code string, notify bool) (*CaptureJobOutcome, error) {
		if err := tx.CaptureAttempt.Update().Where(captureattempt.ID(claim.attempt.ID), captureattempt.OrganizationID(org),
			captureattempt.CaptureJobID(job.ID), captureattempt.FencingToken(claim.token), captureattempt.StatusEQ(captureattempt.StatusRUNNING)).
			SetStatus(captureattempt.StatusFAILED).SetFailureCode(code).SetFailureStage(captureattempt.FailureStageCommit).SetCompletedAt(now).Exec(ctx); err != nil {
			return nil, err
		}
		if !claim.readShared && connection.LeaseToken == claim.token && connection.LeaseJobID != nil && *connection.LeaseJobID == job.ID {
			if err := connection.Update().ClearLeaseJobID().ClearLeaseExpiresAt().Exec(ctx); err != nil {
				return nil, err
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		if notify {
			c.notifyCaptureCompleted(ctx, job)
		}
		return captureDone(), nil
	}
	fenced := job.Phase != capturejob.PhaseRUNNING || job.FencingToken != claim.token
	writeLeaseFenced := false
	if claim.readShared {
		if connection.LeaseJobID != nil && strings.HasPrefix(*connection.LeaseJobID, "write:") && connection.LeaseExpiresAt != nil && connection.LeaseExpiresAt.After(now) {
			writeLeaseFenced = true
		}
	} else if connection.LeaseToken != claim.token || connection.LeaseJobID == nil || *connection.LeaseJobID != job.ID {
		fenced = true
	}
	if !fenced && writeLeaseFenced {
		// An exclusive auth write lease began while this shared read-only capture was in flight.
		// Requeue the job cleanly so it is never stranded in RUNNING until deadline.
		if err := tx.CaptureAttempt.UpdateOneID(claim.attempt.ID).SetStatus(captureattempt.StatusFAILED).SetFailureCode("fenced_by_write_lease").SetFailureStage(captureattempt.FailureStageCommit).SetCompletedAt(now).Exec(ctx); err != nil {
			return nil, err
		}
		if err := job.Update().SetPhase(capturejob.PhaseQUEUED).SetStatus(capturejob.StatusQUEUED).SetFailureCode("fenced_by_write_lease").Exec(ctx); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return captureRetry(job.Attempts), nil
	}
	if fenced {
		return lost("fenced", false)
	}
	isPrivate := c.isPrivateRunnerConnection(ctx, tx, connection)
	statusValid := connection.Status == platformappconnection.StatusREADY || (isPrivate && connection.Status == platformappconnection.StatusCONNECTING)
	if !statusValid || connection.Generation != job.ConnectionGeneration {
		if err := setCaptureJobTerminal(job.Update(), capturejob.PhaseFAILED, "stale_authorization").Exec(ctx); err != nil {
			return nil, err
		}
		return lost("stale_authorization", true)
	}
	code, err := c.captureEligibility(ctx, tx, job)
	if err != nil {
		return nil, err
	}
	if code != "" {
		if err := setCaptureJobTerminal(job.Update(), capturejob.PhaseCANCELLED, code).Exec(ctx); err != nil {
			return nil, err
		}
		return lost(code, true)
	}
	update := connection.Update()
	if !claim.readShared && connection.LeaseJobID != nil && *connection.LeaseJobID == job.ID {
		update.ClearLeaseJobID().ClearLeaseExpiresAt()
	}
	if isPrivate && connection.Status == platformappconnection.StatusCONNECTING {
		update.SetStatus(platformappconnection.StatusREADY).SetValidatedAt(now)
	}
	// The lease serializes refresh; verify revision & KMS key match what we sealed against.
	lockedKMS := ""
	if connection.KmsKeyID != nil {
		lockedKMS = *connection.KmsKeyID
	}
	if preSealedState != "" && connection.StateRevision == claim.connection.StateRevision && lockedKMS == preSealedKMS {
		update.SetStateCiphertext(preSealedState).AddStateRevision(1)
	}
	// This attempt just proved the session as the expected account.
	if expiry := slidingStateExpiry(connection, now, c.captureStateAge); expiry != nil {
		update.SetStateExpiresAt(*expiry)
	}
	if err := update.Exec(ctx); err != nil {
		return nil, err
	}
	actor := Actor{OrganizationID: org, Kind: "service", Display: "capture", RequestID: job.ID}
	if job.RequestedByUserID != nil {
		actor.UserID = *job.RequestedByUserID
	}
	jobUpdate := setCaptureJobTerminal(job.Update(), capturejob.PhaseSUCCEEDED, "").SetAssetID(assetID).ClearFailureCode()
	keepSequence := len(sequenceAssetIDs) > 0
	switch {
	case job.Kind == capturejob.KindTest:
		// A test proves the recipe. It never replaces the surface's current image.
		if err := tx.CaptureRecipe.UpdateOneID(job.RecipeID).SetTestedAt(now).Exec(ctx); err != nil {
			return nil, err
		}
	case job.ObjectiveEvidence != nil:
		// A capture steered toward one release change is that run's evidence. The
		// deployment's own job keeps the page's history and its one receipt.
	default:
		receipt, err := c.recordJobCapture(ctx, tx, actor, job, assetID, observed, qMeta)
		if err != nil {
			return nil, err
		}
		jobUpdate.SetSurfaceCaptureID(receipt.ID).SetAssetID(receipt.AssetID)
		if receipt.AssetID != assetID {
			keepSequence = false
		}
		if err := webhooks.Emit(ctx, tx, webhooks.NewEnvelope(org, webhooks.CaptureUpdated, nil, webhooks.Resource{ID: receipt.ID, Type: "surface_capture"}, map[string]any{
			"captureJobId": job.ID,
			"surfaceId":    receipt.SurfaceID,
			"assetId":      receipt.AssetID,
			"observedSha":  observed,
		})); err != nil {
			return nil, err
		}
	}
	if keepSequence {
		jobUpdate.SetSequenceAssetIds(sequenceAssetIDs)
	}
	if err := jobUpdate.Exec(ctx); err != nil {
		return nil, err
	}
	if err := tx.CaptureAttempt.UpdateOneID(claim.attempt.ID).SetStatus(captureattempt.StatusSUCCEEDED).SetCompletedAt(now).SetAssetID(assetID).SetNillableObservedRevision(observed).Exec(ctx); err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.capture_job_succeeded", "capture_job", job.ID, map[string]any{"kind": string(job.Kind), "recipeVersion": job.RecipeVersion, "rotatedState": rotated != nil && !stale}); err != nil {
		return nil, err
	}
	// lockCaptureConnection serializes updates to this recipe's cache. Publish
	// only with the winning attempt, in the very same transaction.
	if qMeta != nil && qMeta.objectiveKey != "" && len(qMeta.steps) > 0 && claim.recipe.DefinitionHash != nil {
		if err := saveCachedSteps(ctx, tx, org, claim.recipe.ID, *claim.recipe.DefinitionHash, qMeta.objectiveKey, qMeta.steps, qMeta.cacheHit); err != nil {
			return nil, err
		}
	}
	// Queue delay plus capture time, the measure the RFC asks for, with safe fields only.
	slog.Info("capture job succeeded", "job", job.ID, "kind", string(job.Kind), "attempts", job.Attempts, "seconds", int(now.Sub(claim.job.CreatedAt).Seconds()))
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	c.notifyCaptureCompleted(ctx, job)
	return captureDone(), nil
}

// recordJobCapture adds the image to the surface's history through the same
// operation as every other capture. A receipt another job already committed
// for this deployment, page, and proof is the canonical one.
func (c *Configuration) recordJobCapture(ctx context.Context, tx *ent.Tx, actor Actor, job *ent.CaptureJob, assetID string, observed *string, qMeta *captureQualityMeta) (*ent.SurfaceCapture, error) {
	surface, err := tx.ProductSurface.Query().Where(productsurface.ID(*job.SurfaceID), productsurface.OrganizationID(job.OrganizationID)).Only(ctx)
	if err != nil {
		return nil, err
	}
	source := surfacecapture.SourceManual
	sourceID := &job.ID
	if job.Kind == capturejob.KindAgent {
		source = surfacecapture.SourceAgent
		if job.TriggerRunID != nil {
			sourceID = job.TriggerRunID
		}
	}
	if job.DeploymentEventID != nil {
		source, sourceID = surfacecapture.SourceDeployment, job.DeploymentEventID
		query := tx.SurfaceCapture.Query().Where(surfacecapture.SurfaceID(surface.ID), surfacecapture.SourceEQ(source), surfacecapture.SourceID(*sourceID))
		if observed != nil {
			query.Where(surfacecapture.ObservedRevision(*observed))
		} else {
			query.Where(surfacecapture.ObservedRevisionIsNil())
		}
		existing, err := query.First(ctx)
		if err == nil {
			return existing, nil
		}
		if !ent.IsNotFound(err) {
			return nil, err
		}
	}
	return recordCaptureWithMeta(ctx, tx, actor, surface, assetID, source, sourceID, observed, qMeta)
}

// openCaptureSessions lists browsers a connection's attempts may still hold.
func openCaptureSessions(ctx context.Context, tx *ent.Tx, org, connectionID string) ([]*ent.CaptureAttempt, error) {
	jobs, err := tx.CaptureJob.Query().Where(capturejob.OrganizationID(org), capturejob.AppConnectionID(connectionID), capturejob.PhaseEQ(capturejob.PhaseRUNNING)).IDs(ctx)
	if err != nil || len(jobs) == 0 {
		return nil, err
	}
	return tx.CaptureAttempt.Query().Where(captureattempt.OrganizationID(org), captureattempt.CaptureJobIDIn(jobs...), captureattempt.BrowserSessionIDNotNil(), captureattempt.BrowserClosedAtIsNil()).All(ctx)
}

// Older attempts stored only "browser". Use the router's unqualified close
// for those, since a 404 from today's default doesn't prove ownership.
func (c *Configuration) closeCaptureAttempt(ctx context.Context, attempt *ent.CaptureAttempt) error {
	session := *attempt.BrowserSessionID
	if !strings.HasPrefix(session, "private:") {
		var err error
		if browser.ValidRuntimeProvider(attempt.Provider) {
			err = c.closeForRuntime(ctx, attempt.Provider, session)
		} else {
			err = c.captureRunner.Close(ctx, session)
		}
		if err != nil {
			return err
		}
	}
	return c.client.CaptureAttempt.Update().Where(captureattempt.ID(attempt.ID), captureattempt.OrganizationID(attempt.OrganizationID), captureattempt.BrowserSessionID(session), captureattempt.BrowserClosedAtIsNil()).SetBrowserClosedAt(time.Now().UTC()).Exec(ctx)
}

// ReclaimCaptureResources closes browsers a crashed worker left open, ends
// sign-ins past their window, and fails jobs past their deadline. It is safe to
// run on every worker: each close is idempotent.
func (c *Configuration) ReclaimCaptureResources(ctx context.Context) error {
	ctx = withSystemViewer(ctx, "worker:reclaim-capture")
	now := time.Now().UTC()
	if err := c.ReclaimCaptureAuthResources(ctx); err != nil {
		return err
	}
	if c.captureRunner != nil {
		attempts, err := c.client.CaptureAttempt.Query().Where(captureattempt.BrowserSessionIDNotNil(), captureattempt.BrowserClosedAtIsNil(), captureattempt.StartedAtLT(now.Add(-captureLease))).Limit(50).All(ctx)
		if err != nil {
			return err
		}
		for _, attempt := range attempts {
			if err := c.closeCaptureAttempt(ctx, attempt); err != nil {
				slog.Warn("abandoned capture browser not closed", "attempt", attempt.ID)
			}
		}
		connections, err := c.client.PlatformAppConnection.Query().Where(platformappconnection.ConnectExpiresAtLT(now), platformappconnection.ConnectSessionIDNotNil()).Limit(50).All(ctx)
		if err != nil {
			return err
		}
		for _, connection := range connections {
			if err := c.captureRunner.Close(ctx, *connection.ConnectSessionID); err != nil {
				slog.Warn("expired capture sign-in not closed", "connection", connection.ID)
				continue
			}
			update := c.client.PlatformAppConnection.Update().Where(platformappconnection.ID(connection.ID), platformappconnection.OrganizationID(connection.OrganizationID), platformappconnection.StatusEQ(connection.Status), platformappconnection.ConnectSessionID(*connection.ConnectSessionID), platformappconnection.ConnectExpiresAtLT(now)).ClearConnectIntentID().ClearConnectUserID().ClearConnectSessionID().ClearConnectExpiresAt().ClearConnectPhase()
			if connection.ConnectIntentID != nil {
				update.SetFailureCode("connect_expired")
			}
			if connection.LeaseJobID != nil && connection.ConnectIntentID != nil && *connection.LeaseJobID == "write:connect:"+*connection.ConnectIntentID {
				update.ClearLeaseJobID().ClearLeaseExpiresAt()
			}
			if connection.Status == platformappconnection.StatusCONNECTING {
				update.SetStatus(platformappconnection.StatusNEEDS_AUTH)
			}
			if err := update.Exec(ctx); err != nil {
				return err
			}
		}
	}
	// Mark any remaining stale RUNNING attempts failed and clear expired leases
	// so crashed workers never stall an organization's capture concurrency slot.
	if err := c.client.CaptureAttempt.Update().Where(captureattempt.StatusEQ(captureattempt.StatusRUNNING), captureattempt.StartedAtLT(now.Add(-captureLease))).
		SetStatus(captureattempt.StatusFAILED).SetFailureCode("lease_expired").SetFailureStage(captureattempt.FailureStageWorker).SetCompletedAt(now).Exec(ctx); err != nil {
		return err
	}
	if err := c.client.PlatformAppConnection.Update().Where(platformappconnection.LeaseJobIDNotNil(), platformappconnection.LeaseExpiresAtLT(now)).
		ClearLeaseJobID().ClearLeaseExpiresAt().Exec(ctx); err != nil {
		return err
	}
	expiredJobs, err := c.client.CaptureJob.Query().Where(
		capturejob.DeadlineAtLT(now),
		capturejob.AppConnectionIDNotNil(),
		capturejob.PhaseNotIn(capturejob.PhaseSUCCEEDED, capturejob.PhaseFAILED, capturejob.PhaseCANCELLED),
	).Select(capturejob.FieldID, capturejob.FieldOrganizationID, capturejob.FieldSurfaceID, capturejob.FieldObjectiveEvidence, capturejob.FieldTriggerRunID, capturejob.FieldDeploymentEventID).Limit(100).All(ctx)
	if err != nil {
		return err
	}
	if len(expiredJobs) > 0 {
		expiredIDs := make([]string, len(expiredJobs))
		jobByID := make(map[string]*ent.CaptureJob, len(expiredJobs))
		for i, job := range expiredJobs {
			expiredIDs[i] = job.ID
			jobByID[job.ID] = job
		}
		updatedIDs := make([]string, 0, len(expiredJobs))
		if err := c.client.PlatformQuery(ctx,
			`UPDATE capture_job
			 SET phase = $1, status = $2, "failureCode" = 'deadline_exceeded', "updatedAt" = $3
			 WHERE id = ANY($4::text[]) AND phase NOT IN ($5, $1, $6)
			 RETURNING id`,
			[]any{
				string(capturejob.PhaseFAILED),
				string(capturejob.StatusFAILED),
				now,
				expiredIDs,
				string(capturejob.PhaseSUCCEEDED),
				string(capturejob.PhaseCANCELLED),
			},
			func(row entsql.ColumnScanner) error {
				var id string
				if err := row.Scan(&id); err != nil {
					return err
				}
				updatedIDs = append(updatedIDs, id)
				return nil
			}); err != nil {
			return err
		}
		var surfaceIDs []string
		seenSurface := make(map[string]struct{}, len(updatedIDs))
		for _, id := range updatedIDs {
			job := jobByID[id]
			if job != nil && job.SurfaceID != nil && job.ObjectiveEvidence == nil {
				if _, ok := seenSurface[*job.SurfaceID]; !ok {
					seenSurface[*job.SurfaceID] = struct{}{}
					surfaceIDs = append(surfaceIDs, *job.SurfaceID)
				}
			}
		}
		if len(surfaceIDs) > 0 {
			_ = c.client.ProductSurface.Update().
				Where(productsurface.IDIn(surfaceIDs...)).
				SetLastCaptureFailureCode("deadline_exceeded").
				Exec(ctx)
		}
		for _, id := range updatedIDs {
			if job := jobByID[id]; job != nil {
				c.notifyCaptureCompleted(ctx, job)
			}
		}
	}
	// Provider profile deletes can stall. Recover leases and deadlines first.
	if c.captureRunner != nil {
		revoked, err := c.client.PlatformAppConnection.Query().Where(platformappconnection.StatusEQ(platformappconnection.StatusREVOKED),
			platformappconnection.BrowserbaseContextIDNotNil(), platformappconnection.BrowserbaseContextIDNEQ("")).Limit(50).All(ctx)
		if err != nil {
			return err
		}
		for _, row := range revoked {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := c.reclaimBrowserbaseContext(ctx, row); err != nil {
				slog.Warn("revoked capture profile cleanup pending", "connection", row.ID)
			}
		}

	}
	return nil
}
