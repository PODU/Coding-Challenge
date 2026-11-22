// Package store keeps the boards in SQLite. Permission checks live here too:
// every board operation takes the acting user's id, so the rules hold however
// the API is called.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	// ErrNotFound is also returned for boards the user isn't on, so outsiders
	// can't tell a private board from a missing one.
	ErrNotFound        = errors.New("not found")
	ErrForbidden       = errors.New("only the board owner can do that")
	ErrUnauthenticated = errors.New("invalid username or password")
)

// ValidationError is bad input, e.g. an empty card title.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// ConflictError clashes with existing state, e.g. deleting a non-empty column.
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

func conflict(format string, args ...any) error {
	return &ConflictError{Msg: fmt.Sprintf(format, args...)}
}

// Store is a handle to the Kanban database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens (creating if needed) the SQLite database at path and brings its
// schema up to date.
func Open(path string) (*Store, error) {
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	// A single connection avoids SQLITE_BUSY during reorders; load is tiny anyway.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, now: time.Now}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	return s, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// SetClock replaces the time source; tests use it to expire sessions.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

var migrations = []string{
	`CREATE TABLE users (
		id            INTEGER PRIMARY KEY,
		username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
		password_hash TEXT NOT NULL,
		created_at    TEXT NOT NULL
	);
	CREATE TABLE sessions (
		token_hash TEXT PRIMARY KEY,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		expires_at TEXT NOT NULL
	);
	CREATE INDEX sessions_user ON sessions(user_id);
	CREATE TABLE boards (
		id         INTEGER PRIMARY KEY,
		name       TEXT NOT NULL,
		owner_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at TEXT NOT NULL
	);
	CREATE INDEX boards_owner ON boards(owner_id);
	CREATE TABLE board_members (
		board_id INTEGER NOT NULL REFERENCES boards(id) ON DELETE CASCADE,
		user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		PRIMARY KEY (board_id, user_id)
	);
	CREATE INDEX board_members_user ON board_members(user_id);
	CREATE TABLE columns (
		id       INTEGER PRIMARY KEY,
		board_id INTEGER NOT NULL REFERENCES boards(id) ON DELETE CASCADE,
		name     TEXT NOT NULL,
		position INTEGER NOT NULL
	);
	CREATE INDEX columns_board ON columns(board_id, position);
	CREATE TABLE cards (
		id          INTEGER PRIMARY KEY,
		board_id    INTEGER NOT NULL REFERENCES boards(id) ON DELETE CASCADE,
		column_id   INTEGER NOT NULL REFERENCES columns(id) ON DELETE RESTRICT,
		title       TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		due_date    TEXT,
		position    INTEGER NOT NULL,
		created_at  TEXT NOT NULL,
		updated_at  TEXT NOT NULL
	);
	CREATE INDEX cards_column ON cards(column_id, position);
	CREATE INDEX cards_board ON cards(board_id);
	CREATE TABLE labels (
		id       INTEGER PRIMARY KEY,
		board_id INTEGER NOT NULL REFERENCES boards(id) ON DELETE CASCADE,
		name     TEXT NOT NULL COLLATE NOCASE,
		color    TEXT NOT NULL,
		UNIQUE (board_id, name)
	);
	CREATE TABLE card_labels (
		card_id  INTEGER NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
		label_id INTEGER NOT NULL REFERENCES labels(id) ON DELETE CASCADE,
		PRIMARY KEY (card_id, label_id)
	);
	CREATE INDEX card_labels_label ON card_labels(label_id);`,
}

func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// inTx runs fn in a transaction, committing only if it returns nil.
func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Role is the actor's relationship to a board.
type Role string

const (
	RoleNone   Role = ""
	RoleMember Role = "member"
	RoleOwner  Role = "owner"
)

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func roleOn(ctx context.Context, q querier, actor, boardID int64) (Role, error) {
	var owner int64
	var member bool
	err := q.QueryRowContext(ctx, `
		SELECT b.owner_id,
		       EXISTS(SELECT 1 FROM board_members m WHERE m.board_id = b.id AND m.user_id = ?)
		FROM boards b WHERE b.id = ?`, actor, boardID).Scan(&owner, &member)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return RoleNone, nil
	case err != nil:
		return RoleNone, err
	case owner == actor:
		return RoleOwner, nil
	case member:
		return RoleMember, nil
	}
	return RoleNone, nil
}

// requireRole returns ErrNotFound for outsiders and ErrForbidden for members
// attempting owner-only changes.
func requireRole(ctx context.Context, q querier, actor, boardID int64, want Role) (Role, error) {
	role, err := roleOn(ctx, q, actor, boardID)
	if err != nil {
		return RoleNone, err
	}
	if role == RoleNone {
		return RoleNone, ErrNotFound
	}
	if want == RoleOwner && role != RoleOwner {
		return role, ErrForbidden
	}
	return role, nil
}

// boardOf looks up which board a column, card or label belongs to.
func boardOf(ctx context.Context, q querier, table string, id int64) (int64, error) {
	var boardID int64
	err := q.QueryRowContext(ctx, `SELECT board_id FROM `+table+` WHERE id = ?`, id).Scan(&boardID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return boardID, err
}

// cleanName trims a user-supplied name and checks its length.
func cleanName(what, name string, max int) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", invalid("%s is required", what)
	}
	if len([]rune(name)) > max {
		return "", invalid("%s must be at most %d characters", what, max)
	}
	return name, nil
}

func (s *Store) timestamp() string { return s.now().UTC().Format(time.RFC3339) }

// clamp limits i to [0, n].
func clamp(i, n int) int {
	if i < 0 {
		return 0
	}
	if i > n {
		return n
	}
	return i
}
