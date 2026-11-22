package store

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
)

const maxLabelName = 40

// Label tags cards on one board. Labels never cross boards.
type Label struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

var colorRE = regexp.MustCompile(`^#[0-9a-f]{6}$`)

func cleanColor(c string) (string, error) {
	c = strings.ToLower(strings.TrimSpace(c))
	if !colorRE.MatchString(c) {
		return "", invalid("colour must look like #d93f3f")
	}
	return c, nil
}

func labels(ctx context.Context, tx *sql.Tx, boardID int64) ([]Label, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, name, color FROM labels WHERE board_id = ? ORDER BY name, id`, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Label{}
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.ID, &l.Name, &l.Color); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func labelNameTaken(ctx context.Context, tx *sql.Tx, boardID, exceptID int64, name string) error {
	var taken bool
	err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM labels WHERE board_id = ? AND name = ? AND id != ?)`,
		boardID, name, exceptID).Scan(&taken)
	if err == nil && taken {
		return conflict("this board already has a label called %q", name)
	}
	return err
}

// CreateLabel adds a label to a board. Owner only.
func (s *Store) CreateLabel(ctx context.Context, actor, boardID int64, name, color string) (Label, error) {
	name, err := cleanName("label name", name, maxLabelName)
	if err != nil {
		return Label{}, err
	}
	if color, err = cleanColor(color); err != nil {
		return Label{}, err
	}
	l := Label{Name: name, Color: color}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := requireRole(ctx, tx, actor, boardID, RoleOwner); err != nil {
			return err
		}
		if err := labelNameTaken(ctx, tx, boardID, 0, name); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO labels (board_id, name, color) VALUES (?, ?, ?)`, boardID, name, color)
		if err != nil {
			return err
		}
		l.ID, err = res.LastInsertId()
		return err
	})
	return l, err
}

// UpdateLabel renames and/or recolours a label. Owner only.
func (s *Store) UpdateLabel(ctx context.Context, actor, labelID int64, name, color *string) (Label, error) {
	var l Label
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		boardID, err := boardOf(ctx, tx, "labels", labelID)
		if err != nil {
			return err
		}
		if _, err := requireRole(ctx, tx, actor, boardID, RoleOwner); err != nil {
			return err
		}
		if name != nil {
			n, err := cleanName("label name", *name, maxLabelName)
			if err != nil {
				return err
			}
			if err := labelNameTaken(ctx, tx, boardID, labelID, n); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE labels SET name = ? WHERE id = ?`, n, labelID); err != nil {
				return err
			}
		}
		if color != nil {
			c, err := cleanColor(*color)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE labels SET color = ? WHERE id = ?`, c, labelID); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `SELECT id, name, color FROM labels WHERE id = ?`, labelID).
			Scan(&l.ID, &l.Name, &l.Color)
	})
	return l, err
}

// DeleteLabel removes a label and detaches it from every card. Owner only.
func (s *Store) DeleteLabel(ctx context.Context, actor, labelID int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		boardID, err := boardOf(ctx, tx, "labels", labelID)
		if err != nil {
			return err
		}
		if _, err := requireRole(ctx, tx, actor, boardID, RoleOwner); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM labels WHERE id = ?`, labelID)
		return err
	})
}
