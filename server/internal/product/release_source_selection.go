package product

import (
	"context"
	"crypto/sha256"
	stdsql "database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/frontendsource"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/outboxevent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/predicate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/readinesscommandreceipt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releaselineagebinding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasereadiness"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasesourcebinding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasesourceobservation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/sourceapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/sourcechange"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releasefacts"
	"github.com/lucsky/cuid"
)

type ReleaseSourceChoice struct {
	BindingID        string `json:"bindingId"`
	ObservationID    string `json:"observationId"`
	ExpectedSequence string `json:"expectedSequence"`
}

type ReleaseSourceBrief struct {
	Title            string `json:"title"`
	BenefitStatement string `json:"benefitStatement"`
}

type SelectReleaseSourcesInput struct {
	ReleaseID        *string               `json:"releaseId"`
	NewRelease       *ReleaseSourceBrief   `json:"newRelease"`
	ExpectedRevision string                `json:"expectedRevision"`
	Sources          []ReleaseSourceChoice `json:"sources"`
}

type ReleaseSourceSelection struct {
	Created   bool   `json:"created"`
	ReleaseID string `json:"releaseId"`
	Revision  string `json:"revision"`
}

type SourceSelectionError struct {
	Reason    string  `json:"reason"`
	BindingID *string `json:"bindingId"`
	ReleaseID *string `json:"releaseId"`
}

func (e *SourceSelectionError) Error() string {
	switch e.Reason {
	case "SOURCE_UNAVAILABLE":
		return "Reconnect the source before selecting its evidence."
	case "SOURCE_ALREADY_ASSOCIATED":
		return "This source already belongs to a release. Open that release to review its evidence."
	case "SOURCE_ASSOCIATION_CONFLICT":
		return "These sources reference different releases. Review their associations before grouping them."
	case "SOURCE_ASSOCIATION_LIMIT":
		return "This source has too many existing release references to select safely. Review its associations first."
	case "SOURCE_LIMIT":
		return "A release can select at most 200 source objects."
	default:
		return "Source evidence changed. Reload it before saving this selection."
	}
}

func (e *SourceSelectionError) Unwrap() error {
	if e.Reason == "SOURCE_UNAVAILABLE" {
		return publishing.ErrForbidden
	}
	return publishing.ErrConflict
}

func (c *Configuration) SelectReleaseSources(ctx context.Context, actor Actor, key string, input SelectReleaseSourcesInput) (_ *ReleaseSourceSelection, failure error) {
	ctx = ensureActorViewer(ctx, actor)
	revision, err := strconv.ParseInt(input.ExpectedRevision, 10, 64)
	if err != nil || revision < 0 || strconv.FormatInt(revision, 10) != input.ExpectedRevision || !qualificationCommandKey(key) ||
		(input.ReleaseID == nil) == (input.NewRelease == nil) || len(input.Sources) == 0 || len(input.Sources) > 200 {
		return nil, ErrInvalidInput
	}
	if input.ReleaseID != nil && !qualificationID(*input.ReleaseID) {
		return nil, ErrInvalidInput
	}
	if input.NewRelease != nil {
		brief := *input.NewRelease
		brief.Title, brief.BenefitStatement = strings.TrimSpace(brief.Title), strings.TrimSpace(brief.BenefitStatement)
		if revision != 0 || !validReleaseBrief(brief.Title, brief.BenefitStatement, nil, nil, nil) {
			return nil, ErrInvalidInput
		}
		input.NewRelease = &brief
	}
	ids := make([]string, 0, len(input.Sources))
	choices := make(map[string]ReleaseSourceChoice, len(input.Sources))
	for _, choice := range input.Sources {
		sequence, err := strconv.ParseInt(choice.ExpectedSequence, 10, 64)
		if err != nil || sequence <= 0 || strconv.FormatInt(sequence, 10) != choice.ExpectedSequence || !qualificationID(choice.BindingID) || !qualificationID(choice.ObservationID) {
			return nil, ErrInvalidInput
		}
		if _, duplicate := choices[choice.BindingID]; duplicate {
			return nil, ErrInvalidInput
		}
		ids, choices[choice.BindingID] = append(ids, choice.BindingID), choice
	}
	input.Sources = slices.Clone(input.Sources)
	slices.SortFunc(input.Sources, func(a, b ReleaseSourceChoice) int { return strings.Compare(a.BindingID, b.BindingID) })
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	defer func() {
		var sqlError interface{ SQLState() string }
		if errors.Is(failure, context.DeadlineExceeded) || errors.As(failure, &sqlError) && slices.Contains([]string{"55P03", "40P01", "40001", "57014"}, sqlError.SQLState()) {
			failure = qualificationConflict("QUALIFICATION_UNAVAILABLE", revision)
		}
	}()
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.PlatformExec(ctx, `SET LOCAL lock_timeout = '2s'`); err != nil {
		return nil, err
	}
	if err := lockQualificationAuthority(ctx, tx, actor, "release:create"); err != nil {
		return nil, err
	}
	enabled, err := qualificationEnabled(ctx, tx.Client(), actor.OrganizationID)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, qualificationConflict("READINESS_DISABLED", revision)
	}
	query := tx.ReleaseSourceBinding.Query().Where(releasesourcebinding.OrganizationID(actor.OrganizationID), releasesourcebinding.IDIn(ids...))
	bindings, err := query.Clone().All(ctx)
	if err != nil {
		return nil, err
	}
	if len(bindings) != len(ids) {
		return nil, publishing.ErrNotFound
	}
	if err := lockReleaseSources(ctx, tx, actor.OrganizationID, bindings); err != nil {
		return nil, err
	}
	// Source locks cover both new receipts and authority-checked replays.
	kind, actorID := qualificationActor(actor)
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, ErrInvalidInput
	}
	hash := sha256.Sum256(raw)
	digest := hex.EncodeToString(hash[:])
	receipt, err := tx.ReadinessCommandReceipt.Query().Where(readinesscommandreceipt.OrganizationID(actor.OrganizationID), readinesscommandreceipt.ActorKindEQ(readinesscommandreceipt.ActorKind(kind)),
		readinesscommandreceipt.ActorID(actorID), readinesscommandreceipt.Operation("source.select"), readinesscommandreceipt.CommandKey(key)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if receipt != nil {
		if receipt.RequestSha256 != digest {
			return nil, qualificationConflict("COMMAND_KEY_REUSED", revision)
		}
		return &ReleaseSourceSelection{ReleaseID: receipt.ReleaseID, Revision: receipt.ResponseRef.Revision}, tx.Commit()
	}
	bindings, err = query.Order(ent.Asc(releasesourcebinding.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	obsIDs := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		obsIDs = append(obsIDs, choices[binding.ID].ObservationID)
	}
	obsByKey := make(map[[2]string]*ent.ReleaseSourceObservation, len(obsIDs))
	if len(obsIDs) > 0 {
		obsRows, err := tx.ReleaseSourceObservation.Query().Where(
			releasesourceobservation.OrganizationID(actor.OrganizationID),
			releasesourceobservation.BindingIDIn(ids...),
			releasesourceobservation.IDIn(sortedUnique(obsIDs)...),
		).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, obs := range obsRows {
			obsByKey[[2]string{obs.BindingID, obs.ID}] = obs
		}
	}
	occurredAtByBinding := make(map[string]time.Time, len(bindings))
	validBindings := make([]*ent.ReleaseSourceBinding, 0, len(bindings))
	for _, binding := range bindings {
		choice := choices[binding.ID]
		if choice.ExpectedSequence != strconv.FormatInt(binding.LastEventSequence, 10) {
			continue
		}
		if obs := obsByKey[[2]string{binding.ID, choice.ObservationID}]; obs != nil {
			occurredAtByBinding[binding.ID] = obs.OccurredAt
			validBindings = append(validBindings, binding)
		}
	}
	associationsByBinding, associationErrors, err := batchReleaseSourceAssociations(ctx, tx, actor.OrganizationID, validBindings, occurredAtByBinding)
	if err != nil {
		return nil, err
	}
	for _, binding := range bindings {
		choice := choices[binding.ID]
		if choice.ExpectedSequence != strconv.FormatInt(binding.LastEventSequence, 10) {
			return nil, &SourceSelectionError{Reason: "SOURCE_CHANGED", BindingID: &binding.ID}
		}
		observation := obsByKey[[2]string{binding.ID, choice.ObservationID}]
		if observation == nil {
			return nil, publishing.ErrNotFound
		}
		if assocErr := associationErrors[binding.ID]; assocErr != nil {
			return nil, assocErr
		}
		associations := associationsByBinding[binding.ID]
		if len(associations) > 1 {
			return nil, &SourceSelectionError{Reason: "SOURCE_ASSOCIATION_CONFLICT", BindingID: &binding.ID}
		}
		if len(associations) == 1 && (input.ReleaseID == nil || *input.ReleaseID != associations[0]) {
			return nil, &SourceSelectionError{Reason: "SOURCE_ALREADY_ASSOCIATED", BindingID: &binding.ID, ReleaseID: &associations[0]}
		}
	}
	releaseID := ""
	if input.ReleaseID != nil {
		releaseID = *input.ReleaseID
	} else {
		created, err := createReleaseInTx(ctx, tx, actor, CreateReleaseInput{Title: input.NewRelease.Title, BenefitStatement: input.NewRelease.BenefitStatement, SourceURLs: []string{}, IdempotencyKey: "source-selection:" + cuid.New()})
		if err != nil {
			return nil, err
		}
		releaseID = created.ID
		if err := appendConfigurationAudit(ctx, tx, actor, "product.release_created", "release", releaseID, map[string]any{"productSurfaceId": nil}); err != nil {
			return nil, err
		}
	}
	row, err := tx.Release.Query().Where(release.OrganizationID(actor.OrganizationID), release.ID(releaseID)).ForUpdate().Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	} else if err != nil {
		return nil, err
	}
	if row.Status == release.StatusARCHIVED || row.Status == release.StatusCANCELLED {
		return nil, qualificationConflict("RELEASE_INACTIVE", revision)
	}
	root, err := tx.ReleaseReadiness.Query().Where(releasereadiness.OrganizationID(actor.OrganizationID), releasereadiness.ReleaseID(releaseID)).ForUpdate().Only(ctx)
	if ent.IsNotFound(err) {
		root, err = tx.ReleaseReadiness.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).SetReleaseID(releaseID).Save(ctx)
	}
	if err != nil {
		return nil, err
	}
	if root.CanonicalState != releasereadiness.CanonicalStateACTIVE {
		if root.CanonicalState == releasereadiness.CanonicalStateMERGED {
			return nil, mergedReleaseConflict(ctx, tx.Client(), actor.OrganizationID, releaseID, root)
		}
		return nil, qualificationConflict("RELEASE_INACTIVE", root.HeadRevision)
	}
	if root.HeadRevision != revision || revision == math.MaxInt64 {
		return nil, qualificationConflict("REVISION_CONFLICT", root.HeadRevision)
	}
	count, err := tx.ReleaseSourceBinding.Query().Where(releasesourcebinding.OrganizationID(actor.OrganizationID), releasesourcebinding.CanonicalReleaseID(releaseID), releasesourcebinding.IDNotIn(ids...)).Count(ctx)
	if err != nil {
		return nil, err
	}
	if count+len(ids) > 200 {
		return nil, &SourceSelectionError{Reason: "SOURCE_LIMIT", ReleaseID: &releaseID}
	}
	// Write every changed binding in one statement and claim their pull
	// requests in another, instead of two or three round trips per source.
	var bindingIDs, observationIDs []string
	var sequences []int64
	var pullRequests []predicate.SourceChange
	for _, binding := range bindings {
		if optionalText(binding.CanonicalReleaseID) == releaseID && optionalText(binding.SelectedObservationID) == choices[binding.ID].ObservationID &&
			binding.SelectedChangeSequence == binding.ChangeSequence && !binding.NeedsResolution {
			continue
		}
		bindingIDs = append(bindingIDs, binding.ID)
		observationIDs = append(observationIDs, choices[binding.ID].ObservationID)
		sequences = append(sequences, binding.ChangeSequence)
		if binding.ObjectKind == releasesourcebinding.ObjectKindPULL_REQUEST {
			number, err := strconv.Atoi(binding.ProviderObjectID)
			if err != nil {
				return nil, ErrInvalidInput
			}
			pullRequests = append(pullRequests, sourcechange.And(sourcechange.SourceAppID(binding.SourceAppID), sourcechange.RepositoryID(binding.RepositoryID), sourcechange.Number(number)))
		}
	}
	changed := len(bindingIDs) > 0
	if changed {
		updated, err := tx.PlatformExec(ctx, `UPDATE platform_release_source_binding AS b
			SET "canonicalReleaseId"=$2, "selectedObservationId"=v.observation, "selectedChangeSequence"=v.sequence, "needsResolution"=false, "updatedAt"=$3
			FROM unnest($4::text[], $5::text[], $6::bigint[]) AS v(id, observation, sequence)
			WHERE b."organizationId"=$1 AND b.id=v.id`, actor.OrganizationID, releaseID, time.Now(), bindingIDs, observationIDs, sequences)
		if err != nil {
			return nil, err
		}
		if n, err := updated.RowsAffected(); err != nil || n != int64(len(bindingIDs)) {
			return nil, publishing.ErrNotFound
		}
	}
	if len(pullRequests) > 0 {
		if _, err := tx.SourceChange.Update().Where(sourcechange.OrganizationID(actor.OrganizationID), sourcechange.ReleaseIDIsNil(), sourcechange.Or(pullRequests...)).SetReleaseID(releaseID).Save(ctx); err != nil {
			return nil, err
		}
	}
	if changed {
		revision++
		if err := root.Update().SetHeadRevision(revision).SetNeedsReview(true).Exec(ctx); err != nil {
			return nil, err
		}
	}
	result := &ReleaseSourceSelection{Created: true, ReleaseID: releaseID, Revision: strconv.FormatInt(revision, 10)}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.release_sources_selected", "release", releaseID, map[string]any{"sources": input.Sources, "revision": result.Revision}); err != nil {
		return nil, err
	}
	if err := tx.ReadinessCommandReceipt.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).SetReleaseID(releaseID).
		SetActorKind(readinesscommandreceipt.ActorKind(kind)).SetActorID(actorID).SetOperation("source.select").SetCommandKey(key).SetRequestSha256(digest).
		SetResponseRef(releasefacts.Result{Created: true, Revision: result.Revision}).Exec(ctx); err != nil {
		return nil, err
	}
	return result, tx.Commit()
}

// Existing workflow receipts and explicit PR references are stronger than a new candidate request.
func batchReleaseSourceAssociations(
	ctx context.Context,
	tx *ent.Tx,
	org string,
	bindings []*ent.ReleaseSourceBinding,
	occurredAtByBinding map[string]time.Time,
) (map[string][]string, map[string]error, error) {
	result := make(map[string][]string, len(bindings))
	bindingErrs := make(map[string]error)
	if len(bindings) == 0 {
		return result, bindingErrs, nil
	}

	// 1. Batch-check explicit human lineage moves for bindings that have a canonicalReleaseId.
	var withCanonicalIDs []string
	for _, b := range bindings {
		if b.CanonicalReleaseID != nil {
			withCanonicalIDs = append(withCanonicalIDs, b.ID)
		}
	}
	movedSet := map[string]bool{}
	if len(withCanonicalIDs) > 0 {
		movedIDs, err := tx.ReleaseLineageBinding.Query().
			Where(releaselineagebinding.OrganizationID(org), releaselineagebinding.BindingIDIn(withCanonicalIDs...)).
			Select(releaselineagebinding.FieldBindingID).
			Strings(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, id := range movedIDs {
			movedSet[id] = true
		}
	}

	type prKey struct {
		sourceAppID string
		repoID      string
		number      int
	}
	var prPreds []predicate.SourceChange
	var prBindingIDs, prSourceIDs, prRepoIDs []string
	var prNumbers []int
	prNumberByBinding := make(map[string]int)
	var nonPRSourceIDs []string
	var nonPRBindings []*ent.ReleaseSourceBinding

	for _, b := range bindings {
		if movedSet[b.ID] {
			continue
		}
		if b.ObjectKind == releasesourcebinding.ObjectKindPULL_REQUEST {
			num, err := strconv.Atoi(b.ProviderObjectID)
			if err != nil || num <= 0 {
				bindingErrs[b.ID] = ErrInvalidInput
				continue
			}
			prNumberByBinding[b.ID] = num
			prPreds = append(prPreds, sourcechange.And(
				sourcechange.SourceAppID(b.SourceAppID),
				sourcechange.RepositoryID(b.RepositoryID),
				sourcechange.Number(num),
			))
			prBindingIDs = append(prBindingIDs, b.ID)
			prSourceIDs = append(prSourceIDs, b.SourceAppID)
			prRepoIDs = append(prRepoIDs, b.RepositoryID)
			prNumbers = append(prNumbers, num)
		} else {
			nonPRSourceIDs = append(nonPRSourceIDs, b.SourceAppID)
			nonPRBindings = append(nonPRBindings, b)
		}
	}

	// 2. Batch-fetch SourceChange rows for PR bindings.
	sourceChangeRelease := make(map[prKey]string)
	if len(prPreds) > 0 {
		changes, err := tx.SourceChange.Query().
			Where(sourcechange.OrganizationID(org), sourcechange.Or(prPreds...)).
			Select(sourcechange.FieldSourceAppID, sourcechange.FieldRepositoryID, sourcechange.FieldNumber, sourcechange.FieldReleaseID).
			All(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, ch := range changes {
			if ch.ReleaseID != nil {
				sourceChangeRelease[prKey{ch.SourceAppID, ch.RepositoryID, ch.Number}] = *ch.ReleaseID
			}
		}
	}

	// 3. Batch-fetch explicit release.ingested outbox candidates for PR bindings (LIMIT 101 per binding).
	prCandidateCount := make(map[string]int, len(prBindingIDs))
	prCandidateReleases := make(map[string][]string, len(prBindingIDs))
	if len(prBindingIDs) > 0 {
		err := tx.PlatformQuery(ctx, `SELECT b.binding_id, o."aggregateId", o.payload->>'associationCutoff'
			FROM unnest($2::text[], $3::text[], $4::text[], $5::int[]) AS b(binding_id, source_app_id, repo_id, pr_num)
			CROSS JOIN LATERAL (
				SELECT oe."aggregateId", oe.payload
				FROM outbox_event oe
				WHERE oe."organizationId" = $1
				  AND oe.type = 'release.ingested'
				  AND oe.payload->>'sourceAppId' = b.source_app_id
				  AND oe.payload->>'associationRepository' = b.repo_id
				  AND oe.payload->'associationNumbers' @> to_jsonb(b.pr_num)
				LIMIT 101
			) o`, []any{org, prBindingIDs, prSourceIDs, prRepoIDs, prNumbers}, func(row sql.ColumnScanner) error {
			var bindingID, aggregateID string
			var cutoffText stdsql.NullString
			if err := row.Scan(&bindingID, &aggregateID, &cutoffText); err != nil {
				return err
			}
			prCandidateCount[bindingID]++
			if cutoffText.Valid {
				if cutoff, err := time.Parse(time.RFC3339Nano, cutoffText.String); err == nil && !occurredAtByBinding[bindingID].After(cutoff) {
					prCandidateReleases[bindingID] = append(prCandidateReleases[bindingID], aggregateID)
				}
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}

	// 4. Batch-fetch FrontendSource & FrontendActivation IDs for non-PR bindings (LIMIT 201 per binding).
	frontendByID := make(map[string]*ent.FrontendSource)
	activationIDsByBinding := make(map[string][]string)
	if len(nonPRSourceIDs) > 0 {
		frontends, err := tx.FrontendSource.Query().
			Where(frontendsource.OrganizationID(org), frontendsource.IDIn(sortedUnique(nonPRSourceIDs)...)).
			All(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, fe := range frontends {
			frontendByID[fe.ID] = fe
		}
		var feBindingIDs, feSourceIDs, feDeployIDs []string
		for _, b := range nonPRBindings {
			if frontendByID[b.SourceAppID] != nil {
				feBindingIDs = append(feBindingIDs, b.ID)
				feSourceIDs = append(feSourceIDs, b.SourceAppID)
				feDeployIDs = append(feDeployIDs, b.ProviderObjectID)
			}
		}
		if len(feBindingIDs) > 0 {
			err := tx.PlatformQuery(ctx, `SELECT b.binding_id, a.id
				FROM unnest($2::text[], $3::text[], $4::text[]) AS b(binding_id, source_id, deployment_id)
				CROSS JOIN LATERAL (
					SELECT fa.id
					FROM frontend_activation fa
					WHERE fa."organizationId" = $1
					  AND fa."sourceId" = b.source_id
					  AND fa.snapshot->>'deploymentId' = b.deployment_id
					LIMIT 201
				) a`, []any{org, feBindingIDs, feSourceIDs, feDeployIDs}, func(row sql.ColumnScanner) error {
				var bindingID, activationID string
				if err := row.Scan(&bindingID, &activationID); err != nil {
					return err
				}
				activationIDsByBinding[bindingID] = append(activationIDsByBinding[bindingID], activationID)
				return nil
			})
			if err != nil {
				return nil, nil, err
			}
		}
	}

	// 5. Build idempotency keys per binding and batch-fetch matching OutboxEvent rows.
	keysByBinding := make(map[string][]string, len(bindings))
	var allKeys []string
	for _, b := range bindings {
		if movedSet[b.ID] || bindingErrs[b.ID] != nil {
			continue
		}
		prefix := "source:" + b.SourceAppID + ":"
		var keys []string
		if b.ObjectKind == releasesourcebinding.ObjectKindPULL_REQUEST {
			if prCandidateCount[b.ID] > 100 {
				bindingErrs[b.ID] = &SourceSelectionError{Reason: "SOURCE_ASSOCIATION_LIMIT", BindingID: &b.ID}
				continue
			}
			keys = append(keys, prefix+"pr:"+b.RepositoryID+":"+b.ProviderObjectID)
		} else {
			if b.Provider == "github" {
				semantic := prefix + "deployment:" + b.RepositoryID + ":" + b.ProviderObjectID
				keys = append(keys, semantic+":success", semantic+":qualified")
			}
			if fe := frontendByID[b.SourceAppID]; fe != nil {
				acts := activationIDsByBinding[b.ID]
				if len(acts) > 200 {
					bindingErrs[b.ID] = &SourceSelectionError{Reason: "SOURCE_ASSOCIATION_LIMIT", BindingID: &b.ID}
					continue
				}
				fePrefix := "source:" + frontendGitHubSourceID(fe) + ":frontend:"
				for _, actID := range acts {
					keys = append(keys, fePrefix+actID)
				}
			}
		}
		if len(keys) > 0 {
			keysByBinding[b.ID] = keys
			allKeys = append(allKeys, keys...)
		}
	}
	aggByKey := make(map[string][]string)
	if len(allKeys) > 0 {
		events, err := tx.OutboxEvent.Query().
			Where(outboxevent.OrganizationID(org), outboxevent.Type("release.ingested"), outboxevent.IdempotencyKeyIn(sortedUnique(allKeys)...)).
			Select(outboxevent.FieldIdempotencyKey, outboxevent.FieldAggregateID).
			All(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, event := range events {
			aggByKey[event.IdempotencyKey] = append(aggByKey[event.IdempotencyKey], event.AggregateID)
		}
	}

	// 6. Collect all raw release IDs across all bindings and resolve canonical IDs in one CTE query.
	rawByBinding := make(map[string][]string, len(bindings))
	var allReleaseIDs []string
	for _, b := range bindings {
		if bindingErrs[b.ID] != nil {
			continue
		}
		if movedSet[b.ID] {
			rawByBinding[b.ID] = []string{*b.CanonicalReleaseID}
			allReleaseIDs = append(allReleaseIDs, *b.CanonicalReleaseID)
			continue
		}
		var ids []string
		if b.CanonicalReleaseID != nil {
			ids = append(ids, *b.CanonicalReleaseID)
		}
		if b.ObjectKind == releasesourcebinding.ObjectKindPULL_REQUEST {
			if relID := sourceChangeRelease[prKey{b.SourceAppID, b.RepositoryID, prNumberByBinding[b.ID]}]; relID != "" {
				ids = append(ids, relID)
			}
			ids = append(ids, prCandidateReleases[b.ID]...)
		}
		for _, k := range keysByBinding[b.ID] {
			ids = append(ids, aggByKey[k]...)
		}
		rawByBinding[b.ID] = ids
		allReleaseIDs = append(allReleaseIDs, ids...)
	}
	canonicalMap, err := canonicalReleaseMap(ctx, tx.Client(), org, allReleaseIDs)
	if err != nil {
		return nil, nil, err
	}
	for _, b := range bindings {
		if bindingErrs[b.ID] != nil {
			continue
		}
		raw := rawByBinding[b.ID]
		mapped := make([]string, 0, len(raw))
		for _, id := range raw {
			if canon := canonicalMap[id]; canon != "" {
				mapped = append(mapped, canon)
			} else {
				mapped = append(mapped, id)
			}
		}
		result[b.ID] = sortedUnique(mapped)
	}
	return result, bindingErrs, nil
}

// Selection and regrouping hold the same live source authority through commitment.
func lockReleaseSources(ctx context.Context, tx *ent.Tx, org string, bindings []*ent.ReleaseSourceBinding) error {
	if len(bindings) == 0 {
		return nil
	}
	sourceIDs := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		sourceIDs = append(sourceIDs, binding.SourceAppID)
	}
	frontends, err := tx.FrontendSource.Query().Where(frontendsource.OrganizationID(org), frontendsource.IDIn(sortedUnique(sourceIDs)...)).All(ctx)
	if err != nil {
		return err
	}
	frontendByID := make(map[string]*ent.FrontendSource, len(frontends))
	for _, frontend := range frontends {
		frontendByID[frontend.ID] = frontend
		if frontend.GithubSourceID != "" {
			sourceIDs = append(sourceIDs, frontend.GithubSourceID)
		}
	}
	allSourceIDs := sortedUnique(sourceIDs)
	if len(allSourceIDs) == 0 {
		return nil
	}
	// Foreign-key writes need this lock too; take it once before locking sources.
	if _, err := tx.PlatformExec(ctx, `SELECT id FROM organization WHERE id=$1 FOR KEY SHARE`, org); err != nil {
		return err
	}
	sources, err := tx.SourceApp.Query().Where(
		sourceapp.OrganizationID(org),
		sourceapp.IDIn(allSourceIDs...),
		func(s *sql.Selector) { s.For(sql.LockNoKeyUpdate) },
	).Order(ent.Asc(sourceapp.FieldID)).All(ctx)
	if err != nil {
		return err
	}
	if len(sources) != len(allSourceIDs) {
		return publishing.ErrNotFound
	}
	installIDs := make([]string, 0, len(sources))
	for _, source := range sources {
		if source.GithubInstallationID != nil {
			installIDs = append(installIDs, *source.GithubInstallationID)
		}
	}
	if len(installIDs) > 0 {
		if _, err := tx.PlatformExec(ctx, `SELECT id FROM github_installation WHERE id = ANY($1::text[]) ORDER BY id FOR SHARE`, sortedUnique(installIDs)); err != nil {
			return err
		}
	}
	accessErrors, err := checkReleaseSourcesAccess(ctx, tx.Client(), org, sources, frontendByID)
	if err != nil {
		return err
	}
	for _, id := range allSourceIDs {
		if err := accessErrors[id]; err != nil {
			if errors.Is(err, publishing.ErrForbidden) || errors.Is(err, publishing.ErrInvalidState) || errors.Is(err, publishing.ErrNotFound) {
				return &SourceSelectionError{Reason: "SOURCE_UNAVAILABLE"}
			}
			return err
		}
	}
	return nil
}

// lockReleaseSourcesBestEffort acquires the same workspace, source, and GitHub
// installation authority locks as lockReleaseSources in batch, while tolerating
// missing or unavailable sources (used when withdrawing unavailable evidence).
func lockReleaseSourcesBestEffort(ctx context.Context, tx *ent.Tx, org string, bindings []*ent.ReleaseSourceBinding) error {
	if len(bindings) == 0 {
		return nil
	}
	sourceIDs := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		sourceIDs = append(sourceIDs, binding.SourceAppID)
	}
	frontends, err := tx.FrontendSource.Query().Where(frontendsource.OrganizationID(org), frontendsource.IDIn(sortedUnique(sourceIDs)...)).All(ctx)
	if err != nil {
		return err
	}
	for _, frontend := range frontends {
		if frontend.GithubSourceID != "" {
			sourceIDs = append(sourceIDs, frontend.GithubSourceID)
		}
	}
	allSourceIDs := sortedUnique(sourceIDs)
	if len(allSourceIDs) == 0 {
		return nil
	}
	if _, err := tx.PlatformExec(ctx, `SELECT id FROM organization WHERE id=$1 FOR KEY SHARE`, org); err != nil {
		return err
	}
	sources, err := tx.SourceApp.Query().Where(
		sourceapp.OrganizationID(org),
		sourceapp.IDIn(allSourceIDs...),
		func(s *sql.Selector) { s.For(sql.LockNoKeyUpdate) },
	).Order(ent.Asc(sourceapp.FieldID)).All(ctx)
	if err != nil {
		return err
	}
	installIDs := make([]string, 0, len(sources))
	for _, source := range sources {
		if source.GithubInstallationID != nil {
			installIDs = append(installIDs, *source.GithubInstallationID)
		}
	}
	if len(installIDs) > 0 {
		if _, err := tx.PlatformExec(ctx, `SELECT id FROM github_installation WHERE id = ANY($1::text[]) ORDER BY id FOR SHARE`, sortedUnique(installIDs)); err != nil {
			return err
		}
	}
	return nil
}
