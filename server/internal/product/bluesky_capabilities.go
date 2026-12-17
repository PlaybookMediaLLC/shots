package product

import (
	"context"
	"encoding/json"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/mediaresize"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialidentity"
)

// Use the same tenant-scoped, verified identity for scheduling and manual
// recovery. A DID on an arbitrary post is not proof of account ownership.
func verifiedBlueskyAccount(ctx context.Context, tx *ent.Tx, connection *ent.ChannelConnection) (string, *socialidentity.BlueskyCapabilities, error) {
	var did string
	var caps *socialidentity.BlueskyCapabilities
	err := tx.Client().PlatformQuery(ctx, `SELECT i."internalId", i."verifiedAccountKey", i."verifiedAccountKind",
		i."verifiedScopes", i."verifiedCapabilities", i."identityVerifiedAt"
		FROM channel_connection c
		JOIN social_tenant_binding b ON b."organizationId" = c."organizationId"
		JOIN "Integration" i ON i.id = c."externalAccountId" AND i."organizationId" = b."goOrganizationId"
		WHERE c.id = $1 AND c."organizationId" = $2 AND c.provider = 'social' AND i."providerIdentifier" = 'bluesky'`,
		[]any{connection.ID, connection.OrganizationID}, func(row entsql.ColumnScanner) error {
			var native string
			var key, kind *string
			var scopes, capabilities []byte
			var verified *time.Time
			if err := row.Scan(&native, &key, &kind, &scopes, &capabilities, &verified); err != nil {
				return err
			}
			if key == nil || kind == nil || verified == nil {
				return nil
			}
			proof := socialidentity.Verification{AccountKey: *key, AccountKind: *kind}
			if json.Unmarshal(scopes, &proof.GrantedScopes) == nil && json.Unmarshal(capabilities, &proof.Capabilities) == nil && proof.Validate("bluesky", native) == nil {
				did, caps = native, proof.Capabilities.Bluesky
			}
			return nil
		})

	return did, caps, err
}

// checkBlueskyTarget checks the original selection before the shared scheduler
// applies per-channel media limits. Unsupported content must never be dropped.
func checkBlueskyTarget(ctx context.Context, tx *ent.Tx, connection *ent.ChannelConnection, target ContentDraftScheduleTarget, ids []string, uploadedAssets map[string]*ent.Asset, cache *draftTargetCache) error {
	var caps *socialidentity.BlueskyCapabilities
	loaded := false
	if cache != nil && cache.blueskyCaps != nil {
		caps, loaded = cache.blueskyCaps[connection.ID]
	}
	if !loaded {
		var err error
		_, caps, err = verifiedBlueskyAccount(ctx, tx, connection)
		if err != nil {
			return err
		}
		if cache != nil {
			if cache.blueskyCaps == nil {
				cache.blueskyCaps = map[string]*socialidentity.BlueskyCapabilities{}
			}
			cache.blueskyCaps[connection.ID] = caps
		}
	}
	if caps == nil {
		return conflict("Reconnect Bluesky to verify this account's publishing permissions and limits.")
	}
	check := func(text string, selected []string) error {
		if err := socialidentity.CheckBlueskyText(text); err != nil {
			return conflict(err.Error())
		}
		if len(selected) > caps.MaxImages {
			return conflict("Choose up to four images or one MP4 video for each Bluesky post.")
		}
		if _, err := uniqueIDs(selected, contentDraftAssetLimit, "asset"); err != nil {
			return err
		}
		media := make([]socialidentity.BlueskyMedia, 0, len(selected))
		if len(selected) > 0 {
			rows := make([]*ent.Asset, 0, len(selected))
			seen := make(map[string]struct{}, len(selected))
			for _, id := range selected {
				row := uploadedAssets[id]
				if row == nil {
					return invalid("Every image must be an uploaded asset of this workspace.")
				}
				if _, dup := seen[id]; dup {
					return invalid("Select distinct uploaded files from this workspace.")
				}
				seen[id] = struct{}{}
				rows = append(rows, row)
			}
			for _, row := range rows {
				size := int64(row.Bytes)
				if mediaresize.Static(row.MediaType) && size <= mediaresize.MaxSourceBytes {
					limit := caps.ImageMaxBytes
					if caps.BlobUploadLimit != nil {
						limit = min(limit, *caps.BlobUploadLimit)
					}
					if limit >= 1024 {
						size = min(size, limit)
					}
				}
				media = append(media, socialidentity.BlueskyMedia{MIME: row.MediaType, Bytes: size})
			}
		}
		if err := socialidentity.CheckBlueskyMedia(*caps, media); err != nil {
			return conflict(err.Error())
		}
		return nil
	}
	if err := check(target.Caption, ids); err != nil {
		return err
	}
	for _, reply := range target.Replies {
		if err := check(reply.Caption, reply.AssetIDs); err != nil {
			return err
		}
	}
	return nil
}
