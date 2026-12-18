package product

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"slices"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/kitartifactrevision"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/kitrevision"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasereadiness"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releasefacts"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releasekits"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/workspaceplan"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/workspaceroles"
)

// KitDispatcher decouples slow release-kit preparation and export builds from
// the global outbox dispatcher by launching durable Temporal workflows.
type KitDispatcher interface {
	StartKitPrepare(ctx context.Context, organizationID, revisionID string) error
	StartKitExport(ctx context.Context, organizationID, exportID string) error
}

// WithKitDispatcher configures durable background execution for release kits.
func (c *Configuration) WithKitDispatcher(dispatcher KitDispatcher) *Configuration {
	c.kitDispatcher = dispatcher
	return c
}

// ProcessKitPreparation executes a release-kit preparation job.
func (c *Configuration) ProcessKitPreparation(ctx context.Context, org, id string) error {
	ctx = ensureOrgViewer(ctx, org)
	return c.processKitPreparation(ctx, org, id)
}

// ProcessKitExport executes a release-kit export bundle build.
func (c *Configuration) ProcessKitExport(ctx context.Context, org, id string) error {
	ctx = ensureOrgViewer(ctx, org)
	return c.processKitExport(ctx, org, id)
}

type KitRenderRequest struct {
	OrganizationID string                     `json:"organizationId"`
	ArtifactID     string                     `json:"artifactId"`
	Snapshot       releasekits.NativeSnapshot `json:"snapshot"`
	// Pinned bytes are resolved by the Go owner, either as signed storage URLs
	// (preferred, avoiding 140 MiB base64 JSON payloads) or inline data URIs.
	Assets     map[string]string `json:"assets"`
	AssetURLs  map[string]string `json:"assetUrls,omitempty"`
	AssetPaths map[string]string `json:"assetPaths"`
}
type KitRenderOutput struct {
	Body            []byte `json:"body"`
	MediaType       string `json:"mediaType"`
	RendererVersion string `json:"rendererVersion"`
}
type kitSnapshotRenderer interface {
	RenderKit(context.Context, KitRenderRequest) (KitRenderOutput, error)
}

// Jobs carry persisted delegation and current membership, never an expiring
// browser cookie. Revocation and organization deletion hold the same locks.
func (c *Configuration) kitJobTransaction(ctx context.Context, org, releaseID, revisionID, userID, permission string, apply func(context.Context, *ent.Tx, *ent.ReleaseReadiness, *ent.KitRevision) error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.PlatformExec(ctx, `SET LOCAL lock_timeout = '2s'`); err != nil {
		return err
	}
	found, err := workspaceplan.LockWorkspace(ctx, tx, org)
	if err != nil {
		return err
	}
	if !found {
		return publishing.ErrNotFound
	}
	var memberID, role string
	var banned bool
	memberCount := 0
	if err := tx.PlatformQuery(ctx, `SELECT m.id, m.role, coalesce(u.banned, false)
		FROM member m
		JOIN "user" u ON u.id = m."userId"
		WHERE m."organizationId" = $1 AND m."userId" = $2
		FOR SHARE OF u, m`, []any{org, userID}, func(row entsql.ColumnScanner) error {
		memberCount++
		return row.Scan(&memberID, &role, &banned)
	}); err != nil {
		return err
	}
	if memberCount != 1 || banned {
		return publishing.ErrForbidden
	}
	roles := readRoles
	if permission == "release:create" {
		roles = launchEditRoles
	}
	if permission == "release:approve" {
		roles = launchApproveRoles
	}
	if !workspaceroles.Allows(role, roles...) {
		return publishing.ErrForbidden
	}
	denied, err := deniedPermissionsForMember(ctx, tx.Client(), org, memberID, role)
	if err != nil {
		return err
	}
	if slices.Contains(denied, permission) {
		return publishing.ErrForbidden
	}
	config := NewConfiguration(tx.Client())
	if err := config.auth.AuthorizeWorkspace(ctx, org); err != nil {
		return err
	}
	if err := config.requireWorkspaceFeature(ctx, org, "release:create"); err != nil {
		return err
	}
	enabled, err := qualificationEnabled(ctx, tx.Client(), org)
	if err != nil {
		return err
	}
	if !enabled {
		return publishing.ErrForbidden
	}
	if err := lockKitDependencies(ctx, tx, org, releaseID, revisionID); err != nil {
		return err
	}
	if _, err := tx.PlatformExec(ctx, `SELECT id FROM release WHERE "organizationId"=$1 AND id=$2 FOR SHARE`, org, releaseID); err != nil {
		return err
	}
	root, err := tx.ReleaseReadiness.Query().Where(releasereadiness.OrganizationID(org), releasereadiness.ReleaseID(releaseID)).ForUpdate().Only(ctx)
	if err != nil {
		return err
	}
	revision, err := loadKitRevision(ctx, tx.Client(), org, releaseID, revisionID)
	if err != nil {
		return err
	}
	if err := apply(ctx, tx, root, revision); err != nil {
		return err
	}
	return tx.Commit()
}

func (c *Configuration) processKitPreparation(ctx context.Context, org, id string) error {
	ctx = ensureOrgViewer(ctx, org)
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	revision, err := c.client.KitRevision.Query().Where(kitrevision.OrganizationID(org), kitrevision.ID(id)).Only(ctx)
	if ent.IsNotFound(err) {
		return ErrNotEligible
	}
	if err != nil {
		return err
	}
	if revision.State != kitrevision.StateBUILDING {
		return nil
	}
	var artifacts []*ent.KitArtifactRevision
	err = c.kitJobTransaction(ctx, org, revision.ReleaseID, id, revision.RequestedByUserID, "release:create", func(ctx context.Context, tx *ent.Tx, root *ent.ReleaseReadiness, current *ent.KitRevision) error {
		if current.State != kitrevision.StateBUILDING {
			return publishing.ErrInvalidState
		}
		snapshot, rows, _, err := loadKitReadiness(ctx, tx.Client(), Actor{OrganizationID: org}, root, current)
		if err != nil {
			return err
		}
		if !snapshot.Current {
			return publishing.ErrInvalidState
		}
		artifacts = rows
		return nil
	})
	if err != nil {
		return c.failKitPreparation(ctx, revision, kitFailureCode(err))
	}
	if c.objects == nil {
		return c.failKitPreparation(ctx, revision, "STORAGE_UNAVAILABLE")
	}
	type pendingArtifact struct {
		artifact *ent.KitArtifactRevision
		output   KitRenderOutput
		hash     string
		key      string
	}
	var pending []pendingArtifact
	var total int64
	for _, a := range artifacts {
		if a.PreparedAt != nil {
			if err := c.verifyKitObject(ctx, optionalString(a.OutputKey), optionalString(a.OutputSha256), a.OutputBytes); err != nil {
				return c.failKitPreparation(ctx, revision, "OUTPUT_MISSING")
			}
			total += a.OutputBytes
			continue
		}
		paths := map[string]string{}
		for _, image := range artifacts {
			if image.Snapshot.Kind == "ASSET" && image.AudienceID == a.AudienceID {
				paths[image.Snapshot.SourceID] = kitManifestArtifact(image).FileName
			}
		}
		output, err := c.renderKitArtifact(ctx, org, a, paths)
		if err != nil {
			return c.failKitPreparation(ctx, revision, kitFailureCode(err))
		}
		total += int64(len(output.Body))
		if total > releasekits.MaxBundleBytes {
			return c.failKitPreparation(ctx, revision, "BUNDLE_TOO_LARGE")
		}
		hash := releasefacts.ByteHash(output.Body)
		key := "org/" + revision.OrganizationID + "/release-kits/artifacts/" + a.ID + "/" + hash
		pending = append(pending, pendingArtifact{artifact: a, output: output, hash: hash, key: key})
	}
	if total > releasekits.MaxBundleBytes {
		return c.failKitPreparation(ctx, revision, "BUNDLE_TOO_LARGE")
	}
	// Reserve all output keys and storage quota in one transaction before S3 I/O
	// so crash leftovers remain discoverable while avoiding 2*N lock-chain txs.
	if len(pending) > 0 {
		err = c.kitJobTransaction(ctx, revision.OrganizationID, revision.ReleaseID, revision.ID, revision.RequestedByUserID, "release:create", func(ctx context.Context, tx *ent.Tx, root *ent.ReleaseReadiness, current *ent.KitRevision) error {
			if current.State != kitrevision.StateBUILDING {
				return publishing.ErrInvalidState
			}
			pendingIDs := make([]string, len(pending))
			for i, p := range pending {
				pendingIDs[i] = p.artifact.ID
			}
			rows, err := tx.KitArtifactRevision.Query().Where(
				kitartifactrevision.OrganizationID(revision.OrganizationID),
				kitartifactrevision.IDIn(pendingIDs...),
			).All(ctx)
			if err != nil {
				return err
			}
			byID := make(map[string]*ent.KitArtifactRevision, len(rows))
			for _, row := range rows {
				byID[row.ID] = row
			}
			var reserveBytes int
			toReserve := make([]pendingArtifact, 0, len(pending))
			for _, p := range pending {
				row := byID[p.artifact.ID]
				if row == nil {
					return publishing.ErrNotFound
				}
				if row.OutputSha256 != nil {
					if *row.OutputSha256 != p.hash {
						return ErrRendererRefused
					}
					continue
				}
				reserveBytes += len(p.output.Body)
				toReserve = append(toReserve, p)
			}
			if len(toReserve) > 0 {
				entitlement, err := tx.WorkspaceEntitlement.Get(ctx, revision.OrganizationID)
				if err != nil && !ent.IsNotFound(err) {
					return err
				}
				plan, _, _ := evaluateBootstrapEntitlement(entitlement, time.Now().UTC())
				if err := reserveStorage(ctx, tx, revision.OrganizationID, plan, reserveBytes); err != nil {
					return err
				}
				ids := make([]string, len(toReserve))
				keys := make([]string, len(toReserve))
				hashes := make([]string, len(toReserve))
				sizes := make([]int64, len(toReserve))
				mediaTypes := make([]string, len(toReserve))
				rendererVersions := make([]string, len(toReserve))
				for i, p := range toReserve {
					ids[i] = p.artifact.ID
					keys[i] = p.key
					hashes[i] = p.hash
					sizes[i] = int64(len(p.output.Body))
					mediaTypes[i] = p.output.MediaType
					rendererVersions[i] = p.output.RendererVersion
				}
				if _, err := tx.PlatformExec(ctx, `UPDATE platform_kit_artifact_revision AS a
					SET "outputKey" = v.output_key,
					    "outputSha256" = v.output_sha256,
					    "outputBytes" = v.output_bytes,
					    "mediaType" = v.media_type,
					    "rendererVersion" = v.renderer_version
					FROM unnest($2::text[], $3::text[], $4::text[], $5::bigint[], $6::text[], $7::text[])
					  AS v(id, output_key, output_sha256, output_bytes, media_type, renderer_version)
					WHERE a."organizationId" = $1 AND a.id = v.id`,
					revision.OrganizationID, ids, keys, hashes, sizes, mediaTypes, rendererVersions); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return c.failKitPreparation(ctx, revision, kitFailureCode(err))
		}
		succeededIDs := make([]string, 0, len(pending))
		// On partial failure, durably mark completed uploads prepared and release
		// storage reservations for artifacts whose PUT was never attempted (the
		// failed artifact itself retains OutputKey so cleanup can reap any orphan).
		reconcilePartialProgress := func(failedIdx int) {
			unattemptedIDs := make([]string, 0, max(0, len(pending)-failedIdx-1))
			for j := failedIdx + 1; j < len(pending); j++ {
				if pending[j].artifact.OutputSha256 == nil {
					unattemptedIDs = append(unattemptedIDs, pending[j].artifact.ID)
				}
			}
			if len(succeededIDs) == 0 && len(unattemptedIDs) == 0 {
				return
			}
			reconcileCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_ = c.kitJobTransaction(reconcileCtx, revision.OrganizationID, revision.ReleaseID, revision.ID, revision.RequestedByUserID, "release:create", func(txCtx context.Context, tx *ent.Tx, _ *ent.ReleaseReadiness, current *ent.KitRevision) error {
				if current.State != kitrevision.StateBUILDING {
					return nil
				}
				if len(succeededIDs) > 0 {
					if err := tx.KitArtifactRevision.Update().
						Where(
							kitartifactrevision.OrganizationID(revision.OrganizationID),
							kitartifactrevision.IDIn(succeededIDs...),
							kitartifactrevision.PreparedAtIsNil(),
						).
						SetPreparedAt(time.Now().UTC()).
						Exec(txCtx); err != nil {
						return err
					}
				}
				if len(unattemptedIDs) > 0 {
					if err := tx.KitArtifactRevision.Update().
						Where(
							kitartifactrevision.OrganizationID(revision.OrganizationID),
							kitartifactrevision.IDIn(unattemptedIDs...),
							kitartifactrevision.PreparedAtIsNil(),
						).
						ClearOutputKey().
						ClearOutputSha256().
						SetOutputBytes(0).
						Exec(txCtx); err != nil {
						return err
					}
				}
				return nil
			})
		}
		for i := range pending {
			p := &pending[i]
			size := int64(len(p.output.Body))
			if err := c.objects.Put(ctx, p.key, p.output.MediaType, bytes.NewReader(p.output.Body)); err != nil {
				reconcilePartialProgress(i)
				return c.failKitPreparation(ctx, revision, kitFailureCode(err))
			}
			p.output.Body = nil
			if err := c.verifyKitObject(ctx, p.key, p.hash, size); err != nil {
				reconcilePartialProgress(i)
				return c.failKitPreparation(ctx, revision, kitFailureCode(err))
			}
			succeededIDs = append(succeededIDs, p.artifact.ID)
		}
	}
	err = c.kitJobTransaction(ctx, org, revision.ReleaseID, id, revision.RequestedByUserID, "release:create", func(ctx context.Context, tx *ent.Tx, root *ent.ReleaseReadiness, current *ent.KitRevision) error {
		if current.State != kitrevision.StateBUILDING {
			if current.PreparedAt != nil {
				return nil
			}
			return publishing.ErrInvalidState
		}
		now := time.Now().UTC()
		if len(pending) > 0 {
			idsToMark := make([]string, len(pending))
			for i, p := range pending {
				idsToMark[i] = p.artifact.ID
			}
			if err := tx.KitArtifactRevision.Update().
				Where(
					kitartifactrevision.OrganizationID(org),
					kitartifactrevision.IDIn(idsToMark...),
					kitartifactrevision.PreparedAtIsNil(),
				).
				SetPreparedAt(now).
				Exec(ctx); err != nil {
				return err
			}
		}
		snapshot, rows, _, err := loadKitReadiness(ctx, tx.Client(), Actor{OrganizationID: org}, root, current)
		if err != nil {
			return err
		}
		if !snapshot.Current {
			return publishing.ErrInvalidState
		}
		if len(snapshot.DependencyBlockers) > 0 {
			return kitBlocked(releasekits.Evaluate(snapshot))
		}
		manifest := current.Manifest
		manifest.Artifacts = []releasekits.Artifact{}
		var toCheck []releasekits.NativeSnapshot
		for _, a := range rows {
			if a.PreparedAt == nil {
				return ErrStorageUnavailable
			}
			// New snapshots must still match the inputs acknowledged before the
			// job. Reused prepared artifacts intentionally ignore scratch edits.
			wasNew := slices.ContainsFunc(artifacts, func(before *ent.KitArtifactRevision) bool { return before.ID == a.ID && before.PreparedAt == nil })
			if wasNew {
				toCheck = append(toCheck, a.Snapshot)
			}
			manifest.Artifacts = append(manifest.Artifacts, kitManifestArtifact(a))
		}
		if err := checkKitNativesCurrent(ctx, tx, org, toCheck); err != nil {
			return err
		}
		hash, canonical, err := releasefacts.CanonicalHash("shots.release-kit.v1", manifest)
		if err != nil {
			return err
		}
		return tx.KitRevision.UpdateOneID(id).SetManifest(manifest).SetManifestSha256(hash).SetManifestCanonical(string(canonical)).SetPreparedAt(now).SetState(kitrevision.StateREVIEWABLE).Exec(ctx)
	})
	if err != nil {
		return c.failKitPreparation(ctx, revision, kitFailureCode(err))
	}
	return nil
}

func kitFailureCode(err error) string {
	var conflict *QualificationError
	if errors.As(err, &conflict) {
		return conflict.Reason
	}
	var gate *KitReadinessError
	if errors.As(err, &gate) {
		return gate.Reason
	}
	if errors.Is(err, publishing.ErrForbidden) {
		return "REQUESTER_REVOKED"
	}
	if errors.Is(err, ErrStorageQuota) {
		return "STORAGE_QUOTA"
	}
	if errors.Is(err, ErrRendererRefused) || errors.Is(err, ErrInvalidInput) {
		return "RENDER_REFUSED"
	}
	return "PREPARATION_FAILED"
}

func (c *Configuration) failKitPreparation(ctx context.Context, revision *ent.KitRevision, code string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// Failure is durable product state, even when the requester's membership
	// was revoked. This cannot approve, export or create new work.
	_, err := c.client.KitRevision.Update().Where(kitrevision.OrganizationID(revision.OrganizationID), kitrevision.ID(revision.ID), kitrevision.StateEQ(kitrevision.StateBUILDING)).SetState(kitrevision.StateFAILED).SetFailureCode(code).Save(ctx)
	return err
}

func (c *Configuration) streamKitObject(ctx context.Context, key, hash string, size int64, dst io.Writer) error {
	if c.objects == nil || key == "" || size <= 0 || size > releasekits.MaxBundleBytes {
		return ErrStorageUnavailable
	}
	body, err := c.openObject(ctx, key)
	if err != nil {
		return err
	}
	defer body.Close()
	sum := sha256.New()
	var sink io.Writer = sum
	if dst != nil {
		sink = io.MultiWriter(sum, dst)
	}
	written, err := io.Copy(sink, io.LimitReader(body, size+1))
	if err != nil {
		return err
	}
	if written != size || hex.EncodeToString(sum.Sum(nil)) != hash {
		return ErrStorageUnavailable
	}
	return nil
}

func (c *Configuration) readKitObject(ctx context.Context, key, hash string, size int64) ([]byte, error) {
	if size <= 0 || size > releasekits.MaxBundleBytes {
		return nil, ErrStorageUnavailable
	}
	buf := bytes.NewBuffer(make([]byte, 0, size))
	if err := c.streamKitObject(ctx, key, hash, size, buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (c *Configuration) verifyKitObject(ctx context.Context, key, hash string, size int64) error {
	return c.streamKitObject(ctx, key, hash, size, nil)
}

type internalDownloadSigner interface {
	SignInternalDownload(ctx context.Context, key string) (string, error)
}

func isHTTPURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != ""
}

func (c *Configuration) renderKitArtifact(ctx context.Context, org string, a *ent.KitArtifactRevision, paths map[string]string) (KitRenderOutput, error) {
	if a.OutputKey != nil {
		body, err := c.readKitObject(ctx, *a.OutputKey, optionalString(a.OutputSha256), a.OutputBytes)
		if err == nil {
			return KitRenderOutput{Body: body, MediaType: a.MediaType, RendererVersion: a.RendererVersion}, nil
		}
	}
	result := KitRenderOutput{RendererVersion: releasekits.ExporterVersion}
	switch a.Snapshot.Kind {
	case "TEMPLATE":
		result.Body = []byte(a.Snapshot.Markdown)
		result.MediaType = "text/markdown; charset=utf-8"
	case "ASSET":
		if len(a.Snapshot.Assets) != 1 {
			return result, ErrInvalidInput
		}
		pin := a.Snapshot.Assets[0]
		body, err := c.readKitObject(ctx, pin.ObjectKey, pin.SHA256, pin.ByteLength)
		if err != nil {
			return result, err
		}
		result.Body, result.MediaType = body, pin.MediaType
	default:
		renderer, ok := c.automationRenderer.(kitSnapshotRenderer)
		if !ok {
			return result, ErrAutomationRendererUnavailable
		}
		if len(a.Snapshot.Assets) > 0 && c.objects == nil {
			return result, ErrStorageUnavailable
		}
		request := KitRenderRequest{
			OrganizationID: org,
			ArtifactID:     a.ID,
			Snapshot:       a.Snapshot,
			Assets:         map[string]string{},
			AssetURLs:      map[string]string{},
			AssetPaths:     paths,
		}
		signer, canSignInternal := c.objects.(internalDownloadSigner)
		for _, pin := range a.Snapshot.Assets {
			// Prefer internal-endpoint presigned URLs (R2_ENDPOINT, 5m TTL) so the
			// web container reaches storage directly without 140 MiB base64 JSON.
			if canSignInternal {
				if signed, signErr := signer.SignInternalDownload(ctx, pin.ObjectKey); signErr == nil && isHTTPURL(signed) {
					// CREATIVE snapshots independently download and verify byteLength + SHA-256
					// in Next.js; DRAFT snapshots skip downloading pixels so Go verifies here.
					if a.Snapshot.Kind != "CREATIVE" {
						if err := c.verifyKitObject(ctx, pin.ObjectKey, pin.SHA256, pin.ByteLength); err != nil {
							return result, err
						}
					}
					request.AssetURLs[pin.ID] = signed
					continue
				}
			}
			body, err := c.readKitObject(ctx, pin.ObjectKey, pin.SHA256, pin.ByteLength)
			if err != nil {
				return result, err
			}
			request.Assets[pin.ID] = encodeKitAsset(pin.MediaType, body)
		}
		var err error
		result, err = renderer.RenderKit(ctx, request)
		if err != nil {
			return result, err
		}
	}
	if len(result.Body) == 0 || len(result.Body) > releasekits.MaxBundleBytes || result.RendererVersion != releasekits.ExporterVersion {
		return result, ErrRendererRefused
	}
	if a.Kind == kitartifactrevision.KindSCREENSHOT {
		if !slices.Contains([]string{"image/png", "image/jpeg", "image/webp"}, result.MediaType) {
			return result, ErrRendererRefused
		}
		if err := verifyAssetBytes(result.MediaType, bytes.NewReader(result.Body)); err != nil {
			return result, err
		}
	} else if result.MediaType != "text/markdown; charset=utf-8" || len(result.Body) > releasekits.MaxDocumentBytes {
		return result, ErrRendererRefused
	}
	if a.OutputSha256 != nil && *a.OutputSha256 != releasefacts.ByteHash(result.Body) {
		return result, ErrRendererRefused
	}
	return result, nil
}
