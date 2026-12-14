package modifiers

import (
	entsql "entgo.io/ent/dialect/sql"
)

// ForNoKeyUpdate applies PostgreSQL `FOR NO KEY UPDATE` row-level locking,
// allowing concurrent foreign-key checks (`FOR KEY SHARE`) while serializing
// non-key updates to the locked rows.
func ForNoKeyUpdate(opts ...entsql.LockOption) func(*entsql.Selector) {
	return func(s *entsql.Selector) {
		s.For(entsql.LockNoKeyUpdate, opts...)
	}
}

// ForKeyShare applies PostgreSQL `FOR KEY SHARE` row-level locking, preventing
// concurrent key updates or deletes while allowing non-key updates.
func ForKeyShare(opts ...entsql.LockOption) func(*entsql.Selector) {
	return func(s *entsql.Selector) {
		s.For(entsql.LockKeyShare, opts...)
	}
}

// ForUpdateSkipLocked applies `FOR UPDATE SKIP LOCKED` for non-blocking queue
// and worker row claims.
func ForUpdateSkipLocked() func(*entsql.Selector) {
	return func(s *entsql.Selector) {
		s.ForUpdate(entsql.WithLockAction(entsql.SkipLocked))
	}
}

// ForUpdateNoWait applies `FOR UPDATE NOWAIT` to fail immediately rather than
// waiting on contended row locks.
func ForUpdateNoWait() func(*entsql.Selector) {
	return func(s *entsql.Selector) {
		s.ForUpdate(entsql.WithLockAction(entsql.NoWait))
	}
}
