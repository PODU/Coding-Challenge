package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"
)

const (
	maxCardTitle       = 200
	maxCardDescription = 10000
	dateLayout         = "2006-01-02"
)

// Card is one work item. DueDate is a calendar date (YYYY-MM-DD) or nil.
type Card struct {
	ID          int64   `json:"id"`
	ColumnID    int64   `json:"column_id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	DueDate     *string `json:"due_date"`
	LabelIDs    []int64 `json:"label_ids"`
}

// CardInput is the content of a new card.
type CardInput struct {
	Title       string
	Description string
	DueDate     *string
	LabelIDs    []int64
}

// CardUpdate lists the fields to change. A nil pointer leaves that field
// alone; SetDueDate with a nil DueDate clears the date.
type CardUpdate struct {
	Title       *string
	Description *string
	SetDueDate  bool
	DueDate     *string
	LabelIDs    *[]int64
}

func cleanDescription(d string) (string, error) {
	d = strings.TrimRight(d, " \t\r\n")
	if len([]rune(d)) > maxCardDescription {
		return "", invalid("description must be at most %d characters", maxCardDescription)
	}
	return d, nil
}

// cleanDueDate accepts nil, "" (both meaning no date) or YYYY-MM-DD.
func cleanDueDate(d *string) (*string, error) {
	if d == nil || strings.TrimSpace(*d) == "" {
		return nil, nil
	}
	v := strings.TrimSpace(*d)
	if _, err := time.Parse(dateLayout, v); err != nil {
		return nil, invalid("due date must be a date like 2026-12-31")
	}
	return &v, nil
}

// CreateCard adds a card to the bottom of a column. Any board member may.
func (s *Store) CreateCard(ctx context.Context, actor, columnID int64, in CardInput) (Card, error) {
	title, err := cleanName("title", in.Title, maxCardTitle)
	if err != nil {
		return Card{}, err
	}
	desc, err := cleanDescription(in.Description)
	if err != nil {
		return Card{}, err
	}
	due, err := cleanDueDate(in.DueDate)
	if err != nil {
		return Card{}, err
	}
	c := Card{ColumnID: columnID, Title: title, Description: desc, DueDate: due}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		boardID, err := boardOf(ctx, tx, "columns", columnID)
		if err != nil {
			return err
		}
		if _, err := requireRole(ctx, tx, actor, boardID, RoleMember); err != nil {
			return err
		}
		now := s.timestamp()
		res, err := tx.ExecContext(ctx, `
			INSERT INTO cards (board_id, column_id, title, description, due_date, position, created_at, updated_at)
			VALUES (?1, ?2, ?3, ?4, ?5,
			        (SELECT COALESCE(MAX(position) + 1, 0) FROM cards WHERE column_id = ?2), ?6, ?6)`,
			boardID, columnID, title, desc, due, now)
		if err != nil {
			return err
		}
		if c.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		c.LabelIDs, err = setCardLabels(ctx, tx, boardID, c.ID, in.LabelIDs)
		return err
	})
	return c, err
}

// UpdateCard edits a card's content. Any board member may.
func (s *Store) UpdateCard(ctx context.Context, actor, cardID int64, u CardUpdate) (Card, error) {
	var c Card
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		boardID, err := boardOf(ctx, tx, "cards", cardID)
		if err != nil {
			return err
		}
		if _, err := requireRole(ctx, tx, actor, boardID, RoleMember); err != nil {
			return err
		}
		set := func(col string, v any) error {
			_, err := tx.ExecContext(ctx, `UPDATE cards SET `+col+` = ? WHERE id = ?`, v, cardID)
			return err
		}
		if u.Title != nil {
			title, err := cleanName("title", *u.Title, maxCardTitle)
			if err != nil {
				return err
			}
			if err := set("title", title); err != nil {
				return err
			}
		}
		if u.Description != nil {
			desc, err := cleanDescription(*u.Description)
			if err != nil {
				return err
			}
			if err := set("description", desc); err != nil {
				return err
			}
		}
		if u.SetDueDate {
			due, err := cleanDueDate(u.DueDate)
			if err != nil {
				return err
			}
			if err := set("due_date", due); err != nil {
				return err
			}
		}
		if u.LabelIDs != nil {
			if _, err := setCardLabels(ctx, tx, boardID, cardID, *u.LabelIDs); err != nil {
				return err
			}
		}
		if err := set("updated_at", s.timestamp()); err != nil {
			return err
		}
		c, err = loadCard(ctx, tx, cardID)
		return err
	})
	return c, err
}

// MoveCard puts a card at a zero-based position in a column on the same
// board, shifting the cards around it. Any board member may.
func (s *Store) MoveCard(ctx context.Context, actor, cardID, toColumnID int64, position int) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		boardID, err := boardOf(ctx, tx, "cards", cardID)
		if err != nil {
			return err
		}
		if _, err := requireRole(ctx, tx, actor, boardID, RoleMember); err != nil {
			return err
		}
		targetBoard, err := boardOf(ctx, tx, "columns", toColumnID)
		if err == ErrNotFound || (err == nil && targetBoard != boardID) {
			return invalid("cards can only move between columns of the same board")
		}
		if err != nil {
			return err
		}
		var fromColumnID int64
		if err := tx.QueryRowContext(ctx, `SELECT column_id FROM cards WHERE id = ?`, cardID).Scan(&fromColumnID); err != nil {
			return err
		}
		const inColumn = `SELECT id FROM cards WHERE column_id = ? AND id != ? ORDER BY position, id`
		target, err := orderedIDs(ctx, tx, inColumn, toColumnID, cardID)
		if err != nil {
			return err
		}
		target = slices.Insert(target, clamp(position, len(target)), cardID)
		if _, err := tx.ExecContext(ctx, `UPDATE cards SET column_id = ?, updated_at = ? WHERE id = ?`,
			toColumnID, s.timestamp(), cardID); err != nil {
			return err
		}
		if err := renumber(ctx, tx, "cards", target); err != nil {
			return err
		}
		if fromColumnID == toColumnID {
			return nil
		}
		source, err := orderedIDs(ctx, tx, inColumn, fromColumnID, cardID)
		if err != nil {
			return err
		}
		return renumber(ctx, tx, "cards", source)
	})
}

// DeleteCard removes a card. Any board member may.
func (s *Store) DeleteCard(ctx context.Context, actor, cardID int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		boardID, err := boardOf(ctx, tx, "cards", cardID)
		if err != nil {
			return err
		}
		if _, err := requireRole(ctx, tx, actor, boardID, RoleMember); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM cards WHERE id = ?`, cardID)
		return err
	})
}

func loadCard(ctx context.Context, tx *sql.Tx, cardID int64) (Card, error) {
	var c Card
	var due sql.NullString
	var boardID int64
	err := tx.QueryRowContext(ctx,
		`SELECT id, board_id, column_id, title, description, due_date FROM cards WHERE id = ?`, cardID).
		Scan(&c.ID, &boardID, &c.ColumnID, &c.Title, &c.Description, &due)
	if err != nil {
		return Card{}, err
	}
	if due.Valid {
		c.DueDate = &due.String
	}
	c.LabelIDs, err = orderedIDs(ctx, tx, `
		SELECT cl.label_id FROM card_labels cl JOIN labels l ON l.id = cl.label_id
		WHERE cl.card_id = ? ORDER BY l.name, l.id`, cardID)
	if c.LabelIDs == nil {
		c.LabelIDs = []int64{}
	}
	return c, err
}

// setCardLabels replaces a card's labels. Every label must belong to the
// card's board.
func setCardLabels(ctx context.Context, tx *sql.Tx, boardID, cardID int64, labelIDs []int64) ([]int64, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM card_labels WHERE card_id = ?`, cardID); err != nil {
		return nil, err
	}
	out := []int64{}
	for _, id := range labelIDs {
		if slices.Contains(out, id) {
			continue
		}
		owner, err := boardOf(ctx, tx, "labels", id)
		if err == ErrNotFound || (err == nil && owner != boardID) {
			return nil, invalid("label %d is not on this board", id)
		}
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO card_labels (card_id, label_id) VALUES (?, ?)`, cardID, id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

func cardLabelsOnBoard(ctx context.Context, tx *sql.Tx, boardID int64) (map[int64][]int64, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT cl.card_id, cl.label_id
		FROM card_labels cl JOIN labels l ON l.id = cl.label_id
		WHERE l.board_id = ? ORDER BY l.name, l.id`, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var card, label int64
		if err := rows.Scan(&card, &label); err != nil {
			return nil, err
		}
		out[card] = append(out[card], label)
	}
	return out, rows.Err()
}
