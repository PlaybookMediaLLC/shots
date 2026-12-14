package graphql

import (
	"context"
	stdsql "database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"entgo.io/contrib/entgql"
	"entgo.io/ent/dialect"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/jackc/pgx/v5"
)

// newTxOpener constructs the entgql.TxOpener used by entgql.Transactioner.
//
// Every mutation fails closed if tenant context is missing before opening a DB
// transaction. When a dialect.Driver is provided (standard production/test
// wiring), OpenTx starts a real PostgreSQL transaction and wraps it in a
// savepoint-capable Ent client carrying TenantMutationInterceptor so thin
// domain services (internal/product + internal/publishing) that call
// client.Tx(ctx) execute inside SAVEPOINTs of the single GraphQL transaction.
// Any error in the GraphQL mutation response rolls back the entire outer
// transaction atomically.
func newTxOpener(drv dialect.Driver) entgql.TxOpener {
	return entgql.TxOpenerFunc(func(ctx context.Context) (context.Context, driver.Tx, error) {
		if _, err := RequirePrincipal(ctx); err != nil {
			return nil, nil, err
		}
		if drv == nil {
			return nil, nil, errors.New("graphql: missing dialect driver for transaction")
		}
		outerTx, err := drv.Tx(ctx)
		if err != nil {
			return nil, nil, err
		}
		spDrv := &savepointDriver{outerTx: outerTx}
		txClient := ent.NewClient(ent.Driver(spDrv))
		txClient.Intercept(TenantMutationInterceptor())
		ctx = ent.NewContext(ctx, txClient)
		return ctx, outerTx, nil
	})
}

// nonClosingDriver wraps a dialect.Driver so closing a derived Ent client does
// not close the caller's underlying SQL pool.
type nonClosingDriver struct {
	dialect.Driver
}

func (nonClosingDriver) Close() error { return nil }

type txOptionsStarter interface {
	BeginTx(context.Context, *stdsql.TxOptions) (dialect.Tx, error)
}

func (d nonClosingDriver) BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error) {
	if starter, ok := d.Driver.(txOptionsStarter); ok {
		return starter.BeginTx(ctx, opts)
	}
	if opts != nil {
		return nil, errors.New("graphql: underlying driver does not support BeginTx options")
	}
	return d.Tx(ctx)
}

// savepointDriver adapts an open outer dialect.Tx into a dialect.Driver whose
// nested Tx / BeginTx calls use PostgreSQL SAVEPOINTs.
type savepointDriver struct {
	outerTx dialect.Tx
	seq     atomic.Uint64
}

func (d *savepointDriver) Exec(ctx context.Context, query string, args, v any) error {
	return d.outerTx.Exec(ctx, query, args, v)
}

func (d *savepointDriver) Query(ctx context.Context, query string, args, v any) error {
	return d.outerTx.Query(ctx, query, args, v)
}

func (d *savepointDriver) Dialect() string {
	return dialect.Postgres
}

func (d *savepointDriver) Close() error {
	return nil
}

func (d *savepointDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	return d.BeginTx(ctx, nil)
}

func (d *savepointDriver) BeginTx(ctx context.Context, _ *stdsql.TxOptions) (dialect.Tx, error) {
	name := fmt.Sprintf("gql_sp_%d", d.seq.Add(1))
	var res stdsql.Result
	if err := d.outerTx.Exec(ctx, "SAVEPOINT "+pgx.Identifier{name}.Sanitize(), []any{}, &res); err != nil {
		return nil, fmt.Errorf("graphql: create savepoint %s: %w", name, err)
	}
	return &savepointTx{
		outerTx: d.outerTx,
		name:    name,
	}, nil
}

type savepointTx struct {
	outerTx dialect.Tx
	name    string
	mu      sync.Mutex
	done    bool
}

func (s *savepointTx) Exec(ctx context.Context, query string, args, v any) error {
	return s.outerTx.Exec(ctx, query, args, v)
}

func (s *savepointTx) Query(ctx context.Context, query string, args, v any) error {
	return s.outerTx.Query(ctx, query, args, v)
}

func (s *savepointTx) Commit() error {
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return stdsql.ErrTxDone
	}
	s.done = true
	s.mu.Unlock()

	var res stdsql.Result
	return s.outerTx.Exec(context.Background(), "RELEASE SAVEPOINT "+pgx.Identifier{s.name}.Sanitize(), []any{}, &res)
}

func (s *savepointTx) Rollback() error {
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return stdsql.ErrTxDone
	}
	s.done = true
	s.mu.Unlock()

	quoted := pgx.Identifier{s.name}.Sanitize()
	var res stdsql.Result
	if err := s.outerTx.Exec(context.Background(), "ROLLBACK TO SAVEPOINT "+quoted, []any{}, &res); err != nil {
		return err
	}
	return s.outerTx.Exec(context.Background(), "RELEASE SAVEPOINT "+quoted, []any{}, &res)
}
