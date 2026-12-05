package maintenance

import "context"

// DocSyncMaintainer executes DocSync background maintenance:
//   - CleanupDocSync: hourly Temporal schedule (`docsync-cleanup`) stopping Drive
//     watches, revoking OAuth tokens, purging R2 overflow blobs + deletion ledger,
//     and hard-deleting rows for removed members, deleted accounts, or purged workspaces.
//   - ReconcileDocSync: 15-minute poller (`docsync-reconcile`) renewing expiring
//     6-day Google Drive watch channels, reconciling active Notion/Drive bindings,
//     and pruning expired idempotency/OAuth start rows.
//   - ReplayDocSyncDeletion: replays deletion-ledger entries after DB restores.
type DocSyncMaintainer interface {
	CleanupDocSync(context.Context) (int, error)
	ReconcileDocSync(context.Context) (int, error)
	ReplayDocSyncDeletion(ctx context.Context, kind, organizationID, id string) (bool, error)
}

func (s *Store) DocSyncCleanup(ctx context.Context) (int, error) {
	if s.DocSync == nil {
		return 0, nil
	}
	return s.DocSync.CleanupDocSync(ctx)
}

func (s *Store) DocSyncReconcile(ctx context.Context) (int, error) {
	if s.DocSync == nil {
		return 0, nil
	}
	return s.DocSync.ReconcileDocSync(ctx)
}
