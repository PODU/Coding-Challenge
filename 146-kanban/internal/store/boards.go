package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// DefaultColumns are the columns every new board starts with, in order.
var DefaultColumns = []string{"To Do", "In Progress", "Done"}

const (
	maxBoardName  = 100
	maxColumnName = 60
)

// BoardSummary is one row of a user's board list.
type BoardSummary struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Role  Role   `json:"role"`
	Owner User   `json:"owner"`
}

// Board is a board with everything needed to draw it.
type Board struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Role    Role     `json:"role"`
	Owner   User     `json:"owner"`
	Members []User   `json:"members"`
	Columns []Column `json:"columns"`
	Labels  []Label  `json:"labels"`
}

// Column is an ordered list of cards.
type Column struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Cards []Card `json:"cards"`
}

// ListBoards returns the boards the actor owns or is a member of.
func (s *Store) ListBoards(ctx context.Context, actor int64) ([]BoardSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT b.id, b.name, b.owner_id, u.username
		FROM boards b JOIN users u ON u.id = b.owner_id
		WHERE b.owner_id = ?1
		   OR EXISTS (SELECT 1 FROM board_members m WHERE m.board_id = b.id AND m.user_id = ?1)
		ORDER BY b.name COLLATE NOCASE, b.id`, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	boards := []BoardSummary{}
	for rows.Next() {
		var b BoardSummary
		if err := rows.Scan(&b.ID, &b.Name, &b.Owner.ID, &b.Owner.Username); err != nil {
			return nil, err
		}
		b.Role = RoleMember
		if b.Owner.ID == actor {
			b.Role = RoleOwner
		}
		boards = append(boards, b)
	}
	return boards, rows.Err()
}

// CreateBoard makes a board owned by the actor with the default columns.
func (s *Store) CreateBoard(ctx context.Context, actor int64, name string) (BoardSummary, error) {
	name, err := cleanName("board name", name, maxBoardName)
	if err != nil {
		return BoardSummary{}, err
	}
	var b BoardSummary
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO boards (name, owner_id, created_at) VALUES (?, ?, ?)`,
			name, actor, s.timestamp())
		if err != nil {
			return err
		}
		b.ID, _ = res.LastInsertId()
		for i, col := range DefaultColumns {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO columns (board_id, name, position) VALUES (?, ?, ?)`,
				b.ID, col, i); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `SELECT id, username FROM users WHERE id = ?`, actor).
			Scan(&b.Owner.ID, &b.Owner.Username)
	})
	b.Name, b.Role = name, RoleOwner
	return b, err
}

// GetBoard loads a whole board: columns in order, cards in order, labels and
// members. Search and filtering happen in the client over this snapshot.
func (s *Store) GetBoard(ctx context.Context, actor, boardID int64) (Board, error) {
	var b Board
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		role, err := requireRole(ctx, tx, actor, boardID, RoleMember)
		if err != nil {
			return err
		}
		b.Role = role
		if err := tx.QueryRowContext(ctx, `
			SELECT b.id, b.name, u.id, u.username
			FROM boards b JOIN users u ON u.id = b.owner_id WHERE b.id = ?`, boardID).
			Scan(&b.ID, &b.Name, &b.Owner.ID, &b.Owner.Username); err != nil {
			return err
		}
		if b.Members, err = members(ctx, tx, boardID); err != nil {
			return err
		}
		if b.Labels, err = labels(ctx, tx, boardID); err != nil {
			return err
		}
		b.Columns, err = columnsWithCards(ctx, tx, boardID)
		return err
	})
	return b, err
}

func members(ctx context.Context, tx *sql.Tx, boardID int64) ([]User, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT u.id, u.username FROM board_members m JOIN users u ON u.id = m.user_id
		WHERE m.board_id = ? ORDER BY u.username COLLATE NOCASE`, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func columnsWithCards(ctx context.Context, tx *sql.Tx, boardID int64) ([]Column, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, name FROM columns WHERE board_id = ? ORDER BY position, id`, boardID)
	if err != nil {
		return nil, err
	}
	cols := []Column{}
	index := map[int64]int{}
	for rows.Next() {
		c := Column{Cards: []Card{}}
		if err := rows.Scan(&c.ID, &c.Name); err != nil {
			rows.Close()
			return nil, err
		}
		index[c.ID] = len(cols)
		cols = append(cols, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	cardLabels, err := cardLabelsOnBoard(ctx, tx, boardID)
	if err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(ctx, `
		SELECT id, column_id, title, description, due_date
		FROM cards WHERE board_id = ? ORDER BY column_id, position, id`, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Card
		var due sql.NullString
		if err := rows.Scan(&c.ID, &c.ColumnID, &c.Title, &c.Description, &due); err != nil {
			return nil, err
		}
		if due.Valid {
			c.DueDate = &due.String
		}
		c.LabelIDs = cardLabels[c.ID]
		if c.LabelIDs == nil {
			c.LabelIDs = []int64{}
		}
		i := index[c.ColumnID]
		cols[i].Cards = append(cols[i].Cards, c)
	}
	return cols, rows.Err()
}

// RenameBoard changes a board's name. Owner only.
func (s *Store) RenameBoard(ctx context.Context, actor, boardID int64, name string) error {
	name, err := cleanName("board name", name, maxBoardName)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := requireRole(ctx, tx, actor, boardID, RoleOwner); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE boards SET name = ? WHERE id = ?`, name, boardID)
		return err
	})
}

// DeleteBoard removes a board and everything on it. Owner only.
func (s *Store) DeleteBoard(ctx context.Context, actor, boardID int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := requireRole(ctx, tx, actor, boardID, RoleOwner); err != nil {
			return err
		}
		// Cards reference columns with RESTRICT, so remove them first.
		if _, err := tx.ExecContext(ctx, `DELETE FROM cards WHERE board_id = ?`, boardID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM boards WHERE id = ?`, boardID)
		return err
	})
}

// AddMember adds the user called username to a board. Owner only.
func (s *Store) AddMember(ctx context.Context, actor, boardID int64, username string) (User, error) {
	var u User
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := requireRole(ctx, tx, actor, boardID, RoleOwner); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, `SELECT id, username FROM users WHERE username = ?`,
			strings.TrimSpace(username)).Scan(&u.ID, &u.Username)
		if errors.Is(err, sql.ErrNoRows) {
			return invalid("no user called %q", strings.TrimSpace(username))
		}
		if err != nil {
			return err
		}
		if u.ID == actor {
			return invalid("you already own this board")
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO board_members (board_id, user_id) VALUES (?, ?) ON CONFLICT DO NOTHING`,
			boardID, u.ID)
		return err
	})
	return u, err
}

// RemoveMember takes a user off a board. Owner only.
func (s *Store) RemoveMember(ctx context.Context, actor, boardID, userID int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := requireRole(ctx, tx, actor, boardID, RoleOwner); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx,
			`DELETE FROM board_members WHERE board_id = ? AND user_id = ?`, boardID, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}
