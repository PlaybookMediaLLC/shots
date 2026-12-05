package maintenance

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/docsync"
)

var _ DocSyncMaintainer = (*docsync.Service)(nil)

type fakeDocSyncMaintainer struct {
	cleanups   int
	reconciles int
	replayed   []string
}

func (f *fakeDocSyncMaintainer) CleanupDocSync(context.Context) (int, error) {
	f.cleanups++
	return 2, nil
}

func (f *fakeDocSyncMaintainer) ReconcileDocSync(context.Context) (int, error) {
	f.reconciles++
	return 3, nil
}

func (f *fakeDocSyncMaintainer) ReplayDocSyncDeletion(_ context.Context, kind, organizationID, id string) (bool, error) {
	f.replayed = append(f.replayed, kind+":"+organizationID+":"+id)
	return id != "already_gone", nil
}

func TestDocSyncMaintenanceAndDeletionLedgerReplay(t *testing.T) {
	ctx := context.Background()
	fake := &fakeDocSyncMaintainer{}
	store := &Store{DocSync: fake}

	if n, err := store.DocSyncCleanup(ctx); err != nil || n != 2 || fake.cleanups != 1 {
		t.Fatalf("DocSyncCleanup n=%d calls=%d err=%v", n, fake.cleanups, err)
	}
	if n, err := store.DocSyncReconcile(ctx); err != nil || n != 3 || fake.reconciles != 1 {
		t.Fatalf("DocSyncReconcile n=%d calls=%d err=%v", n, fake.reconciles, err)
	}

	restoredTo := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	records := []DeletionRecord{
		{Kind: "docsync_connection", OrganizationID: "org1", ID: "conn1", EventID: "e1", RequestedAt: restoredTo.Add(time.Minute)},
		{Kind: "docsync_binding", OrganizationID: "org1", ID: "old", EventID: "e2", RequestedAt: restoredTo},
		{Kind: "docsync_binding", OrganizationID: "org1", ID: "already_gone", EventID: "e3", RequestedAt: restoredTo.Add(time.Hour)},
	}
	if n, err := store.ReplayDeletions(ctx, records, restoredTo); err != nil || n != 1 ||
		strings.Join(fake.replayed, ",") != "docsync_connection:org1:conn1,docsync_binding:org1:already_gone" {
		t.Fatalf("ReplayDeletions n=%d replayed=%v err=%v", n, fake.replayed, err)
	}
	if _, err := (&Store{}).ReplayDeletions(ctx, records, restoredTo); err == nil {
		t.Fatal("expected docsync deletion entry without DocSync maintainer to error")
	}
}
