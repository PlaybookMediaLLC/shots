package product

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/paging"
)

type assetCursor struct {
	ID             string    `json:"id"`
	CreatedAt      time.Time `json:"at"`
	OrganizationID string    `json:"org"`
	Type           string    `json:"type"`
	Sort           string    `json:"sort"`
}

func encodeAssetCursor(cursor assetCursor) string {
	encoded, err := paging.DefaultCodecFromEnv().Encode(
		assetCursorScope(cursor.OrganizationID, cursor.Type),
		assetSortDirection(cursor.Sort),
		paging.NewTimeKey(cursor.CreatedAt, cursor.ID),
	)
	if err != nil {
		return ""
	}
	return encoded
}

func decodeAssetCursor(value, org, kind, sort string) (*assetCursor, error) {
	if len(value) > 512 {
		return nil, ErrInvalidInput
	}
	cur, err := paging.DefaultCodecFromEnv().Decode(value, assetCursorScope(org, kind), assetSortDirection(sort))
	if err != nil || cur.Key.Kind != paging.KindTime || !validAssetSegment(cur.Key.ID) || cur.Key.Time.IsZero() {
		return nil, ErrInvalidInput
	}
	return &assetCursor{
		ID:             cur.Key.ID,
		CreatedAt:      cur.Key.Time,
		OrganizationID: org,
		Type:           kind,
		Sort:           sort,
	}, nil
}

func TestAssetDimensions(t *testing.T) {
	var body bytes.Buffer
	if err := png.Encode(&body, image.NewRGBA(image.Rect(0, 0, 1200, 900))); err != nil {
		t.Fatal(err)
	}
	dimensions, err := decodeAssetDimensions(&body)
	if err != nil || dimensions.Width != 1200 || dimensions.Height != 900 {
		t.Fatalf("dimensions=%+v err=%v", dimensions, err)
	}
	if _, err := decodeAssetDimensions(strings.NewReader("not an image")); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid image: %v", err)
	}
}

func TestAssetCursorBoundaries(t *testing.T) {
	original := assetCursor{ID: "asset-1", CreatedAt: time.Date(2026, 10, 21, 12, 30, 45, 123456000, time.UTC), OrganizationID: "org-1", Type: "video", Sort: "oldest"}
	value := encodeAssetCursor(original)
	decoded, err := decodeAssetCursor(value, "org-1", "video", "oldest")
	if err != nil || *decoded != original {
		t.Fatalf("decoded=%+v err=%v", decoded, err)
	}
	for _, bad := range []struct{ value, org, kind, sort string }{
		{value, "org-2", "video", "oldest"}, {value, "org-1", "image", "oldest"}, {value, "org-1", "video", "newest"},
		{"v1.invalid", "org-1", "video", "oldest"}, {"v1." + strings.Repeat("a", 513), "org-1", "video", "oldest"},
	} {
		if _, err := decodeAssetCursor(bad.value, bad.org, bad.kind, bad.sort); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("invalid cursor accepted: %+v", bad)
		}
	}
}
