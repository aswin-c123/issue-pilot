// Package store is the only place that talks to Postgres.
// Every function that reads a person's data takes their user ID and filters by it.
package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string

// UserError is a problem the person can read and act on. Any other error stays in the server log.
type UserError struct {
	Status  int
	Message string
}

func (e *UserError) Error() string { return e.Message }

func Refuse(status int, format string, args ...any) error {
	return &UserError{status, fmt.Sprintf(format, args...)}
}

type Store struct{ db *pgxpool.Pool }

const lockKey = 727274 // any fixed number; makes transactions that must not overlap wait for each other

func Open(ctx context.Context, url string) (*Store, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	s := &Store{db}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close()                         { s.db.Close() }
func (s *Store) Ping(ctx context.Context) error { return s.db.Ping(ctx) }

// migrate brings the database up to date. Two servers starting together take turns.
func (s *Store) migrate(ctx context.Context) error {
	migrations := []string{schema}
	return s.locked(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `create table if not exists schema_version (version integer not null)`); err != nil {
			return err
		}
		var version int
		if err := tx.QueryRow(ctx, `select coalesce(max(version), 0) from schema_version`).Scan(&version); err != nil {
			return err
		}
		for i := version; i < len(migrations); i++ {
			if _, err := tx.Exec(ctx, migrations[i]); err != nil {
				return fmt.Errorf("database change %d: %w", i+1, err)
			}
			if _, err := tx.Exec(ctx, `insert into schema_version values ($1)`, i+1); err != nil {
				return err
			}
		}
		return nil
	})
}

// locked runs f in a transaction, one at a time across all servers.
func (s *Store) locked(ctx context.Context, f func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock($1)`, lockKey); err != nil {
			return err
		}
		return f(tx)
	})
}

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// one reads a single row into a struct. found is false when there is no row.
func one[T any](ctx context.Context, q querier, sql string, args ...any) (value T, found bool, err error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return value, false, err
	}
	value, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[T])
	if errors.Is(err, pgx.ErrNoRows) {
		return value, false, nil
	}
	return value, err == nil, err
}

func many[T any](ctx context.Context, q querier, sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByName[T])
	if list == nil {
		list = []T{} // JSON should say [], not null
	}
	return list, err
}

func isDuplicate(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

type Settings struct {
	Auto       bool    `json:"auto"`
	RunLimit   float64 `json:"runLimit"`
	MonthLimit float64 `json:"monthLimit"`
}

func (s *Store) Settings(ctx context.Context) (Settings, error) { return settings(ctx, s.db) }

func settings(ctx context.Context, q querier) (Settings, error) {
	v, _, err := one[Settings](ctx, q, `select auto, run_limit::float8, month_limit::float8 from settings`)
	return v, err
}

func (s *Store) SaveSettings(ctx context.Context, v Settings) error {
	_, err := s.db.Exec(ctx, `update settings set auto=$1, run_limit=$2, month_limit=$3`, v.Auto, v.RunLimit, v.MonthLimit)
	return err
}

// NewDelivery records a GitHub event. It returns false if we already handled it.
func (s *Store) NewDelivery(ctx context.Context, id string) (bool, error) {
	tag, err := s.db.Exec(ctx, `insert into deliveries (id) values ($1) on conflict do nothing`, id)
	return tag.RowsAffected() == 1, err
}

// ForgetDelivery lets GitHub's retry through after we failed to handle an event.
func (s *Store) ForgetDelivery(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `delete from deliveries where id=$1`, id)
	return err
}

// CleanUp removes rows nobody needs any more.
func (s *Store) CleanUp(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `
		with a as (delete from sessions where expires_at < now()),
		     b as (delete from invites where expires_at < now() - interval '30 days')
		delete from deliveries where at < $1`, time.Now().AddDate(0, 0, -30))
	return err
}
