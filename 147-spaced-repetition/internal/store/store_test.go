package store

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"srs/internal/sm2"
)

var day1 = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)

func day(n int) time.Time { return day1.AddDate(0, 0, n-1) }

func addDeck(t *testing.T, db *DB, name string) *Deck {
	t.Helper()
	d, err := db.AddDeck(name, day1)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func addCard(t *testing.T, db *DB, d *Deck, front, back string, tags ...string) *Card {
	t.Helper()
	c, err := db.AddCard(d, front, back, tags, day1)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func findTag(t *testing.T, db *DB, name string) *Tag {
	t.Helper()
	tag, err := db.FindTag(name)
	if err != nil {
		t.Fatal(err)
	}
	return tag
}

func importCSV(t *testing.T, db *DB, csv string) ImportResult {
	t.Helper()
	res, err := db.ImportCSV(strings.NewReader(csv), "Inbox", day1)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func importJSON(t *testing.T, db *DB, data string) ImportResult {
	t.Helper()
	res, err := db.ImportJSON(strings.NewReader(data), day1)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func newDB() *DB { return &DB{Format: Format} }

func TestPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "c.json")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d := addDeck(t, &st.DB, "  Spanish   Vocabulary ")
	c := addCard(t, &st.DB, d, "to eat", "comer", "verbs")
	if err := st.Answer(c, sm2.Good, day1, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}

	st2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := st2.FindDeck("spanish vocabulary")
	if err != nil || d2.Name != "Spanish Vocabulary" {
		t.Fatalf("FindDeck = %v, %v", d2, err)
	}
	c2, err := st2.Card(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c2.Front != "to eat" || c2.Interval != 1 || st2.TagNames(c2)[0] != "verbs" || len(st2.History) != 1 {
		t.Fatalf("reloaded card %+v, history %d", c2, len(st2.History))
	}
	// New ids keep counting from where they were.
	if c3 := addCard(t, &st2.DB, d2, "x", "y"); c3.ID != c.ID+1 {
		t.Fatalf("new card id %d, want %d", c3.ID, c.ID+1)
	}
}

func TestValidation(t *testing.T) {
	db := newDB()
	d := addDeck(t, db, "A")
	if _, err := db.AddDeck("a", day1); err == nil {
		t.Error("duplicate deck name accepted")
	}
	if _, err := db.AddDeck("  ", day1); err == nil {
		t.Error("empty deck name accepted")
	}
	if _, err := db.AddCard(d, " ", "b", nil, day1); err == nil {
		t.Error("empty front accepted")
	}
	if _, err := db.AddCard(d, "f", "b", []string{"two words"}, day1); err == nil {
		t.Error("tag with a space accepted")
	}
	for _, bad := range []string{
		`{"format":"other"}`,
		`{"format":"srs/1","decks":[{"id":1,"name":"A"}],"cards":[{"id":1,"deck_id":2,"front":"f","back":"b"}]}`,
		`{"format":"srs/1","decks":[{"id":1,"name":"A"},{"id":1,"name":"B"}]}`,
		`{"format":"srs/1","history":[{"card_id":9,"rating":3}]}`,
	} {
		if _, err := decode([]byte(bad)); err == nil {
			t.Errorf("decode accepted %s", bad)
		}
	}
}

// Step 1: deleting a deck removes its cards (and their history) only.
func TestDeleteDeckCascades(t *testing.T) {
	db := newDB()
	a := addDeck(t, db, "A")
	b := addDeck(t, db, "B")
	for _, f := range []string{"1", "2", "3"} {
		c := addCard(t, db, a, f, "x")
		db.Answer(c, sm2.Good, day1, 0)
	}
	kept := addCard(t, db, b, "keep", "me")
	db.Answer(kept, sm2.Good, day1, 0)

	if n := db.DeleteDeck(a); n != 3 {
		t.Fatalf("DeleteDeck removed %d cards, want 3", n)
	}
	if len(db.Decks) != 1 || len(db.Cards) != 1 || db.Cards[0] != kept || len(db.History) != 1 {
		t.Fatalf("after delete: %d decks, %d cards, %d reviews", len(db.Decks), len(db.Cards), len(db.History))
	}
	db.DeleteCard(kept)
	if len(db.Cards) != 0 || len(db.History) != 0 {
		t.Fatal("DeleteCard left the card or its history")
	}
}

// Step 2: each rating moves the due date as expected.
func TestAnswerSchedules(t *testing.T) {
	db := newDB()
	d := addDeck(t, db, "A")
	want := map[sm2.Rating]time.Time{
		sm2.Again: day1.Add(10 * time.Minute),
		sm2.Hard:  time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC),
		sm2.Good:  time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC),
		sm2.Easy:  time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC),
	}
	for r, due := range want {
		c := addCard(t, db, d, r.String(), "x")
		db.Answer(c, r, day1, 0)
		if !c.Due.Equal(due) {
			t.Errorf("%v: due %v, want %v", r, c.Due, due)
		}
		if c.LastReview == nil || !c.LastReview.Equal(day1) {
			t.Errorf("%v: last review %v", r, c.LastReview)
		}
	}
	// Successful reviews make the interval grow.
	c := addCard(t, db, d, "grow", "x")
	now, prev := day1, 0
	for i := range 4 {
		db.Answer(c, sm2.Good, now, 0)
		if c.Interval <= prev {
			t.Fatalf("review %d: interval %d did not grow from %d", i, c.Interval, prev)
		}
		prev, now = c.Interval, c.Due.Add(9*time.Hour)
	}
}

// Step 3: only cards due today or earlier are queued; new cards are limited.
func TestReviewQueue(t *testing.T) {
	db := newDB()
	d := addDeck(t, db, "A")
	mk := func(front string, due time.Time) *Card {
		c := addCard(t, db, d, front, "x")
		last := day1
		c.LastReview, c.Due, c.Reps, c.Interval = &last, due, 1, 1
		return c
	}
	overdue := mk("overdue", day(1).Add(-48*time.Hour))
	today := mk("today", time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC))
	tonight := mk("tonight", time.Date(2026, 11, 5, 23, 0, 0, 0, time.UTC))
	mk("next week", day(11))
	for i := range 5 {
		addCard(t, db, d, fmt.Sprint("new", i), "x")
	}

	now := day(4) // 5 Nov
	q := db.ReviewQueue(Filter{}, now, 2)
	if len(q.Due) != 3 || q.Due[0] != overdue || q.Due[1] != today || q.Due[2] != tonight {
		t.Fatalf("due queue %v", fronts(q.Due))
	}
	if len(q.New) != 2 || q.New[0].Front != "new0" {
		t.Fatalf("new queue %v", fronts(q.New))
	}
	// Starting a new card uses up the day's allowance.
	db.Answer(q.New[0], sm2.Good, now, 0)
	if q := db.ReviewQueue(Filter{}, now, 2); len(q.New) != 1 {
		t.Fatalf("after one new card: %v", fronts(q.New))
	}
	if q := db.ReviewQueue(Filter{}, now.AddDate(0, 0, 1), 2); len(q.New) != 2 {
		t.Fatalf("next day: %v", fronts(q.New))
	}
	// After rating everything the queue is empty and the cards are in the future.
	for _, c := range db.ReviewQueue(Filter{}, now, 0).Due {
		db.Answer(c, sm2.Good, now, 0)
	}
	if q := db.ReviewQueue(Filter{}, now, 0); len(q.Due) != 0 {
		t.Fatalf("still due: %v", fronts(q.Due))
	}
	if next := db.NextDue(Filter{}, now); !next.After(now) {
		t.Fatalf("next due %v", next)
	}
}

func fronts(cs []*Card) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Front)
	}
	return out
}

// Step 4: tags, search and filtered queues.
func TestTagsAndSearch(t *testing.T) {
	db := newDB()
	es := addDeck(t, db, "Spanish")
	geo := addDeck(t, db, "Capitals")
	eat := addCard(t, db, es, "to eat", "comer", "verbs", "exam-prep")
	addCard(t, db, es, "house", "casa")
	paris := addCard(t, db, geo, "France", "Paris", "#Exam-Prep")
	if len(db.Tags) != 2 {
		t.Fatalf("tags %v (exam-prep should be reused case-insensitively)", db.Tags)
	}

	if got := fronts(db.Search("EAT", Filter{})); len(got) != 1 || got[0] != "to eat" {
		t.Fatalf("search eat = %v", got)
	}
	if got := fronts(db.Search("paris", Filter{})); len(got) != 1 || got[0] != "France" {
		t.Fatalf("search back = %v", got)
	}
	if got := db.Search("#exam-prep", Filter{}); len(got) != 2 {
		t.Fatalf("search #exam-prep = %v", fronts(got))
	}
	if got := db.Search("verb", Filter{}); len(got) != 1 {
		t.Fatalf("search by tag substring = %v", fronts(got))
	}

	tag := findTag(t, db, "exam-prep")
	q := db.ReviewQueue(Filter{TagID: tag.ID}, day1, -1)
	if len(q.New) != 2 {
		t.Fatalf("tag-filtered queue %v", fronts(q.Cards()))
	}
	q = db.ReviewQueue(Filter{DeckID: geo.ID}, day1, -1)
	if len(q.New) != 1 || q.New[0] != paris {
		t.Fatalf("deck-filtered queue %v", fronts(q.Cards()))
	}

	if err := db.RenameTag(tag, "exam"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*Card{eat, paris} {
		if names := db.TagNames(c); !strings.Contains(strings.Join(names, ","), "exam") || strings.Contains(strings.Join(names, ","), "exam-prep") {
			t.Fatalf("card %q tags after rename: %v", c.Front, names)
		}
	}
	if err := db.RenameTag(tag, "VERBS"); err == nil {
		t.Fatal("rename onto an existing tag accepted")
	}
	if n := db.DeleteTag(tag); n != 2 || len(db.TagNames(paris)) != 0 || len(db.TagNames(eat)) != 1 {
		t.Fatalf("DeleteTag: %d cards, paris %v, eat %v", n, db.TagNames(paris), db.TagNames(eat))
	}
	// Tags can exist without cards.
	if _, err := db.AddTag("difficult"); err != nil {
		t.Fatal(err)
	}
	if u := db.TagUsage(findTag(t, db, "difficult")); u != 0 {
		t.Fatalf("usage %d", u)
	}
}

// Step 5: review on day 1 and 2, skip day 3.
func TestStatsAcrossDays(t *testing.T) {
	db := newDB()
	d := addDeck(t, db, "A")
	a := addCard(t, db, d, "a", "x")
	b := addCard(t, db, d, "b", "x")
	addCard(t, db, d, "c", "x")

	db.Answer(a, sm2.Good, day(1), 0)
	db.Answer(b, sm2.Again, day(1), 0)
	db.Answer(b, sm2.Good, day(1).Add(15*time.Minute), 0)

	s := db.Stats(day(1), 7)
	if s.TotalCards != 3 || s.NewCards != 1 || s.ReviewedToday != 2 || s.ReviewsToday != 3 || s.Streak != 1 {
		t.Fatalf("day 1: %+v", s)
	}
	if s.Upcoming[0].Cards != 2 || s.DueToday != 0 {
		t.Fatalf("day 1 upcoming %+v due %d", s.Upcoming, s.DueToday)
	}

	if s := db.Stats(day(2), 7); s.DueToday != 2 || s.Streak != 1 || s.ReviewedNow || s.ReviewedToday != 0 {
		t.Fatalf("day 2 before reviewing: %+v", s)
	}
	db.Answer(a, sm2.Good, day(2), 0)
	if s := db.Stats(day(2), 7); s.Streak != 2 || s.ReviewedToday != 1 {
		t.Fatalf("day 2: %+v", s)
	}
	if s := db.Stats(day(3), 7); s.Streak != 2 {
		t.Fatalf("day 3 (not over yet): streak %d, want 2", s.Streak)
	}
	if s := db.Stats(day(4), 7); s.Streak != 0 {
		t.Fatalf("day 4 after skipping day 3: streak %d, want 0", s.Streak)
	}
	db.Answer(b, sm2.Good, day(4), 0)
	if s := db.Stats(day(4), 7); s.Streak != 1 {
		t.Fatalf("day 4 after reviewing: streak %d, want 1", s.Streak)
	}

	s = db.Stats(day(4), 7)
	if s.TotalReviews != 5 || s.Decks[0].Reviews != 5 || s.Decks[0].Retention != 0.8 {
		t.Fatalf("retention: %+v / %+v", s, s.Decks[0])
	}
}

func TestRetentionExampleAndLearned(t *testing.T) {
	db := newDB()
	d := addDeck(t, db, "A")
	empty := addDeck(t, db, "Empty")
	c := addCard(t, db, d, "a", "x")
	for i := range 20 {
		r := sm2.Good
		if i < 3 {
			r = sm2.Again
		}
		db.Answer(c, r, day1, 0)
	}
	s := db.Stats(day1, 0)
	if got := s.Decks[0].Retention; got != 0.85 {
		t.Fatalf("retention %v, want 0.85", got)
	}
	if s.Decks[1].Deck != empty || s.Decks[1].Retention != -1 {
		t.Fatalf("empty deck stats %+v", s.Decks[1])
	}
	if c.Interval < LearnedInterval || s.Learned != 1 || s.Decks[0].Learned != 1 {
		t.Fatalf("learned: interval %d, %d / %d", c.Interval, s.Learned, s.Decks[0].Learned)
	}
}

// Step 6: CSV import.
func TestImportCSV(t *testing.T) {
	db := newDB()
	addDeck(t, db, "Spanish")
	csv := string(rune(0xFEFF)) + "Front,Back,Deck,Tags\n" +
		"to eat,comer,spanish,verbs;exam-prep\n" +
		"\"Hello, world\",\"Hola,\nmundo\",,\n" +
		"France,Paris,Capitals,exam-prep\n"
	res := importCSV(t, db, csv)
	if res.CardsAdded != 3 || res.DecksCreated != 2 || res.TagsCreated != 2 {
		t.Fatalf("result %+v", res)
	}
	hello := db.Cards[1]
	if hello.Back != "Hola,\nmundo" || db.Deck(hello.DeckID).Name != "Inbox" {
		t.Fatalf("quoted row: %+v", hello)
	}
	if db.Deck(db.Cards[0].DeckID).Name != "Spanish" || len(db.Decks) != 3 {
		t.Fatal("existing deck not reused")
	}
	// Importing again only finds duplicates.
	res = importCSV(t, db, csv)
	if res.CardsAdded != 0 || res.Duplicates != 3 {
		t.Fatalf("re-import %+v", res)
	}
	// Positional columns without a header.
	res = importCSV(t, db, "a,b\nc,d,Other,t1\n")
	if res.CardsAdded != 2 || res.DecksCreated != 1 {
		t.Fatalf("headerless %+v", res)
	}
	// A bad row aborts the whole import.
	before := len(db.Cards)
	if _, err := db.ImportCSV(strings.NewReader("front,back\nok,fine\nmissing,\n"), "Inbox", day1); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("bad row error = %v", err)
	}
	if _, err := db.ImportCSV(strings.NewReader("front,answer\n"), "Inbox", day1); err == nil {
		t.Fatal("unknown column accepted")
	}
	if len(db.Cards) != before {
		t.Fatal("failed import changed the collection")
	}
}

// Step 6: export everything, delete everything, re-import.
func TestExportImportRoundTrip(t *testing.T) {
	db := newDB()
	es := addDeck(t, db, "Spanish")
	geo := addDeck(t, db, "Capitals")
	eat := addCard(t, db, es, "to eat", "comer", "verbs")
	addCard(t, db, geo, "France", "Paris", "exam")
	if _, err := db.AddTag("unused"); err != nil {
		t.Fatal(err)
	}
	db.Answer(eat, sm2.Again, day1, 2*time.Second)
	db.Answer(eat, sm2.Easy, day1.Add(time.Hour), 0)

	var js, cs bytes.Buffer
	if err := db.ExportJSON(&js, 0); err != nil {
		t.Fatal(err)
	}
	if err := db.ExportCSV(&cs, Filter{}); err != nil {
		t.Fatal(err)
	}
	snapshot := js.String()

	restored := newDB()
	res := importJSON(t, restored, snapshot)
	if res.CardsAdded != 2 || res.Reviews != 2 || res.DecksCreated != 2 || res.TagsCreated != 3 {
		t.Fatalf("json import %+v", res)
	}
	var again bytes.Buffer
	restored.ExportJSON(&again, 0)
	if again.String() != snapshot {
		t.Fatalf("restored collection differs:\n%s\nvs\n%s", again.String(), snapshot)
	}
	// Importing onto itself adds nothing.
	if res := importJSON(t, restored, snapshot); res.CardsAdded != 0 || res.Duplicates != 2 {
		t.Fatalf("self import %+v", res)
	}

	// CSV keeps each card's schedule.
	fromCSV := newDB()
	importCSV(t, fromCSV, cs.String())
	c := fromCSV.Cards[0]
	if c.Interval != eat.Interval || c.Ease != eat.Ease || !c.Due.Equal(eat.Due) || c.LastReview == nil || c.Lapses != 1 {
		t.Fatalf("csv card %+v, want schedule of %+v", c, eat)
	}

	// Single-deck export holds only that deck.
	var one bytes.Buffer
	db.ExportJSON(&one, geo.ID)
	part := newDB()
	importJSON(t, part, one.String())
	if len(part.Decks) != 1 || len(part.Cards) != 1 || len(part.Tags) != 1 || len(part.History) != 0 {
		t.Fatalf("deck export: %d decks %d cards %d tags %d reviews", len(part.Decks), len(part.Cards), len(part.Tags), len(part.History))
	}
}

func TestImportEdgeCases(t *testing.T) {
	db := newDB()
	// The header is found even when "front" isn't the first column.
	importCSV(t, db, "back,front\nhola,hello\n")
	if len(db.Cards) != 1 || db.Cards[0].Front != "hello" {
		t.Fatalf("cards %v", fronts(db.Cards))
	}
	for _, bad := range []string{
		"front,back,ease\nx,y,NaN\n",
		"front,back,ease\nx,y,Inf\n",
		"front,back,interval\nx,y,999999999\n",
	} {
		if _, err := db.ImportCSV(strings.NewReader(bad), "Inbox", day1); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}

	// A snapshot holding two identical cards restores both, with history.
	src := newDB()
	d := addDeck(t, src, "D")
	a, b := addCard(t, src, d, "q", "a"), addCard(t, src, d, "q", "a")
	src.Answer(a, sm2.Good, day1, 0)
	src.Answer(b, sm2.Good, day1, 0)
	var snap bytes.Buffer
	src.ExportJSON(&snap, 0)
	restored := newDB()
	if res := importJSON(t, restored, snap.String()); res.CardsAdded != 2 || res.Reviews != 2 {
		t.Fatalf("restore %+v", res)
	}
}
