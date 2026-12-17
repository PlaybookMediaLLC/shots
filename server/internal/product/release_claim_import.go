package product

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/claimpathbinding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/evidencesource"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/evidenceversion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releaseclaim"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releaseclaimversion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasereadiness"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasespec"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releasefacts"
	"github.com/lucsky/cuid"
)

type ImportReleaseSpecInput struct {
	ExpectedRevision string `json:"expectedRevision"`
	SpecID           string `json:"specId"`
}

func (c *Configuration) ImportReleaseSpecClaims(ctx context.Context, actor Actor, releaseID, key string, input ImportReleaseSpecInput) (*ReadinessMutation, error) {
	ctx = ensureActorViewer(ctx, actor)
	if input.SpecID != "" && !qualificationID(input.SpecID) {
		return nil, ErrInvalidInput
	}
	return c.materialCommand(ctx, actor, releaseID, key, input.ExpectedRevision, "release_claim.legacy_imported", input, readinessCommandPolicy{permission: "release:create"}, func(ctx context.Context, tx *ent.Tx, root *ent.ReleaseReadiness) ([]string, error) {
		if input.SpecID == "" {
			return backfillReleaseSpecClaims(ctx, tx, actor, root)
		}
		spec, err := tx.ReleaseSpec.Query().Where(releasespec.OrganizationID(actor.OrganizationID), releasespec.ReleaseID(releaseID), releasespec.ID(input.SpecID)).Only(ctx)
		if ent.IsNotFound(err) {
			return nil, publishing.ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		_, ids, err := importSpecClaims(ctx, tx, actor, spec, nil, false)
		if err != nil {
			return nil, err
		}
		return append([]string{spec.ID}, ids...), nil
	})
}

// Called in the existing spec transaction. Ordinary legacy approvals retain
// their history; this bridge can only create unresolved claim coverage.
func importNewReleaseSpec(ctx context.Context, tx *ent.Tx, actor Actor, spec, previous *ent.ReleaseSpec) error {
	enabled, err := qualificationEnabled(ctx, tx.Client(), actor.OrganizationID)
	if err != nil || !enabled {
		return err
	}
	if _, err := tx.PlatformExec(ctx, `SELECT id FROM platform_release_readiness WHERE "organizationId"=$1 AND "releaseId"=$2 FOR UPDATE`, actor.OrganizationID, spec.ReleaseID); err != nil {
		return err
	}
	root, err := tx.ReleaseReadiness.Query().Where(releasereadiness.OrganizationID(actor.OrganizationID), releasereadiness.ReleaseID(spec.ReleaseID)).Only(ctx)
	if ent.IsNotFound(err) {
		root, err = tx.ReleaseReadiness.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).SetReleaseID(spec.ReleaseID).Save(ctx)
	}
	if err != nil {
		return err
	}
	if root.HeadRevision == math.MaxInt64 {
		return publishing.ErrConflict
	}
	content, _, err := importSpecClaims(ctx, tx, actor, spec, previous, true)
	if err != nil {
		return err
	}
	if err := tx.ReleaseSpec.UpdateOneID(spec.ID).SetContent(content).Exec(ctx); err != nil {
		return err
	}
	spec.Content = content
	return tx.ReleaseReadiness.UpdateOneID(root.ID).AddHeadRevision(1).Exec(ctx)
}

func importSpecClaims(ctx context.Context, tx *ent.Tx, actor Actor, spec, previous *ent.ReleaseSpec, enrich bool) (json.RawMessage, []string, error) {
	existing, err := tx.ClaimPathBinding.Query().Where(claimpathbinding.OrganizationID(actor.OrganizationID), claimpathbinding.SpecID(spec.ID)).Order(ent.Asc(claimpathbinding.FieldLegacyPath)).All(ctx)
	if err != nil {
		return nil, nil, err
	}
	if len(existing) > 0 {
		ids := []string{}
		for _, binding := range existing {
			ids = append(ids, binding.ClaimVersionID)
		}
		return spec.Content, ids, nil
	}
	paths, document, err := releasefacts.LegacySpecClaims(spec.Content)
	if err != nil {
		return nil, nil, ErrInvalidInput
	}
	origin := "AI"
	if spec.Origin == "human" {
		origin = "HUMAN"
	}
	seen := map[string]bool{}
	ids := []string{}
	existingClaimIDs := []string{}
	existingVersionIDs := []string{}
	for i := range paths {
		path := &paths[i]
		if path.ClaimID != "" {
			if !qualificationID(path.ClaimID) || !qualificationID(path.ClaimVersionID) {
				return nil, nil, ErrInvalidInput
			}
			existingClaimIDs = append(existingClaimIDs, path.ClaimID)
			existingVersionIDs = append(existingVersionIDs, path.ClaimVersionID)
		}
	}
	claimsByID := make(map[string]*ent.ReleaseClaim, len(existingClaimIDs))
	if len(existingClaimIDs) > 0 {
		rows, err := tx.ReleaseClaim.Query().Where(
			releaseclaim.OrganizationID(actor.OrganizationID),
			releaseclaim.ReleaseID(spec.ReleaseID),
			releaseclaim.IDIn(sortedUnique(existingClaimIDs)...),
		).All(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, row := range rows {
			claimsByID[row.ID] = row
		}
	}
	versionsByID := make(map[string]*ent.ReleaseClaimVersion, len(existingVersionIDs))
	if len(existingVersionIDs) > 0 {
		rows, err := tx.ReleaseClaimVersion.Query().Where(
			releaseclaimversion.OrganizationID(actor.OrganizationID),
			releaseclaimversion.ReleaseID(spec.ReleaseID),
			releaseclaimversion.IDIn(sortedUnique(existingVersionIDs)...),
		).All(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, row := range rows {
			versionsByID[row.ID] = row
		}
	}
	type pendingVersion struct {
		claimID    string
		versionID  string
		number     int64
		text       string
		qualifiers releasefacts.ClaimQualifiers
		hash       string
	}
	var newClaimCreates []*ent.ReleaseClaimCreate
	var newVersions []pendingVersion
	var updateClaimIDs, updateVersionIDs []string
	bindingCreates := make([]*ent.ClaimPathBindingCreate, 0, len(paths))
	for i := range paths {
		path := &paths[i]
		var claimID string
		var versionID string
		qualifiers := releasefacts.ClaimQualifiers{}
		number := int64(1)
		if path.ClaimID != "" {
			if seen[path.ClaimID] {
				return nil, nil, ErrInvalidInput
			}
			claim := claimsByID[path.ClaimID]
			if claim == nil {
				return nil, nil, publishing.ErrNotFound
			}
			if claim.CurrentVersionID == nil || *claim.CurrentVersionID != path.ClaimVersionID {
				return nil, nil, publishing.ErrConflict
			}
			version := versionsByID[path.ClaimVersionID]
			if version == nil || version.ClaimID != claim.ID {
				return nil, nil, publishing.ErrNotFound
			}
			claimID = claim.ID
			if version.Text != path.Text {
				if version.Version == math.MaxInt64 {
					return nil, nil, publishing.ErrConflict
				}
				qualifiers, number = version.Qualifiers, version.Version+1
			} else {
				versionID = version.ID
			}
		} else {
			claimID = cuid.New()
			newClaimCreates = append(newClaimCreates, tx.ReleaseClaim.Create().SetID(claimID).SetOrganizationID(actor.OrganizationID).SetReleaseID(spec.ReleaseID))
		}
		seen[claimID] = true
		if versionID == "" {
			hash, _, err := releasefacts.CanonicalHash("shots.claim.v1", struct {
				Text       string                       `json:"text"`
				Qualifiers releasefacts.ClaimQualifiers `json:"qualifiers"`
			}{path.Text, qualifiers})
			if err != nil {
				return nil, nil, ErrInvalidInput
			}
			versionID = cuid.New()
			newVersions = append(newVersions, pendingVersion{
				claimID:    claimID,
				versionID:  versionID,
				number:     number,
				text:       path.Text,
				qualifiers: qualifiers,
				hash:       hash,
			})
			updateClaimIDs = append(updateClaimIDs, claimID)
			updateVersionIDs = append(updateVersionIDs, versionID)
		}
		path.ClaimID, path.ClaimVersionID = claimID, versionID
		bindingCreates = append(bindingCreates, tx.ClaimPathBinding.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).SetReleaseID(spec.ReleaseID).SetSpecID(spec.ID).SetLegacyPath(path.Path).SetClaimID(claimID).SetClaimVersionID(versionID))
		ids = append(ids, versionID)
	}
	if len(newClaimCreates) > 0 {
		if err := tx.ReleaseClaim.CreateBulk(newClaimCreates...).Exec(ctx); err != nil {
			return nil, nil, err
		}
	}
	if len(newVersions) > 0 {
		versionCreates := make([]*ent.ReleaseClaimVersionCreate, 0, len(newVersions))
		for _, v := range newVersions {
			versionCreates = append(versionCreates, tx.ReleaseClaimVersion.Create().
				SetID(v.versionID).
				SetOrganizationID(actor.OrganizationID).
				SetReleaseID(spec.ReleaseID).
				SetClaimID(v.claimID).
				SetVersion(v.number).
				SetNillableSpecID(&spec.ID).
				SetText(v.text).
				SetQualifiers(v.qualifiers).
				SetContentSha256(v.hash).
				SetOrigin(releaseclaimversion.Origin(origin)).
				SetAuthorID(actor.UserID))
		}
		if err := tx.ReleaseClaimVersion.CreateBulk(versionCreates...).Exec(ctx); err != nil {
			return nil, nil, err
		}
	}
	if len(updateClaimIDs) > 0 {
		if _, err := tx.PlatformExec(ctx,
			`UPDATE platform_release_claim AS c
			SET "currentVersionId" = v.version_id, "currentSupportSetId" = NULL, "currentDecisionId" = NULL
			FROM unnest($3::text[], $4::text[]) AS v(claim_id, version_id)
			WHERE c."organizationId" = $1 AND c."releaseId" = $2 AND c.id = v.claim_id`,
			actor.OrganizationID, spec.ReleaseID, updateClaimIDs, updateVersionIDs); err != nil {
			return nil, nil, err
		}
	}
	if len(bindingCreates) > 0 {
		if _, err := tx.ClaimPathBinding.CreateBulk(bindingCreates...).Save(ctx); err != nil {
			return nil, nil, err
		}
	}
	if previous != nil {
		bindings, err := tx.ClaimPathBinding.Query().Where(claimpathbinding.OrganizationID(actor.OrganizationID), claimpathbinding.SpecID(previous.ID)).All(ctx)
		if err != nil {
			return nil, nil, err
		}
		var staleClaimIDs, staleVersionIDs []string
		for _, binding := range bindings {
			if !seen[binding.ClaimID] {
				staleClaimIDs = append(staleClaimIDs, binding.ClaimID)
				staleVersionIDs = append(staleVersionIDs, binding.ClaimVersionID)
			}
		}
		if len(staleClaimIDs) > 0 {
			if _, err := tx.PlatformExec(ctx,
				`UPDATE platform_release_claim AS c SET "currentDecisionId" = NULL
				FROM unnest($3::text[], $4::text[]) AS v(claim_id, version_id)
				WHERE c."organizationId" = $1 AND c."releaseId" = $2 AND c.id = v.claim_id AND c."currentVersionId" = v.version_id`,
				actor.OrganizationID, spec.ReleaseID, staleClaimIDs, staleVersionIDs); err != nil {
				return nil, nil, err
			}
		}
	}
	if err := importLegacySpecSources(ctx, tx, actor, spec); err != nil {
		return nil, nil, err
	}
	if !enrich {
		return spec.Content, ids, nil
	}
	content, err := releasefacts.BindSpecClaims(document, paths)
	return content, ids, err
}

// Legacy labels are namespaced by immutable spec ID. They remain unverified
// imported text; neither a source label nor an old spec approval proves support.
func importLegacySpecSources(ctx context.Context, tx *ent.Tx, actor Actor, spec *ent.ReleaseSpec) error {
	var sources []struct {
		ID        string `json:"id"`
		Excerpt   string `json:"excerpt"`
		URL       string `json:"url"`
		Status    string `json:"status"`
		FetchedAt string `json:"fetchedAt"`
	}
	if json.Unmarshal(spec.Sources, &sources) != nil || len(sources) > 100 {
		return ErrInvalidInput
	}
	type preparedSource struct {
		itemID    string
		excerpt   string
		text      string
		sourceURL *string
		identity  string
		observed  time.Time
	}
	seen := map[string]bool{}
	prepared := make([]preparedSource, 0, len(sources))
	identities := make([]string, 0, len(sources))
	now := time.Now()
	for _, item := range sources {
		if item.Status != "ok" || item.Excerpt == "" {
			continue
		}
		if !qualificationID(item.ID) || seen[item.ID] {
			return ErrInvalidInput
		}
		seen[item.ID] = true
		text, err := releasefacts.NormalizeEvidenceText(item.Excerpt)
		if err != nil {
			return ErrInvalidInput
		}
		var sourceURL *string
		if item.URL != "" && item.URL != "brief" {
			u := item.URL
			sourceURL = &u
			if !evidenceReferenceURL(sourceURL) {
				return ErrInvalidInput
			}
		}
		identity := releasefacts.ByteHash([]byte("legacy:" + spec.ID + ":" + item.ID))
		observed := spec.CreatedAt
		if at, err := time.Parse(time.RFC3339, item.FetchedAt); err == nil && !at.After(now.Add(time.Minute)) {
			observed = at
		}
		prepared = append(prepared, preparedSource{
			itemID:    item.ID,
			excerpt:   item.Excerpt,
			text:      text,
			sourceURL: sourceURL,
			identity:  identity,
			observed:  observed,
		})
		identities = append(identities, identity)
	}
	if len(prepared) == 0 {
		return nil
	}
	existingIdentities, err := tx.EvidenceSource.Query().Where(
		evidencesource.OrganizationID(actor.OrganizationID),
		evidencesource.KindEQ(evidencesource.KindTEXT),
		evidencesource.IdentitySha256In(identities...),
	).Select(evidencesource.FieldIdentitySha256).Strings(ctx)
	if err != nil {
		return err
	}
	existingSet := make(map[string]bool, len(existingIdentities))
	for _, id := range existingIdentities {
		existingSet[id] = true
	}
	sourceCreates := make([]*ent.EvidenceSourceCreate, 0, len(prepared))
	versionCreates := make([]*ent.EvidenceVersionCreate, 0, len(prepared))
	evidenceCreates := make([]*ent.ReleaseEvidenceCreate, 0, len(prepared))
	updateSourceIDs := make([]string, 0, len(prepared))
	updateVersionIDs := make([]string, 0, len(prepared))
	for _, entry := range prepared {
		if existingSet[entry.identity] {
			continue
		}
		sourceID := cuid.New()
		versionID := cuid.New()
		sourceCreates = append(sourceCreates, tx.EvidenceSource.Create().SetID(sourceID).SetOrganizationID(actor.OrganizationID).SetKind(evidencesource.KindTEXT).SetIdentitySha256(entry.identity).SetChangeSequence(0))
		versionCreates = append(versionCreates, tx.EvidenceVersion.Create().SetID(versionID).SetOrganizationID(actor.OrganizationID).SetSourceID(sourceID).SetFormat(evidenceversion.FormatTEXT).SetOrigin(evidenceversion.OriginAI).
			SetRawSha256(releasefacts.ByteHash([]byte(entry.excerpt))).SetNormalizedSha256(releasefacts.ByteHash([]byte(entry.text))).SetNormalizationVersion("legacy-text-v1").SetNormalizedText(entry.text).SetNillableSourceURL(entry.sourceURL).
			SetProviderRevision("legacy:"+spec.ID+":"+entry.itemID).SetByteLength(int64(len(entry.text))).SetObservedAt(entry.observed).SetAuthorID(actor.UserID))
		updateSourceIDs = append(updateSourceIDs, sourceID)
		updateVersionIDs = append(updateVersionIDs, versionID)
		evidenceCreates = append(evidenceCreates, tx.ReleaseEvidence.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).SetReleaseID(spec.ReleaseID).SetEvidenceVersionID(versionID).SetPurpose("Unverified legacy source "+entry.itemID+" from spec "+spec.ID).SetAttachedByUserID(actor.UserID))
	}
	if len(sourceCreates) == 0 {
		return nil
	}
	if _, err := tx.EvidenceSource.CreateBulk(sourceCreates...).Save(ctx); err != nil {
		return err
	}
	if _, err := tx.EvidenceVersion.CreateBulk(versionCreates...).Save(ctx); err != nil {
		return err
	}
	if _, err := tx.PlatformExec(ctx,
		`UPDATE platform_evidence_source AS s SET "currentVersionId" = v.version_id, "changeSequence" = 1
		FROM unnest($2::text[], $3::text[]) AS v(source_id, version_id)
		WHERE s."organizationId" = $1 AND s.id = v.source_id`,
		actor.OrganizationID, updateSourceIDs, updateVersionIDs); err != nil {
		return err
	}
	if _, err := tx.ReleaseEvidence.CreateBulk(evidenceCreates...).Save(ctx); err != nil {
		return err
	}
	return nil
}

// Five specs bound row creation within the command deadline; the durable cursor
// advances in the same transaction. Invalid legacy rows never partially import.
func backfillReleaseSpecClaims(ctx context.Context, tx *ent.Tx, actor Actor, root *ent.ReleaseReadiness) ([]string, error) {
	progress := root.ClaimImportProgress
	if progress.Done {
		return []string{root.ID}, nil
	}
	query := tx.ReleaseSpec.Query().Where(releasespec.OrganizationID(actor.OrganizationID), releasespec.ReleaseID(root.ReleaseID))
	if progress.Cursor != "" {
		at, id, err := decodeTimeCursor(progress.Cursor)
		if err != nil {
			return nil, err
		}
		query.Where(releasespec.Or(releasespec.CreatedAtGT(at), releasespec.And(releasespec.CreatedAtEQ(at), releasespec.IDGT(id))))
	}
	specs, err := query.Order(ent.Asc(releasespec.FieldCreatedAt), ent.Asc(releasespec.FieldID)).Limit(6).All(ctx)
	if err != nil {
		return nil, err
	}
	progress.Done = len(specs) <= 5
	if len(specs) > 5 {
		specs = specs[:5]
	}
	boundSpecs := map[string]bool{}
	if len(specs) > 0 {
		specIDs := make([]string, len(specs))
		for i, spec := range specs {
			specIDs[i] = spec.ID
		}
		existingSpecIDs, err := tx.ClaimPathBinding.Query().Where(
			claimpathbinding.OrganizationID(actor.OrganizationID),
			claimpathbinding.SpecIDIn(specIDs...),
		).Select(claimpathbinding.FieldSpecID).Strings(ctx)
		if err != nil {
			return nil, err
		}
		for _, specID := range existingSpecIDs {
			boundSpecs[specID] = true
		}
	}
	progress.InvalidSpecIDs = []string{}
	for _, spec := range specs {
		if boundSpecs[spec.ID] {
			progress.Skipped++
		} else {
			if _, err := tx.PlatformExec(ctx, "SAVEPOINT legacy_claim_import"); err != nil {
				return nil, err
			}
			_, _, importErr := importSpecClaims(ctx, tx, actor, spec, nil, false)
			if importErr != nil {
				if !errors.Is(importErr, ErrInvalidInput) && !errors.Is(importErr, publishing.ErrConflict) && !errors.Is(importErr, publishing.ErrNotFound) {
					return nil, importErr
				}
				if _, err := tx.PlatformExec(ctx, "ROLLBACK TO SAVEPOINT legacy_claim_import"); err != nil {
					return nil, err
				}
				progress.Invalid++
				progress.InvalidSpecIDs = append(progress.InvalidSpecIDs, spec.ID)
			} else {
				progress.Imported++
			}
			if _, err := tx.PlatformExec(ctx, "RELEASE SAVEPOINT legacy_claim_import"); err != nil {
				return nil, err
			}
		}
		progress.Cursor = encodeTimeCursor(spec.CreatedAt, spec.ID)
	}
	if err := tx.ReleaseReadiness.UpdateOneID(root.ID).SetClaimImportProgress(progress).Exec(ctx); err != nil {
		return nil, err
	}
	return []string{root.ID}, nil
}
