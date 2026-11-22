package store

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mustUser(t *testing.T, s *Store, name string) User {
	t.Helper()
	u, err := s.SignUp(context.Background(), name, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func columnNames(b Board) []string {
	var out []string
	for _, c := range b.Columns {
		out = append(out, c.Name)
	}
	return out
}

func cardTitles(c Column) []string {
	var out []string
	for _, card := range c.Cards {
		out = append(out, card.Title)
	}
	return out
}

func column(t *testing.T, b Board, name string) Column {
	t.Helper()
	for _, c := range b.Columns {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no column %q in %v", name, columnNames(b))
	return Column{}
}

func isValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

func isConflict(err error) bool {
	var c *ConflictError
	return errors.As(err, &c)
}

// Step 1: boards and columns.
func TestBoardsAndColumns(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	alice := mustUser(t, s, "alice")

	b := must[BoardSummary](t)(s.CreateBoard(ctx, alice.ID, "Website Relaunch"))
	board := must[Board](t)(s.GetBoard(ctx, alice.ID, b.ID))
	if got := columnNames(board); !slices.Equal(got, []string{"To Do", "In Progress", "Done"}) {
		t.Fatalf("default columns = %v", got)
	}

	review := must[Column](t)(s.AddColumn(ctx, alice.ID, b.ID, "Review"))
	pos := 2
	ok(t, s.UpdateColumn(ctx, alice.ID, review.ID, ColumnUpdate{Position: &pos}))
	todo := board.Columns[0]
	backlog := "Backlog"
	ok(t, s.UpdateColumn(ctx, alice.ID, todo.ID, ColumnUpdate{Name: &backlog}))

	// Reopen the database to prove the changes were saved.
	s2, err := Open(dbPath(t, s))
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	board = must[Board](t)(s2.GetBoard(ctx, alice.ID, b.ID))
	if got := columnNames(board); !slices.Equal(got, []string{"Backlog", "In Progress", "Review", "Done"}) {
		t.Fatalf("after edits columns = %v", got)
	}

	ok(t, s.DeleteColumn(ctx, alice.ID, review.ID))
	board = must[Board](t)(s.GetBoard(ctx, alice.ID, b.ID))
	if got := columnNames(board); !slices.Equal(got, []string{"Backlog", "In Progress", "Done"}) {
		t.Fatalf("after delete columns = %v", got)
	}

	newName := "Relaunch 2027"
	ok(t, s.RenameBoard(ctx, alice.ID, b.ID, newName))
	ok(t, s.DeleteBoard(ctx, alice.ID, b.ID))
	list := must[[]BoardSummary](t)(s.ListBoards(ctx, alice.ID))
	if len(list) != 0 {
		t.Fatalf("board list after delete = %v", list)
	}
	if _, err := s.GetBoard(ctx, alice.ID, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted board: err = %v", err)
	}

	if _, err := s.CreateBoard(ctx, alice.ID, "   "); !isValidation(err) {
		t.Fatalf("blank board name: err = %v", err)
	}
	if err := s.UpdateColumn(ctx, alice.ID, todo.ID, ColumnUpdate{Name: &backlog}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("column of deleted board: err = %v", err)
	}
}

func dbPath(t *testing.T, s *Store) string {
	t.Helper()
	var seq int
	var name, file string
	if err := s.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &file); err != nil {
		t.Fatal(err)
	}
	return file
}

// Step 2: cards and moving them.
func TestCardsAndMoves(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	alice := mustUser(t, s, "alice")
	b := must[BoardSummary](t)(s.CreateBoard(ctx, alice.ID, "Website Relaunch"))
	board := must[Board](t)(s.GetBoard(ctx, alice.ID, b.ID))
	backlog, progress := board.Columns[0], board.Columns[1]

	var ids []int64
	for _, title := range []string{"Write copy", "Design hero image", "Set up hosting"} {
		c := must[Card](t)(s.CreateCard(ctx, alice.ID, backlog.ID, CardInput{Title: title}))
		ids = append(ids, c.ID)
	}
	if _, err := s.CreateCard(ctx, alice.ID, backlog.ID, CardInput{Title: "  "}); !isValidation(err) {
		t.Fatalf("empty title: err = %v", err)
	}

	ok(t, s.MoveCard(ctx, alice.ID, ids[2], backlog.ID, 0))  // hosting to the top
	ok(t, s.MoveCard(ctx, alice.ID, ids[0], progress.ID, 0)) // copy to In Progress

	board = must[Board](t)(s.GetBoard(ctx, alice.ID, b.ID))
	if got := cardTitles(board.Columns[0]); !slices.Equal(got, []string{"Set up hosting", "Design hero image"}) {
		t.Fatalf("backlog = %v", got)
	}
	if got := cardTitles(board.Columns[1]); !slices.Equal(got, []string{"Write copy"}) {
		t.Fatalf("in progress = %v", got)
	}

	// Moving within a column, past the end, clamps to the bottom.
	ok(t, s.MoveCard(ctx, alice.ID, ids[2], backlog.ID, 99))
	board = must[Board](t)(s.GetBoard(ctx, alice.ID, b.ID))
	if got := cardTitles(board.Columns[0]); !slices.Equal(got, []string{"Design hero image", "Set up hosting"}) {
		t.Fatalf("backlog after move down = %v", got)
	}

	err := s.DeleteColumn(ctx, alice.ID, backlog.ID)
	if !isConflict(err) {
		t.Fatalf("delete non-empty column: err = %v", err)
	}
	if want := "this column still has 2 cards; move or delete them first"; err.Error() != want {
		t.Fatalf("message = %q", err.Error())
	}

	title, desc := "Write landing copy", "Hero, features and pricing sections"
	c := must[Card](t)(s.UpdateCard(ctx, alice.ID, ids[0], CardUpdate{Title: &title, Description: &desc}))
	if c.Title != title || c.Description != desc {
		t.Fatalf("updated card = %+v", c)
	}
	ok(t, s.DeleteCard(ctx, alice.ID, ids[0]))
	ok(t, s.DeleteColumn(ctx, alice.ID, progress.ID))

	// A card cannot be moved onto another board's column.
	other := must[BoardSummary](t)(s.CreateBoard(ctx, alice.ID, "Other"))
	otherBoard := must[Board](t)(s.GetBoard(ctx, alice.ID, other.ID))
	if err := s.MoveCard(ctx, alice.ID, ids[1], otherBoard.Columns[0].ID, 0); !isValidation(err) {
		t.Fatalf("cross-board move: err = %v", err)
	}
}

// Step 3: due dates and labels.
func TestDueDatesAndLabels(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	alice := mustUser(t, s, "alice")
	b := must[BoardSummary](t)(s.CreateBoard(ctx, alice.ID, "Website Relaunch"))
	board := must[Board](t)(s.GetBoard(ctx, alice.ID, b.ID))
	card := must[Card](t)(s.CreateCard(ctx, alice.ID, board.Columns[0].ID, CardInput{Title: "Write copy"}))

	yesterday := "2026-11-21"
	c := must[Card](t)(s.UpdateCard(ctx, alice.ID, card.ID, CardUpdate{SetDueDate: true, DueDate: &yesterday}))
	if c.DueDate == nil || *c.DueDate != yesterday {
		t.Fatalf("due date = %v", c.DueDate)
	}
	c = must[Card](t)(s.UpdateCard(ctx, alice.ID, card.ID, CardUpdate{SetDueDate: true}))
	if c.DueDate != nil {
		t.Fatalf("cleared due date = %v", *c.DueDate)
	}
	bad := "next tuesday"
	if _, err := s.UpdateCard(ctx, alice.ID, card.ID, CardUpdate{SetDueDate: true, DueDate: &bad}); !isValidation(err) {
		t.Fatalf("bad date: err = %v", err)
	}

	bug := must[Label](t)(s.CreateLabel(ctx, alice.ID, b.ID, "Bug", "#D93F3F"))
	content := must[Label](t)(s.CreateLabel(ctx, alice.ID, b.ID, "Content", "#2f6fd0"))
	if bug.Color != "#d93f3f" {
		t.Fatalf("colour not normalised: %q", bug.Color)
	}
	if _, err := s.CreateLabel(ctx, alice.ID, b.ID, "bug", "#000000"); !isConflict(err) {
		t.Fatalf("duplicate label: err = %v", err)
	}
	if _, err := s.CreateLabel(ctx, alice.ID, b.ID, "Red", "red"); !isValidation(err) {
		t.Fatalf("bad colour: err = %v", err)
	}
	ids := []int64{content.ID}
	c = must[Card](t)(s.UpdateCard(ctx, alice.ID, card.ID, CardUpdate{LabelIDs: &ids}))
	if !slices.Equal(c.LabelIDs, ids) {
		t.Fatalf("labels = %v", c.LabelIDs)
	}

	// Labels belong to one board.
	second := must[BoardSummary](t)(s.CreateBoard(ctx, alice.ID, "Second"))
	sb := must[Board](t)(s.GetBoard(ctx, alice.ID, second.ID))
	if len(sb.Labels) != 0 {
		t.Fatalf("second board labels = %v", sb.Labels)
	}
	if _, err := s.CreateLabel(ctx, alice.ID, second.ID, "Bug", "#d93f3f"); err != nil {
		t.Fatalf("same label name on another board: %v", err)
	}
	foreign := must[Card](t)(s.CreateCard(ctx, alice.ID, sb.Columns[0].ID, CardInput{Title: "x"}))
	if _, err := s.UpdateCard(ctx, alice.ID, foreign.ID, CardUpdate{LabelIDs: &ids}); !isValidation(err) {
		t.Fatalf("attaching another board's label: err = %v", err)
	}

	board = must[Board](t)(s.GetBoard(ctx, alice.ID, b.ID))
	if got := board.Columns[0].Cards[0].LabelIDs; !slices.Equal(got, ids) {
		t.Fatalf("persisted labels = %v", got)
	}

	ok(t, s.DeleteLabel(ctx, alice.ID, content.ID))
	board = must[Board](t)(s.GetBoard(ctx, alice.ID, b.ID))
	if got := board.Columns[0].Cards[0].LabelIDs; len(got) != 0 {
		t.Fatalf("labels after deleting label = %v", got)
	}
}

// Step 5: accounts, sessions and the owner/member/outsider rules.
func TestPermissions(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	alice, bob, carol := mustUser(t, s, "alice"), mustUser(t, s, "bob"), mustUser(t, s, "carol")

	b := must[BoardSummary](t)(s.CreateBoard(ctx, alice.ID, "Launch"))
	board := must[Board](t)(s.GetBoard(ctx, alice.ID, b.ID))
	todo, doing := board.Columns[0], board.Columns[1]
	c1 := must[Card](t)(s.CreateCard(ctx, alice.ID, todo.ID, CardInput{Title: "one"}))
	label := must[Label](t)(s.CreateLabel(ctx, alice.ID, b.ID, "Bug", "#d93f3f"))
	must[User](t)(s.AddMember(ctx, alice.ID, b.ID, "BOB"))

	// Bob sees the board and can work on cards.
	list := must[[]BoardSummary](t)(s.ListBoards(ctx, bob.ID))
	if len(list) != 1 || list[0].Role != RoleMember {
		t.Fatalf("bob's boards = %+v", list)
	}
	c2 := must[Card](t)(s.CreateCard(ctx, bob.ID, todo.ID, CardInput{Title: "two"}))
	title := "one (edited by bob)"
	labels := []int64{label.ID}
	must[Card](t)(s.UpdateCard(ctx, bob.ID, c1.ID, CardUpdate{Title: &title, LabelIDs: &labels}))
	ok(t, s.MoveCard(ctx, bob.ID, c2.ID, doing.ID, 0))

	// Bob cannot change the board itself.
	name := "Hijacked"
	pos := 0
	forbidden := map[string]error{
		"rename board":  s.RenameBoard(ctx, bob.ID, b.ID, name),
		"delete board":  s.DeleteBoard(ctx, bob.ID, b.ID),
		"add column":    errOf(s.AddColumn(ctx, bob.ID, b.ID, "Mine")),
		"rename column": s.UpdateColumn(ctx, bob.ID, todo.ID, ColumnUpdate{Name: &name}),
		"move column":   s.UpdateColumn(ctx, bob.ID, doing.ID, ColumnUpdate{Position: &pos}),
		"delete column": s.DeleteColumn(ctx, bob.ID, board.Columns[2].ID),
		"add label":     errOf(s.CreateLabel(ctx, bob.ID, b.ID, "Mine", "#000000")),
		"edit label":    errOf(s.UpdateLabel(ctx, bob.ID, label.ID, &name, nil)),
		"delete label":  s.DeleteLabel(ctx, bob.ID, label.ID),
		"add member":    errOf(s.AddMember(ctx, bob.ID, b.ID, "carol")),
		"remove member": s.RemoveMember(ctx, bob.ID, b.ID, bob.ID),
	}
	for what, err := range forbidden {
		if !errors.Is(err, ErrForbidden) {
			t.Errorf("bob %s: err = %v, want ErrForbidden", what, err)
		}
	}

	// Carol cannot see or touch any of it, and cannot tell it exists.
	if list := must[[]BoardSummary](t)(s.ListBoards(ctx, carol.ID)); len(list) != 0 {
		t.Fatalf("carol's boards = %+v", list)
	}
	hidden := map[string]error{
		"get board":   errOf(s.GetBoard(ctx, carol.ID, b.ID)),
		"rename":      s.RenameBoard(ctx, carol.ID, b.ID, name),
		"create card": errOf(s.CreateCard(ctx, carol.ID, todo.ID, CardInput{Title: "x"})),
		"edit card":   errOf(s.UpdateCard(ctx, carol.ID, c1.ID, CardUpdate{Title: &name})),
		"move card":   s.MoveCard(ctx, carol.ID, c1.ID, doing.ID, 0),
		"delete card": s.DeleteCard(ctx, carol.ID, c1.ID),
		"add member":  errOf(s.AddMember(ctx, carol.ID, b.ID, "carol")),
		"missing":     errOf(s.GetBoard(ctx, carol.ID, 9999)),
	}
	for what, err := range hidden {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("carol %s: err = %v, want ErrNotFound", what, err)
		}
	}

	// Alice sees Bob's work and still manages the board.
	board = must[Board](t)(s.GetBoard(ctx, alice.ID, b.ID))
	if got := cardTitles(column(t, board, "To Do")); !slices.Equal(got, []string{"one (edited by bob)"}) {
		t.Fatalf("to do = %v", got)
	}
	if got := cardTitles(column(t, board, "In Progress")); !slices.Equal(got, []string{"two"}) {
		t.Fatalf("in progress = %v", got)
	}
	ok(t, s.RenameBoard(ctx, alice.ID, b.ID, "Launch v2"))
	ok(t, s.RemoveMember(ctx, alice.ID, b.ID, bob.ID))
	if _, err := s.GetBoard(ctx, bob.ID, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed member: err = %v", err)
	}
	if _, err := s.AddMember(ctx, alice.ID, b.ID, "nobody"); !isValidation(err) {
		t.Fatalf("unknown member: err = %v", err)
	}
}

// errOf drops the value so two-result calls fit in an error table.
func errOf[T any](_ T, err error) error { return err }

func TestAccountsAndSessions(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	mustUser(t, s, "Alice")
	if _, err := s.SignUp(ctx, "alice", "another password"); !isConflict(err) {
		t.Fatalf("duplicate username (case-insensitive): err = %v", err)
	}
	if _, err := s.SignUp(ctx, "bob", "short"); !isValidation(err) {
		t.Fatalf("short password: err = %v", err)
	}
	if _, err := s.SignUp(ctx, "a b", "long enough pw"); !isValidation(err) {
		t.Fatalf("bad username: err = %v", err)
	}
	if _, err := s.SignIn(ctx, "alice", "wrong password"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("wrong password: err = %v", err)
	}
	if _, err := s.SignIn(ctx, "nobody", "whatever!"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("unknown user: err = %v", err)
	}
	u := must[User](t)(s.SignIn(ctx, "ALICE", "correct horse"))

	token, _, err := s.CreateSession(ctx, u.ID)
	ok(t, err)
	if got := must[User](t)(s.SessionUser(ctx, token)); got.ID != u.ID {
		t.Fatalf("session user = %+v", got)
	}
	ok(t, s.DeleteSession(ctx, token))
	if _, err := s.SessionUser(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("signed-out session: err = %v", err)
	}

	token, _, err = s.CreateSession(ctx, u.ID)
	ok(t, err)
	s.SetClock(func() time.Time { return time.Now().Add(SessionTTL + time.Minute) })
	if _, err := s.SessionUser(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expired session: err = %v", err)
	}
}
