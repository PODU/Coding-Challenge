// Package store holds the flashcard collection (decks, cards, tags and review
// history) and persists it as a single JSON file.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"srs/internal/sm2"
)

// Format identifies the on-disk and export file format.
const Format = "srs/1"

var ErrNotFound = errors.New("not found")

type Deck struct {
	ID      int64     `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
}

type Tag struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type Card struct {
	ID         int64      `json:"id"`
	DeckID     int64      `json:"deck_id"`
	Front      string     `json:"front"`
	Back       string     `json:"back"`
	TagIDs     []int64    `json:"tag_ids,omitempty"`
	Created    time.Time  `json:"created"`
	Interval   int        `json:"interval"` // days
	Ease       float64    `json:"ease"`
	Reps       int        `json:"reps"`
	Lapses     int        `json:"lapses"`
	Due        time.Time  `json:"due"`
	LastReview *time.Time `json:"last_review,omitempty"`
}

// IsNew reports whether the card has never been reviewed.
func (c *Card) IsNew() bool { return c.LastReview == nil }

func (c *Card) state() sm2.State {
	return sm2.State{Interval: c.Interval, Ease: c.Ease, Reps: c.Reps, Lapses: c.Lapses}
}

// Review is one entry of the review history.
type Review struct {
	CardID   int64      `json:"card_id"`
	Time     time.Time  `json:"time"`
	Rating   sm2.Rating `json:"rating"`
	Duration int64      `json:"duration_ms,omitempty"`
	Interval int        `json:"interval"` // interval the review produced
}

// DB is the whole collection. It is also the JSON export format.
type DB struct {
	Format  string    `json:"format"`
	NextID  Counters  `json:"next_id"`
	Decks   []*Deck   `json:"decks"`
	Tags    []*Tag    `json:"tags"`
	Cards   []*Card   `json:"cards"`
	History []*Review `json:"history"`
}

// Counters hold the next id to hand out for each kind of record. Ids are
// never reused, so a deleted card's id can't be mistaken for a new card.
type Counters struct {
	Deck int64 `json:"deck"`
	Tag  int64 `json:"tag"`
	Card int64 `json:"card"`
}

// Store is a collection loaded from (and saved to) a file.
type Store struct {
	DB
	path string
}

// Open loads the collection at path. A missing file is an empty collection.
func Open(path string) (*Store, error) {
	s := &Store{path: path, DB: DB{Format: Format}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	db, err := decode(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s.DB = *db
	return s, nil
}

func decode(data []byte) (*DB, error) {
	var db DB
	if err := json.Unmarshal(data, &db); err != nil {
		return nil, err
	}
	if db.Format != Format {
		return nil, fmt.Errorf("unsupported format %q (want %q)", db.Format, Format)
	}
	if err := db.validate(); err != nil {
		return nil, err
	}
	return &db, nil
}

// validate checks references so that later code can trust them.
func (db *DB) validate() error {
	decks, tags, cards := map[int64]bool{}, map[int64]bool{}, map[int64]bool{}
	seen := func(kind string, ids map[int64]bool, id int64, next *int64) error {
		if id <= 0 || ids[id] {
			return fmt.Errorf("invalid or duplicate %s id %d", kind, id)
		}
		ids[id] = true
		*next = max(*next, id+1)
		return nil
	}
	for _, d := range db.Decks {
		if err := seen("deck", decks, d.ID, &db.NextID.Deck); err != nil {
			return err
		}
	}
	for _, t := range db.Tags {
		if err := seen("tag", tags, t.ID, &db.NextID.Tag); err != nil {
			return err
		}
	}
	for _, c := range db.Cards {
		if err := seen("card", cards, c.ID, &db.NextID.Card); err != nil {
			return err
		}
		if !decks[c.DeckID] {
			return fmt.Errorf("card %d: unknown deck %d", c.ID, c.DeckID)
		}
		for _, t := range c.TagIDs {
			if !tags[t] {
				return fmt.Errorf("card %d: unknown tag %d", c.ID, t)
			}
		}
		if c.Interval < 0 || c.Interval > sm2.MaxInterval || c.Reps < 0 || c.Lapses < 0 {
			return fmt.Errorf("card %d: invalid schedule", c.ID)
		}
		if !validEase(c.Ease) {
			c.Ease = sm2.DefaultEase
		}
	}
	for _, r := range db.History {
		if !cards[r.CardID] {
			return fmt.Errorf("review history: unknown card %d", r.CardID)
		}
		if !r.Rating.Valid() {
			return fmt.Errorf("review history: invalid rating %d", r.Rating)
		}
	}
	return nil
}

// Save writes the collection atomically: a temp file renamed over the old one.
func (s *Store) Save() error {
	data, err := json.MarshalIndent(&s.DB, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".srs-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

// maxEase is far above anything SM-2 reaches in practice; it only exists to
// reject nonsense from hand-edited files.
const maxEase = 100.0

func validEase(e float64) bool { return e >= sm2.MinEase && e <= maxEase }

func newID(next *int64) int64 {
	*next = max(*next, 1)
	id := *next
	*next++
	return id
}

func cleanName(kind, name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", fmt.Errorf("%s name is empty", kind)
	}
	return name, nil
}

func (db *DB) Deck(id int64) *Deck {
	for _, d := range db.Decks {
		if d.ID == id {
			return d
		}
	}
	return nil
}

func (db *DB) deckByName(name string) *Deck {
	name = strings.Join(strings.Fields(name), " ")
	for _, d := range db.Decks {
		if strings.EqualFold(d.Name, name) {
			return d
		}
	}
	return nil
}

// FindDeck looks a deck up by name (case-insensitive) or by numeric id.
func (db *DB) FindDeck(ref string) (*Deck, error) {
	if d := db.deckByName(ref); d != nil {
		return d, nil
	}
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
		if d := db.Deck(id); d != nil {
			return d, nil
		}
	}
	return nil, fmt.Errorf("deck %q: %w", ref, ErrNotFound)
}

func (db *DB) AddDeck(name string, now time.Time) (*Deck, error) {
	name, err := cleanName("deck", name)
	if err != nil {
		return nil, err
	}
	if db.deckByName(name) != nil {
		return nil, fmt.Errorf("deck %q already exists", name)
	}
	d := &Deck{ID: newID(&db.NextID.Deck), Name: name, Created: now}
	db.Decks = append(db.Decks, d)
	return d, nil
}

func (db *DB) RenameDeck(d *Deck, name string) error {
	name, err := cleanName("deck", name)
	if err != nil {
		return err
	}
	if other := db.deckByName(name); other != nil && other != d {
		return fmt.Errorf("deck %q already exists", name)
	}
	d.Name = name
	return nil
}

// DeckCards returns the cards in a deck.
func (db *DB) DeckCards(deckID int64) []*Card {
	var out []*Card
	for _, c := range db.Cards {
		if c.DeckID == deckID {
			out = append(out, c)
		}
	}
	return out
}

// DeleteDeck removes a deck with all its cards and their history, and returns
// the number of cards removed.
func (db *DB) DeleteDeck(d *Deck) int {
	n := 0
	db.Cards = slices.DeleteFunc(db.Cards, func(c *Card) bool {
		if c.DeckID == d.ID {
			n++
			db.dropHistory(c.ID)
			return true
		}
		return false
	})
	db.Decks = slices.DeleteFunc(db.Decks, func(x *Deck) bool { return x == d })
	return n
}

func (db *DB) Tag(id int64) *Tag {
	for _, t := range db.Tags {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func (db *DB) FindTag(name string) (*Tag, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "#")
	for _, t := range db.Tags {
		if strings.EqualFold(t.Name, name) {
			return t, nil
		}
	}
	return nil, fmt.Errorf("tag %q: %w", name, ErrNotFound)
}

func cleanTag(name string) (string, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "#")
	if name == "" {
		return "", errors.New("tag name is empty")
	}
	if strings.ContainsAny(name, ",; \t\r\n") {
		return "", fmt.Errorf("tag %q: tags can't contain spaces, commas or semicolons", name)
	}
	return name, nil
}

func (db *DB) AddTag(name string) (*Tag, error) {
	name, err := cleanTag(name)
	if err != nil {
		return nil, err
	}
	if _, err := db.FindTag(name); err == nil {
		return nil, fmt.Errorf("tag %q already exists", name)
	}
	t := &Tag{ID: newID(&db.NextID.Tag), Name: name}
	db.Tags = append(db.Tags, t)
	return t, nil
}

// ensureTag returns the tag with that name, creating it if needed.
func (db *DB) ensureTag(name string) (*Tag, error) {
	name, err := cleanTag(name)
	if err != nil {
		return nil, err
	}
	if t, err := db.FindTag(name); err == nil {
		return t, nil
	}
	return db.AddTag(name)
}

// RenameTag renames a tag. Cards refer to tags by id, so every card using it
// picks up the new name.
func (db *DB) RenameTag(t *Tag, name string) error {
	name, err := cleanTag(name)
	if err != nil {
		return err
	}
	if other, err := db.FindTag(name); err == nil && other != t {
		return fmt.Errorf("tag %q already exists", name)
	}
	t.Name = name
	return nil
}

// DeleteTag removes a tag from the collection and from every card. It returns
// how many cards had it.
func (db *DB) DeleteTag(t *Tag) int {
	n := 0
	for _, c := range db.Cards {
		if i := slices.Index(c.TagIDs, t.ID); i >= 0 {
			c.TagIDs = slices.Delete(c.TagIDs, i, i+1)
			n++
		}
	}
	db.Tags = slices.DeleteFunc(db.Tags, func(x *Tag) bool { return x == t })
	return n
}

// TagUsage returns how many cards carry the tag.
func (db *DB) TagUsage(t *Tag) int {
	n := 0
	for _, c := range db.Cards {
		if slices.Contains(c.TagIDs, t.ID) {
			n++
		}
	}
	return n
}

// TagNames returns the names of a card's tags.
func (db *DB) TagNames(c *Card) []string {
	var out []string
	for _, id := range c.TagIDs {
		if t := db.Tag(id); t != nil {
			out = append(out, t.Name)
		}
	}
	return out
}

func (db *DB) tagIDs(names []string) ([]int64, error) {
	var ids []int64
	for _, n := range names {
		if strings.TrimSpace(n) == "" {
			continue
		}
		t, err := db.ensureTag(n)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(ids, t.ID) {
			ids = append(ids, t.ID)
		}
	}
	return ids, nil
}

func (db *DB) Card(id int64) (*Card, error) {
	for _, c := range db.Cards {
		if c.ID == id {
			return c, nil
		}
	}
	return nil, fmt.Errorf("card %d: %w", id, ErrNotFound)
}

func cleanText(field, s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("card %s is empty", field)
	}
	return s, nil
}

// AddCard creates a new, never-reviewed card. Missing tags are created.
func (db *DB) AddCard(d *Deck, front, back string, tags []string, now time.Time) (*Card, error) {
	front, err := cleanText("front", front)
	if err != nil {
		return nil, err
	}
	back, err = cleanText("back", back)
	if err != nil {
		return nil, err
	}
	ids, err := db.tagIDs(tags)
	if err != nil {
		return nil, err
	}
	st := sm2.New()
	c := &Card{
		ID: newID(&db.NextID.Card), DeckID: d.ID, Front: front, Back: back, TagIDs: ids,
		Created: now, Ease: st.Ease, Due: now,
	}
	db.Cards = append(db.Cards, c)
	return c, nil
}

// CardEdit lists the fields to change; nil means "leave alone".
type CardEdit struct {
	Front, Back *string
	Deck        *Deck
	Tags        *[]string
}

func (db *DB) EditCard(c *Card, e CardEdit) error {
	front, back := c.Front, c.Back
	var err error
	if e.Front != nil {
		if front, err = cleanText("front", *e.Front); err != nil {
			return err
		}
	}
	if e.Back != nil {
		if back, err = cleanText("back", *e.Back); err != nil {
			return err
		}
	}
	tags := c.TagIDs
	if e.Tags != nil {
		if tags, err = db.tagIDs(*e.Tags); err != nil {
			return err
		}
	}
	c.Front, c.Back, c.TagIDs = front, back, tags
	if e.Deck != nil {
		c.DeckID = e.Deck.ID
	}
	return nil
}

func (db *DB) DeleteCard(c *Card) {
	db.Cards = slices.DeleteFunc(db.Cards, func(x *Card) bool { return x == c })
	db.dropHistory(c.ID)
}

func (db *DB) dropHistory(cardID int64) {
	db.History = slices.DeleteFunc(db.History, func(r *Review) bool { return r.CardID == cardID })
}

// StartOfDay returns midnight at the start of t's day, in t's location.
func StartOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// Preview returns the state and due time the card would get if rated r.
func Preview(c *Card, r sm2.Rating, now time.Time) (sm2.State, time.Time) {
	next := sm2.Next(c.state(), r)
	if next.Interval == 0 {
		return next, now.Add(sm2.RelearnDelay)
	}
	return next, StartOfDay(now).AddDate(0, 0, next.Interval)
}

// Answer applies a rating to a card and records it in the history.
func (db *DB) Answer(c *Card, r sm2.Rating, now time.Time, took time.Duration) error {
	if !r.Valid() {
		return fmt.Errorf("invalid rating %d", r)
	}
	next, due := Preview(c, r, now)
	c.Interval, c.Ease, c.Reps, c.Lapses = next.Interval, next.Ease, next.Reps, next.Lapses
	c.Due = due
	t := now
	c.LastReview = &t
	db.History = append(db.History, &Review{
		CardID: c.ID, Time: now, Rating: r, Duration: took.Milliseconds(), Interval: next.Interval,
	})
	return nil
}
