package store

import (
	"context"
	"database/sql"
	"slices"
)

// AddColumn appends a column to a board. Owner only.
func (s *Store) AddColumn(ctx context.Context, actor, boardID int64, name string) (Column, error) {
	name, err := cleanName("column name", name, maxColumnName)
	if err != nil {
		return Column{}, err
	}
	c := Column{Name: name, Cards: []Card{}}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := requireRole(ctx, tx, actor, boardID, RoleOwner); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO columns (board_id, name, position)
			VALUES (?1, ?2, (SELECT COALESCE(MAX(position) + 1, 0) FROM columns WHERE board_id = ?1))`,
			boardID, name)
		if err != nil {
			return err
		}
		c.ID, err = res.LastInsertId()
		return err
	})
	return c, err
}

// ColumnUpdate lists the fields to change; nil fields are left alone.
type ColumnUpdate struct {
	Name     *string
	Position *int // zero-based index among the board's columns
}

// UpdateColumn renames and/or moves a column. Owner only.
func (s *Store) UpdateColumn(ctx context.Context, actor, columnID int64, u ColumnUpdate) error {
	var name string
	if u.Name != nil {
		var err error
		if name, err = cleanName("column name", *u.Name, maxColumnName); err != nil {
			return err
		}
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		boardID, err := boardOf(ctx, tx, "columns", columnID)
		if err != nil {
			return err
		}
		if _, err := requireRole(ctx, tx, actor, boardID, RoleOwner); err != nil {
			return err
		}
		if u.Name != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE columns SET name = ? WHERE id = ?`, name, columnID); err != nil {
				return err
			}
		}
		if u.Position == nil {
			return nil
		}
		ids, err := orderedIDs(ctx, tx, `SELECT id FROM columns WHERE board_id = ? ORDER BY position, id`, boardID)
		if err != nil {
			return err
		}
		ids = slices.DeleteFunc(ids, func(id int64) bool { return id == columnID })
		ids = slices.Insert(ids, clamp(*u.Position, len(ids)), columnID)
		return renumber(ctx, tx, "columns", ids)
	})
}

// DeleteColumn removes an empty column. Owner only. A column that still has
// cards is refused so cards are never lost by accident.
func (s *Store) DeleteColumn(ctx context.Context, actor, columnID int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		boardID, err := boardOf(ctx, tx, "columns", columnID)
		if err != nil {
			return err
		}
		if _, err := requireRole(ctx, tx, actor, boardID, RoleOwner); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM cards WHERE column_id = ?`, columnID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			noun := "cards"
			if n == 1 {
				noun = "card"
			}
			return conflict("this column still has %d %s; move or delete them first", n, noun)
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM columns WHERE id = ?`, columnID)
		return err
	})
}

func orderedIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// renumber stores ids' order as positions 0..n-1 in table.
func renumber(ctx context.Context, tx *sql.Tx, table string, ids []int64) error {
	stmt, err := tx.PrepareContext(ctx, `UPDATE `+table+` SET position = ? WHERE id = ? AND position IS NOT ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, id := range ids {
		if _, err := stmt.ExecContext(ctx, i, id, i); err != nil {
			return err
		}
	}
	return nil
}
