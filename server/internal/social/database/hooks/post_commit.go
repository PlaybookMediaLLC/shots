package hooks

import (
	"context"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
)

type txProvider interface {
	Tx() (*ent.Tx, error)
}

// RegisterAfterCommit attaches fn to tx.OnCommit so it runs strictly after tx
// commits successfully and is never invoked on rollback or commit failure.
// Mirrors socialdatabase.AfterCommit without creating an import cycle.
func RegisterAfterCommit(tx *ent.Tx, fn func(context.Context) error) {
	if tx == nil || fn == nil {
		return
	}
	tx.OnCommit(func(next ent.Committer) ent.Committer {
		return ent.CommitFunc(func(ctx context.Context, tx *ent.Tx) error {
			if err := next.Commit(ctx, tx); err != nil {
				return err
			}
			return fn(ctx)
		})
	})
}

// AfterCommitHook builds an Ent mutation hook that queues fn to execute only
// after the mutation succeeds AND its surrounding transaction commits (via
// tx.OnCommit / RegisterAfterCommit). When the mutation executes outside a
// transaction, fn runs immediately after next.Mutate returns nil error.
//
// If next.Mutate returns an error or the transaction rolls back, fn is never
// called.
func AfterCommitHook(fn func(ctx context.Context, m ent.Mutation, v ent.Value) error) ent.Hook {
	if fn == nil {
		return func(next ent.Mutator) ent.Mutator { return next }
	}
	return func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			val, err := next.Mutate(ctx, m)
			if err != nil {
				return nil, err
			}

			if tp, ok := m.(txProvider); ok {
				if tx, txErr := tp.Tx(); txErr == nil && tx != nil {
					RegisterAfterCommit(tx, func(commitCtx context.Context) error {
						return fn(commitCtx, m, val)
					})
					return val, nil
				}
			}

			if err := fn(ctx, m, val); err != nil {
				return val, err
			}
			return val, nil
		})
	}
}
