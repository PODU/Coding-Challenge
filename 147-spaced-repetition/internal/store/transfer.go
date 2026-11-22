package store

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"srs/internal/sm2"
)

// csvColumns is the header written by ExportCSV. Import needs front and back;
// the rest are optional, and the scheduling columns let a CSV export restore
// each card's progress (but not its review history; use JSON for that).
var csvColumns = []string{"front", "back", "deck", "tags", "interval", "ease", "reps", "lapses", "due", "last_review", "created"}

// ImportResult summarises an import.
type ImportResult struct {
	DecksCreated, TagsCreated, CardsAdded, Duplicates, Reviews int
}

func (r ImportResult) String() string {
	return fmt.Sprintf("%d cards added, %d duplicates skipped, %d decks and %d tags created, %d reviews restored",
		r.CardsAdded, r.Duplicates, r.DecksCreated, r.TagsCreated, r.Reviews)
}

// findDuplicate returns an existing card in the deck with the same text.
func (db *DB) findDuplicate(deckID int64, front, back string) *Card {
	for _, c := range db.Cards {
		if c.DeckID == deckID && c.Front == front && c.Back == back {
			return c
		}
	}
	return nil
}

// importer tracks what an import created, for the result counts.
type importer struct {
	db  *DB
	now time.Time
	res ImportResult
}

// deck finds a deck by name (never by id), creating it if missing.
func (im *importer) deck(name string, created time.Time) (*Deck, error) {
	if d := im.db.deckByName(name); d != nil {
		return d, nil
	}
	d, err := im.db.AddDeck(name, created)
	if err == nil {
		im.res.DecksCreated++
	}
	return d, err
}

func (im *importer) tags(names []string) error {
	for _, n := range names {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		if _, err := im.db.FindTag(n); err != nil {
			if _, err := im.db.AddTag(n); err != nil {
				return err
			}
			im.res.TagsCreated++
		}
	}
	return nil
}

func splitTags(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == ',' || r == ' ' })
}

// ImportCSV adds cards from CSV. If the first row is a header naming a
// "front" column, columns are matched by name (see csvColumns); otherwise
// they are front, back, deck, tags in that order. Tags are separated by
// semicolons. Rows without a deck go to defaultDeck. Missing decks and tags
// are created. A card whose deck, front and back match an existing card is
// skipped, so importing the same file twice is harmless.
//
// Nothing is changed if any row is invalid.
func (db *DB) ImportCSV(r io.Reader, defaultDeck string, now time.Time) (ImportResult, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	rows, err := cr.ReadAll()
	if err != nil {
		return ImportResult{}, err
	}
	col := map[string]int{"front": 0, "back": 1, "deck": 2, "tags": 3}
	firstLine := 1
	header := func(s string) string {
		s = strings.TrimPrefix(s, string(rune(0xFEFF))) // Excel adds a BOM
		return strings.ToLower(strings.TrimSpace(s))
	}
	if len(rows) > 0 && slices.ContainsFunc(rows[0], func(s string) bool { return header(s) == "front" }) {
		col = map[string]int{}
		for i, h := range rows[0] {
			h = header(h)
			if !slices.Contains(csvColumns, h) {
				return ImportResult{}, fmt.Errorf("line 1: unknown column %q (known: %s)", h, strings.Join(csvColumns, ", "))
			}
			col[h] = i
		}
		if _, ok := col["back"]; !ok {
			return ImportResult{}, errors.New(`line 1: header has no "back" column`)
		}
		rows = rows[1:]
		firstLine = 2
	}

	work := cloneDB(db)
	im := &importer{db: work, now: now}
	for i, row := range rows {
		if err := im.csvRow(csvRecord{row, col}, defaultDeck); err != nil {
			return ImportResult{}, fmt.Errorf("line %d: %w", i+firstLine, err)
		}
	}
	*db = *work
	return im.res, nil
}

// csvRecord is one CSV row, read by column name.
type csvRecord struct {
	fields []string
	col    map[string]int
}

func (r csvRecord) get(name string) string {
	if i, ok := r.col[name]; ok && i < len(r.fields) {
		return strings.TrimSpace(r.fields[i])
	}
	return ""
}

func (r csvRecord) number(name string) (int, error) {
	s := r.get(name)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s: invalid number %q", name, s)
	}
	return n, nil
}

func (r csvRecord) time(name string) (*time.Time, error) {
	s := r.get(name)
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &t, nil
}

func (im *importer) csvRow(rec csvRecord, defaultDeck string) error {
	if len(rec.fields) == 1 && strings.TrimSpace(rec.fields[0]) == "" {
		return nil // blank line
	}
	deckName := rec.get("deck")
	if deckName == "" {
		deckName = defaultDeck
	}
	d, err := im.deck(deckName, im.now)
	if err != nil {
		return err
	}
	tags := splitTags(rec.get("tags"))
	if err := im.tags(tags); err != nil {
		return err
	}
	front, back := rec.get("front"), rec.get("back")
	if im.db.findDuplicate(d.ID, front, back) != nil {
		im.res.Duplicates++
		return nil
	}
	created, err := rec.time("created")
	if err != nil {
		return err
	}
	if created == nil {
		created = &im.now
	}
	c, err := im.db.AddCard(d, front, back, tags, *created)
	if err != nil {
		return err
	}
	if err := applySchedule(c, rec); err != nil {
		return err
	}
	im.res.CardsAdded++
	return nil
}

// applySchedule copies the scheduling columns of a CSV export, if present.
func applySchedule(c *Card, rec csvRecord) (err error) {
	if c.Interval, err = rec.number("interval"); err != nil {
		return err
	}
	if c.Interval > sm2.MaxInterval {
		return fmt.Errorf("interval: %d days is over the %d day limit", c.Interval, sm2.MaxInterval)
	}
	if c.Reps, err = rec.number("reps"); err != nil {
		return err
	}
	if c.Lapses, err = rec.number("lapses"); err != nil {
		return err
	}
	if s := rec.get("ease"); s != "" {
		c.Ease, err = strconv.ParseFloat(s, 64)
		if err != nil || !validEase(c.Ease) {
			return fmt.Errorf("ease: invalid value %q (want %.1f-%.0f)", s, sm2.MinEase, maxEase)
		}
	}
	due, err := rec.time("due")
	if err != nil {
		return err
	}
	if due != nil {
		c.Due = *due
	}
	c.LastReview, err = rec.time("last_review")
	return err
}

// ExportCSV writes the cards matching f, with their scheduling state.
func (db *DB) ExportCSV(w io.Writer, f Filter) error {
	cw := csv.NewWriter(w)
	cw.Write(csvColumns)
	for _, c := range db.FilterCards(f) {
		last := ""
		if c.LastReview != nil {
			last = c.LastReview.Format(time.RFC3339)
		}
		cw.Write([]string{
			c.Front, c.Back, db.Deck(c.DeckID).Name, strings.Join(db.TagNames(c), ";"),
			strconv.Itoa(c.Interval), strconv.FormatFloat(c.Ease, 'f', -1, 64),
			strconv.Itoa(c.Reps), strconv.Itoa(c.Lapses),
			c.Due.Format(time.RFC3339), last, c.Created.Format(time.RFC3339),
		})
	}
	cw.Flush()
	return cw.Error()
}

// ExportJSON writes a snapshot: decks, tags, cards and review history. With
// deckID set it holds only that deck, its cards, their tags and history.
func (db *DB) ExportJSON(w io.Writer, deckID int64) error {
	out := cloneDB(db)
	if deckID != 0 {
		keep := map[int64]bool{}
		tags := map[int64]bool{}
		out.Decks = slices.DeleteFunc(out.Decks, func(d *Deck) bool { return d.ID != deckID })
		out.Cards = slices.DeleteFunc(out.Cards, func(c *Card) bool {
			if c.DeckID != deckID {
				return true
			}
			keep[c.ID] = true
			for _, t := range c.TagIDs {
				tags[t] = true
			}
			return false
		})
		out.Tags = slices.DeleteFunc(out.Tags, func(t *Tag) bool { return !tags[t.ID] })
		out.History = slices.DeleteFunc(out.History, func(r *Review) bool { return !keep[r.CardID] })
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

// ImportJSON merges a JSON snapshot into the collection. Decks and tags are
// matched by name; cards that already exist (same deck, front and back) are
// skipped along with their history, so restoring onto a partial collection
// doesn't create duplicates. Nothing is changed if the file is invalid.
func (db *DB) ImportJSON(r io.Reader, now time.Time) (ImportResult, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return ImportResult{}, err
	}
	src, err := decode(data)
	if err != nil {
		return ImportResult{}, err
	}
	work := cloneDB(db)
	im := &importer{db: work, now: now}

	deckMap := map[int64]*Deck{}
	for _, d := range src.Decks {
		nd, err := im.deck(d.Name, d.Created)
		if err != nil {
			return ImportResult{}, err
		}
		deckMap[d.ID] = nd
	}
	tagName := map[int64]string{}
	for _, t := range src.Tags {
		if err := im.tags([]string{t.Name}); err != nil {
			return ImportResult{}, err
		}
		tagName[t.ID] = t.Name
	}
	cardMap := map[int64]int64{}
	for _, c := range src.Cards {
		d := deckMap[c.DeckID]
		if existing := db.deckByName(d.Name); existing != nil && db.findDuplicate(existing.ID, strings.TrimSpace(c.Front), strings.TrimSpace(c.Back)) != nil {
			im.res.Duplicates++
			continue
		}
		var tags []string
		for _, id := range c.TagIDs {
			tags = append(tags, tagName[id])
		}
		nc, err := work.AddCard(d, c.Front, c.Back, tags, c.Created)
		if err != nil {
			return ImportResult{}, fmt.Errorf("card %d: %w", c.ID, err)
		}
		nc.Interval, nc.Ease, nc.Reps, nc.Lapses = c.Interval, c.Ease, c.Reps, c.Lapses
		nc.Due, nc.LastReview = c.Due, c.LastReview
		cardMap[c.ID] = nc.ID
		im.res.CardsAdded++
	}
	for _, rv := range src.History {
		if id, ok := cardMap[rv.CardID]; ok {
			cp := *rv
			cp.CardID = id
			work.History = append(work.History, &cp)
			im.res.Reviews++
		}
	}
	*db = *work
	return im.res, nil
}

// cloneDB deep-copies a collection so a failed import can be thrown away.
func cloneDB(db *DB) *DB {
	out := &DB{Format: Format, NextID: db.NextID}
	for _, d := range db.Decks {
		cp := *d
		out.Decks = append(out.Decks, &cp)
	}
	for _, t := range db.Tags {
		cp := *t
		out.Tags = append(out.Tags, &cp)
	}
	for _, c := range db.Cards {
		cp := *c
		cp.TagIDs = slices.Clone(c.TagIDs)
		if c.LastReview != nil {
			t := *c.LastReview
			cp.LastReview = &t
		}
		out.Cards = append(out.Cards, &cp)
	}
	for _, r := range db.History {
		cp := *r
		out.History = append(out.History, &cp)
	}
	return out
}
