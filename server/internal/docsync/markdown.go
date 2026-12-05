package docsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/media"
	"github.com/lucsky/cuid"
)

const (
	// MaxDocumentBytes matches LinkedMarkdownCodec.maxLinkedFileBytes (4 MiB).
	MaxDocumentBytes = 4 * 1024 * 1024
	// InlineMarkdownCutoffBytes stores bodies up to 256 KiB inline in Postgres
	// and overflows larger bodies to private R2 object storage.
	InlineMarkdownCutoffBytes = 256 * 1024
	// ClassicGoogleDocMimeType identifies a classic Google Docs file.
	ClassicGoogleDocMimeType = "application/vnd.google-apps.document"
	// GoogleFolderMimeType identifies a Google Drive folder.
	GoogleFolderMimeType = "application/vnd.google-apps.folder"
	// GoogleShortcutMimeType identifies a Google Drive shortcut (rejected).
	GoogleShortcutMimeType = "application/vnd.google-apps.shortcut"
)

// NormalizeMarkdown validates strict UTF-8 (rejecting NUL bytes and documents
// larger than 4 MiB) and normalizes line endings to LF (\n), matching Dante's
// LinkedMarkdownCodec canonicalization rules.
func NormalizeMarkdown(raw string) (canonical string, sum string, err error) {
	if len(raw) > MaxDocumentBytes {
		return "", "", userErr(ErrInvalid, "DOCUMENT_TOO_LARGE", "Document exceeds the 4 MiB maximum size.")
	}
	if strings.IndexByte(raw, 0x00) >= 0 || !utf8.ValidString(raw) {
		return "", "", userErr(ErrInvalid, "INVALID_TEXT_ENCODING", "Document must be valid UTF-8 text without NUL bytes.")
	}
	// Strip UTF-8 BOM if a remote Markdown file begins with one.
	raw = strings.TrimPrefix(raw, "\xEF\xBB\xBF")
	canonical = normalizeLineEndings(raw)
	if len(canonical) > MaxDocumentBytes {
		return "", "", userErr(ErrInvalid, "DOCUMENT_TOO_LARGE", "Document exceeds the 4 MiB maximum size.")
	}
	return canonical, SHA256Hex(canonical), nil
}

// NormalizeBytes decodes strict UTF-8 bytes (with optional UTF-8 BOM) into
// canonical LF-normalized Markdown and its SHA-256 hex digest.
func NormalizeBytes(data []byte) (string, string, error) {
	if len(data) > MaxDocumentBytes {
		return "", "", userErr(ErrInvalid, "DOCUMENT_TOO_LARGE", "Document exceeds the 4 MiB maximum size.")
	}
	if bytes.IndexByte(data, 0x00) >= 0 || !utf8.Valid(data) {
		return "", "", userErr(ErrInvalid, "INVALID_TEXT_ENCODING", "Document must be valid UTF-8 text without NUL bytes.")
	}
	return NormalizeMarkdown(string(data))
}

// normalizeLineEndings converts CRLF and bare CR to LF in linear time, matching
// LinkedMarkdownCodec.normalizeLineEndings.
func normalizeLineEndings(text string) string {
	if strings.IndexByte(text, '\r') < 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == '\r' {
			b.WriteByte('\n')
			if i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			continue
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

// SHA256Hex returns the lowercase hexadecimal SHA-256 digest of text.
func SHA256Hex(text string) string {
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:])
}

// ObjectStore abstracts private R2 overflow storage and deletion ledger recording.
type ObjectStore interface {
	Put(ctx context.Context, key, mediaType string, body io.Reader) error
	Read(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
	SignDownloadFor(ctx context.Context, key string, expires time.Duration) (string, error)
}

func overflowObjectKey(orgID, ownerUserID, itemID, kind, sha string) string {
	prefix := sha
	if len(prefix) > 16 {
		prefix = prefix[:16]
	}
	return fmt.Sprintf("org/%s/docsync/%s/%s/%s-%s.md", orgID, ownerUserID, itemID, kind, prefix)
}

// storeMarkdown persists canonical Markdown inline when <= 256 KiB, or uploads
// it to private R2 when larger, returning (inlineText, objectKeyPtr, err).
func (s *Service) storeMarkdown(ctx context.Context, orgID, ownerUserID, itemID, kind, canonical, sha string) (string, *string, error) {
	if len(canonical) <= InlineMarkdownCutoffBytes {
		return canonical, nil, nil
	}
	if s.objects == nil {
		return "", nil, userErr(ErrUnavailable, "STORAGE_UNAVAILABLE", "Large document storage is unavailable.")
	}
	key := overflowObjectKey(orgID, ownerUserID, itemID, kind, sha)
	if err := s.objects.Put(ctx, key, "text/markdown; charset=utf-8", strings.NewReader(canonical)); err != nil {
		return "", nil, fmt.Errorf("store overflow markdown: %w", err)
	}
	return "", &key, nil
}

// loadMarkdown retrieves canonical Markdown either inline or from private R2.
func (s *Service) loadMarkdown(ctx context.Context, inline string, objectKey *string) (string, error) {
	if objectKey == nil || *objectKey == "" {
		return inline, nil
	}
	if s.objects == nil {
		return "", userErr(ErrUnavailable, "STORAGE_UNAVAILABLE", "Large document storage is unavailable.")
	}
	raw, err := s.objects.Read(ctx, *objectKey)
	if err != nil {
		return "", fmt.Errorf("read overflow markdown: %w", err)
	}
	return string(raw), nil
}

// formatMarkdownDelivery returns either an inline string pointer (for <= 256 KiB
// docs) or a short-lived signed R2 download URL (for > 256 KiB docs).
func (s *Service) formatMarkdownDelivery(ctx context.Context, inline string, objectKey *string) (*string, string, error) {
	if objectKey == nil || *objectKey == "" {
		v := inline
		return &v, "", nil
	}
	if s.objects == nil {
		return nil, "", userErr(ErrUnavailable, "STORAGE_UNAVAILABLE", "Large document storage is unavailable.")
	}
	signed, err := s.objects.SignDownloadFor(ctx, *objectKey, 5*time.Minute)
	if err != nil {
		return nil, "", fmt.Errorf("sign overflow markdown url: %w", err)
	}
	return nil, signed, nil
}

type batchDeleter interface {
	DeleteObjects(ctx context.Context, keys []string) error
}

func dedupeObjectKeys(keys []string) []string {
	seen := make(map[string]struct{}, len(keys))
	unique := make([]string, 0, len(keys))
	for _, key := range keys {
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, key)
	}
	return unique
}

// recordDeletionLedger records a durable R2 deletion-ledger entry BEFORE a DB
// delete commits so backup restores always replay the deletion. Fails closed
// when overflow objects exist while s.objects is nil.
func (s *Service) recordDeletionLedger(ctx context.Context, orgID, kind, entityID string, keys []string) error {
	unique := dedupeObjectKeys(keys)
	if len(unique) > 0 && s.objects == nil {
		return userErr(ErrUnavailable, "STORAGE_UNAVAILABLE", "Cannot purge overflow documents while object storage is unavailable.")
	}
	if s.objects == nil || entityID == "" || kind == "" {
		return nil
	}
	record := media.DeletionRecord{
		Kind:           kind,
		OrganizationID: orgID,
		ID:             entityID,
		EventID:        cuid.New(),
		RequestedAt:    s.now(),
	}
	if err := media.PutDeletionRecord(ctx, s.objects, record); err != nil {
		return fmt.Errorf("record docsync deletion ledger: %w", err)
	}
	return nil
}

// deleteObjectKeys deletes R2 overflow blobs using batched DeleteObjects when
// supported by the ObjectStore, falling back to per-key Delete otherwise.
func (s *Service) deleteObjectKeys(ctx context.Context, keys []string) error {
	unique := dedupeObjectKeys(keys)
	if len(unique) == 0 {
		return nil
	}
	if s.objects == nil {
		return userErr(ErrUnavailable, "STORAGE_UNAVAILABLE", "Cannot purge overflow documents while object storage is unavailable.")
	}
	if batch, ok := s.objects.(batchDeleter); ok {
		if err := batch.DeleteObjects(ctx, unique); err != nil {
			return fmt.Errorf("batch delete docsync overflow objects: %w", err)
		}
		return nil
	}
	for _, key := range unique {
		if err := s.objects.Delete(ctx, key); err != nil {
			return fmt.Errorf("delete docsync overflow object: %w", err)
		}
	}
	return nil
}

// SanitizeTitle trims and bounds document/container titles safely.
func SanitizeTitle(raw, fallback string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return fallback
	}
	runes := []rune(cleaned)
	if len(runes) > 250 {
		return string(runes[:250])
	}
	return cleaned
}
