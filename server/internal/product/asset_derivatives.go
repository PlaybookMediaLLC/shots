package product

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/medialimits"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/disintegration/imaging"
)

// This namespace is never used by signed uploads or caller-supplied generated
// assets. Filenames and parent IDs alone are not evidence of a trusted conversion.
func providerImagePrefix(organizationID string) string {
	return "org/" + organizationID + "/derived/provider-images/"
}

// providerImage produces a bounded, oriented derivative. PNG preserves alpha;
// JPEG re-encodes at explicit quality, over white where the source is
// transparent (a destination that takes only JPEG). The original is never overwritten.
func providerImage(body []byte, mime string, limit int) (result []byte, resultMIME string, width, height int, err error) {
	return providerImageForProfile(body, mime, medialimits.ImageProfile{MaxBytes: limit, MaxEdge: 4096, Formats: []string{"image/jpeg", "image/png"}})
}

func providerImageForProfile(body []byte, mime string, profile medialimits.ImageProfile) ([]byte, string, int, int, error) {
	if _, err := decodeAssetDimensions(bytes.NewReader(body)); err != nil {
		return nil, "", 0, 0, err
	}
	picture, err := imaging.Decode(bytes.NewReader(body), imaging.AutoOrientation(true))
	if err != nil {
		return nil, "", 0, 0, invalid("The image could not be decoded.")
	}
	var current image.Image = imaging.Fit(picture, profile.MaxEdge, profile.MaxEdge, imaging.Lanczos)
	outputType := "image/png"
	if providerJPEG(mime, profile) {
		outputType = "image/jpeg"
		// JPEG has no alpha; transparent pixels would otherwise encode as their hidden colour.
		current = imaging.Overlay(imaging.New(current.Bounds().Dx(), current.Bounds().Dy(), color.White), current, image.Point{}, 1)
	}
	for attempt := 0; attempt < 12; attempt++ {
		var encoded bytes.Buffer
		if outputType == "image/jpeg" {
			err = jpeg.Encode(&encoded, current, &jpeg.Options{Quality: 88})
		} else {
			err = png.Encode(&encoded, current)
		}
		if err != nil {
			return nil, "", 0, 0, err
		}
		if encoded.Len() <= profile.MaxBytes {
			return encoded.Bytes(), outputType, current.Bounds().Dx(), current.Bounds().Dy(), nil
		}
		width, height := current.Bounds().Dx()*3/4, current.Bounds().Dy()*3/4
		if width < 32 || height < 32 {
			break
		}
		current = imaging.Resize(current, width, height, imaging.Lanczos)
	}
	return nil, "", 0, 0, invalid("The image could not be resized within the provider's limit.")
}

// providerJPEG reports whether a derivative is JPEG: a JPEG source, or a
// destination that does not take PNG.
func providerJPEG(mime string, profile medialimits.ImageProfile) bool {
	return mime == "image/jpeg" || !slices.Contains(profile.Formats, "image/png")
}

// equalOptionalStrings reports whether two optional strings have the same value.
func equalOptionalStrings(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// prepareDraftImages resolves provider derivatives before the schedule transaction.
// Admission and execution still validate the persisted derivative and account.
func (c *Configuration) prepareDraftImages(ctx context.Context, actor Actor, targets []ContentDraftScheduleTarget, fallback []string) error {
	if len(targets) == 0 {
		return nil
	}
	connIDs := make([]string, 0, len(targets))
	seenConn := make(map[string]struct{}, len(targets))
	for i := range targets {
		id := targets[i].ChannelConnectionID
		if _, ok := seenConn[id]; !ok {
			seenConn[id] = struct{}{}
			connIDs = append(connIDs, id)
		}
	}
	connRows, err := c.client.ChannelConnection.Query().
		Where(channelconnection.IDIn(connIDs...), channelconnection.OrganizationID(actor.OrganizationID)).
		All(ctx)
	if err != nil {
		return err
	}
	connsByID := make(map[string]*ent.ChannelConnection, len(connRows))
	for _, row := range connRows {
		connsByID[row.ID] = row
	}

	assetIDs := make([]string, 0, len(fallback))
	seenAsset := make(map[string]struct{}, len(fallback))
	collectAssets := func(ids []string) {
		for _, id := range ids {
			if _, ok := seenAsset[id]; !ok {
				seenAsset[id] = struct{}{}
				assetIDs = append(assetIDs, id)
			}
		}
	}
	for i := range targets {
		target := &targets[i]
		connection := connsByID[target.ChannelConnectionID]
		if connection == nil {
			return publishing.ErrNotFound
		}
		key := connection.Platform
		if _, ok := medialimits.Limits.ImageProfiles[key+"-story"]; ok && target.Options.Story() {
			key += "-story"
		}
		if _, supported := medialimits.Limits.ImageProfiles[key]; !supported {
			continue
		}
		ids := target.AssetIDs
		if ids == nil {
			ids = fallback
		}
		collectAssets(ids)
		for j := range target.Replies {
			collectAssets(target.Replies[j].AssetIDs)
		}
	}

	assetsByID := make(map[string]*ent.Asset, len(assetIDs))
	if len(assetIDs) > 0 {
		rows, err := c.client.Asset.Query().
			Where(asset.IDIn(assetIDs...), asset.OrganizationID(actor.OrganizationID), asset.StatusEQ(asset.StatusUPLOADED)).
			All(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			assetsByID[row.ID] = row
		}
	}

	// Preload existing provider derivatives in one query so repeated targets
	// never execute per-asset derivative lookups.
	prefix := providerImagePrefix(actor.OrganizationID)
	existingDerivatives := map[string]*ent.Asset{}
	if len(assetIDs) > 0 {
		derivRows, err := c.client.Asset.Query().
			Where(
				asset.ParentAssetIDIn(assetIDs...),
				asset.OrganizationID(actor.OrganizationID),
				asset.StatusEQ(asset.StatusUPLOADED),
				asset.ObjectKeyHasPrefix(prefix),
			).All(ctx)
		if err != nil {
			return err
		}
		for _, deriv := range derivRows {
			if deriv.ParentAssetID == nil {
				continue
			}
			slash := strings.LastIndexByte(deriv.ObjectKey, '/')
			if slash < 0 {
				continue
			}
			k := *deriv.ParentAssetID + "\x00" + deriv.ObjectKey[slash+1:]
			if _, exists := existingDerivatives[k]; !exists {
				existingDerivatives[k] = deriv
			}
		}
	}

	// Count remaining references per asset ID across supported targets/replies
	// so sourceCache retains only reused images under a strict 32 MiB ceiling
	// and evicts them as soon as their last consumer finishes.
	remainingRefs := make(map[string]int, len(assetIDs))
	for i := range targets {
		target := &targets[i]
		connection := connsByID[target.ChannelConnectionID]
		if connection == nil {
			continue
		}
		key := connection.Platform
		if _, ok := medialimits.Limits.ImageProfiles[key+"-story"]; ok && target.Options.Story() {
			key += "-story"
		}
		if _, supported := medialimits.Limits.ImageProfiles[key]; !supported {
			continue
		}
		ids := fallback
		if target.AssetIDs != nil {
			ids = target.AssetIDs
		}
		for _, id := range ids {
			remainingRefs[id]++
		}
		for j := range target.Replies {
			for _, id := range target.Replies[j].AssetIDs {
				remainingRefs[id]++
			}
		}
	}

	const maxSourceCacheBytes = 32 << 20
	sourceCache := map[string][]byte{}
	sourceCacheBytes := 0
	derivedCache := map[string]string{}
	readSource := func(id, key string) ([]byte, error) {
		if body, ok := sourceCache[key]; ok {
			return body, nil
		}
		body, err := c.objects.Read(ctx, key)
		if err != nil {
			return nil, err
		}
		if remainingRefs[id] > 1 && sourceCacheBytes+len(body) <= maxSourceCacheBytes {
			sourceCache[key] = body
			sourceCacheBytes += len(body)
		}
		return body, nil
	}
	releaseRef := func(id, key string) {
		remainingRefs[id]--
		if remainingRefs[id] <= 0 {
			if body, ok := sourceCache[key]; ok {
				sourceCacheBytes -= len(body)
				delete(sourceCache, key)
			}
		}
	}

	for i := range targets {
		target := &targets[i]
		connection := connsByID[target.ChannelConnectionID]
		if connection == nil {
			return publishing.ErrNotFound
		}
		key := connection.Platform
		// A story is a full-screen image: it keeps more pixels than a feed post.
		if _, ok := medialimits.Limits.ImageProfiles[key+"-story"]; ok && target.Options.Story() {
			key += "-story"
		}
		profile, supported := medialimits.Limits.ImageProfiles[key]
		if !supported {
			continue
		}
		prepare := func(ids []string) ([]string, error) {
			result := append([]string{}, ids...)
			for at, id := range ids {
				row := assetsByID[id]
				if row == nil {
					return nil, invalid("Choose uploaded assets from this workspace.")
				}
				processAsset := func() error {
					defer releaseRef(id, row.ObjectKey)
					if row.MediaType != "image/jpeg" && row.MediaType != "image/png" && row.MediaType != "image/webp" {
						return nil
					}
					needs := row.Bytes > profile.MaxBytes || !slices.Contains(profile.Formats, row.MediaType) ||
						row.Width == nil || row.Height == nil || *row.Width > profile.MaxEdge || *row.Height > profile.MaxEdge
					// JPEG EXIF can rotate/mirror an otherwise small source. Decode with
					// orientation before scheduling, then strip stale orientation metadata.
					var source []byte
					if row.MediaType == "image/jpeg" {
						if c.objects == nil {
							return conflict("Media storage is unavailable. Retry before scheduling.")
						}
						var err error
						source, err = readSource(id, row.ObjectKey)
						if err != nil {
							return err
						}
						needs = needs || bytes.Contains(source, []byte("Exif\x00\x00"))
					}
					if !needs {
						return nil
					}
					name := fmt.Sprintf("provider-image-v2-%s-%d-%d.png", connection.Platform, profile.MaxBytes, profile.MaxEdge)
					if providerJPEG(row.MediaType, profile) {
						name = strings.TrimSuffix(name, "png") + "jpg"
					}
					cacheKey := id + "\x00" + name
					if cachedID, ok := derivedCache[cacheKey]; ok {
						result[at] = cachedID
						return nil
					}
					if cached := existingDerivatives[cacheKey]; cached != nil {
						if !equalOptionalStrings(cached.AltText, row.AltText) {
							update := cached.Update()
							if row.AltText == nil {
								update.ClearAltText()
							} else {
								update.SetAltText(*row.AltText)
							}
							if _, err := update.Save(ctx); err != nil {
								return err
							}
							cached.AltText = row.AltText
						}
						derivedCache[cacheKey] = cached.ID
						result[at] = cached.ID
						return nil
					}
					if c.objects == nil {
						return conflict("The image needs resizing, but media storage is unavailable. Retry before scheduling.")
					}
					if source == nil {
						var err error
						source, err = readSource(id, row.ObjectKey)
						if err != nil {
							return err
						}
					}
					body, mime, width, height, err := providerImageForProfile(source, row.MediaType, profile)
					if err != nil {
						return err
					}
					stored, err := c.storeGeneratedAsset(ctx, actor, GeneratedAssetInput{Body: body, Classification: "derived", ContentType: mime, FileName: name, Width: width, Height: height, ParentAssetID: id, providerDerivative: true})
					if err != nil {
						return err
					}
					derivedCache[cacheKey] = stored.ID
					result[at] = stored.ID
					return nil
				}
				if err := processAsset(); err != nil {
					return nil, err
				}
			}
			return result, nil
		}
		ids := target.AssetIDs
		if ids == nil {
			ids = fallback
		}
		target.AssetIDs, err = prepare(ids)
		if err != nil {
			return err
		}
		for j := range target.Replies {
			target.Replies[j].AssetIDs, err = prepare(target.Replies[j].AssetIDs)
			if err != nil {
				return err
			}
		}
	}
	return nil
}
