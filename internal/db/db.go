package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/udit-001/harbor/internal/migrate"
	_ "modernc.org/sqlite"
)

// maxOpenConns caps the connection pool size.
//
// Do NOT set this to 1. With a single connection, any code path that checks
// out a connection and fails to return it (a leaked *sql.Rows whose Close is
// skipped, an uncommitted tx, a goroutine that died mid-query) permanently
// deadlocks the entire database: every subsequent query blocks forever on
// pool acquisition, and busy_timeout cannot help because it governs the
// SQLite file lock, not Go's pool checkout. The result is the dashboard
// booting, the listener accepting connections, and every DB-touching route
// hanging with zero bytes returned.
//
// A small pool (4) gives enough headroom that a single leak degrades
// performance instead of wedging the server, while staying low enough that
// SQLite writer contention is rare (WAL + busy_timeout=5000 serializes
// writers at the file level anyway). This is a mitigation; a leaked
// connection is still a bug to find and fix.
const maxOpenConns = 4

// querier is the slice of database/sqlx the Store's methods use. Both
// *sqlx.DB (the pool) and *sqlx.Tx (a transaction) satisfy it, so one set of
// typed query methods serves a Store bound to either — no parallel tx API.
type querier interface {
	Exec(query string, args ...any) (sql.Result, error)
	Get(dest any, query string, args ...any) error
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// Store wraps the SQLite database. The handle is private so that callers
// cannot bypass the typed query methods with raw SQL — the workspace scoping
// from WorkspaceStore stays enforced (LEARN-12). A Store returned by Tx is
// bound to that transaction and issues every query through it.
type Store struct {
	db   querier  // the pool, or the transaction a Tx-bound Store lives in
	pool *sqlx.DB // nil on a Tx-bound Store
}

// nowTimestamp returns the current UTC time in the one format every timestamp
// column holds: "2006-01-02 15:04:05.000".
//
// Fixed width, so ORDER BY on a TEXT column is time order, and millisecond
// precision, so two writes in the same second still order. It is the shape
// SQLite's own strftime('%Y-%m-%d %H:%M:%f') writes, so SQL date functions read
// it back unchanged.
//
// One writer, one format, and every insert passes it explicitly: a column that
// took one shape from a schema DEFAULT and another from Go did not sort later,
// it sorted wrong. RFC3339's "T" outranks the space in "2006-01-02 15:04:05",
// which ranked every page that was ever updated above every page that was newer
// but never touched.
func nowTimestamp() string {
	return time.Now().UTC().Format("2006-01-02 15:04:05.000")
}

// SQL exposes the underlying *sql.DB for migration tooling (goose). It is
// intentionally narrow: only the migrate package needs the raw handle.
func (s *Store) SQL() *sql.DB {
	if s.pool == nil {
		return nil
	}
	return s.pool.DB
}

// Tx runs fn inside one database transaction, handing it a Store that issues
// every query through it. All of fn's writes — row, tags, index — commit
// together or not at all: returning an error rolls the whole set back, so a
// failed write never leaves a half-written page. A Tx-bound Store joins the
// outer transaction rather than opening a second one, so nested helpers are
// safe.
func (s *Store) Tx(fn func(*Store) error) error {
	if s.pool == nil {
		return fn(s) // already inside a transaction: join it
	}
	tx, err := s.pool.Beginx()
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	if err := fn(&Store{db: tx}); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// Open opens (or creates) the SQLite database and runs migrations.
func Open(path string) (*Store, error) {
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("create db directory: %w", err)
		}
	}

	db, err := sqlx.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	db.DB.SetMaxOpenConns(maxOpenConns)

	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return nil, fmt.Errorf("enable WAL: %w", err)
	}
	if _, err := db.Exec("PRAGMA synchronous=NORMAL"); err != nil {
		return nil, fmt.Errorf("set synchronous: %w", err)
	}
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		return nil, fmt.Errorf("set busy timeout: %w", err)
	}
	if _, err := db.Exec("PRAGMA foreign_keys=ON"); err != nil {
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}

	// Run goose migrations
	if err := migrate.Up(db.DB); err != nil {
		return nil, fmt.Errorf("run migrations: %w", err)
	}

	store := &Store{db: db, pool: db}

	return store, nil
}

// OpenRaw opens a raw *sql.DB without migrations or sqlx wrapping.
// Used by the migrate CLI commands to avoid double-migration.
func OpenRaw(path string) (*sql.DB, error) {
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("create db directory: %w", err)
		}
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	db.SetMaxOpenConns(maxOpenConns)

	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return nil, fmt.Errorf("enable WAL: %w", err)
	}
	if _, err := db.Exec("PRAGMA synchronous=NORMAL"); err != nil {
		return nil, fmt.Errorf("set synchronous: %w", err)
	}
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		return nil, fmt.Errorf("set busy timeout: %w", err)
	}
	if _, err := db.Exec("PRAGMA foreign_keys=ON"); err != nil {
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}

	return db, nil
}

func (s *Store) Close() error {
	if s.pool == nil {
		return nil // Tx-bound Store: the pool owns the handle, not this view of it
	}
	return s.pool.Close()
}

var _ sql.DB
