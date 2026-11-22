package store

import (
	"slices"
	"strings"
	"time"

	"srs/internal/sm2"
)

// LearnedInterval is the interval (days) at which a card counts as learned.
const LearnedInterval = 21

// Filter narrows cards to one deck and/or one tag. Zero values match all.
type Filter struct {
	DeckID int64
	TagID  int64
}

func (f Filter) Match(c *Card) bool {
	return (f.DeckID == 0 || c.DeckID == f.DeckID) &&
		(f.TagID == 0 || slices.Contains(c.TagIDs, f.TagID))
}

// FilterCards returns the cards matching f, in creation order.
func (db *DB) FilterCards(f Filter) []*Card {
	var out []*Card
	for _, c := range db.Cards {
		if f.Match(c) {
			out = append(out, c)
		}
	}
	return out
}

// Queue is the review queue for a day.
type Queue struct {
	Due []*Card // previously reviewed cards due today or earlier, oldest first
	New []*Card // never-reviewed cards introduced today
}

func (q Queue) Cards() []*Card { return append(slices.Clone(q.Due), q.New...) }

// newToday counts cards whose first review happened on now's day.
func (db *DB) newToday(now time.Time) int {
	start, end := StartOfDay(now), StartOfDay(now).AddDate(0, 0, 1)
	first := map[int64]time.Time{}
	for _, r := range db.History {
		if t, ok := first[r.CardID]; !ok || r.Time.Before(t) {
			first[r.CardID] = r.Time
		}
	}
	n := 0
	for _, t := range first {
		if !t.Before(start) && t.Before(end) {
			n++
		}
	}
	return n
}

// ReviewQueue returns the cards to study today: every reviewed card due by
// the end of today, plus up to newPerDay new cards (less any new cards
// already started today). newPerDay < 0 means no limit.
func (db *DB) ReviewQueue(f Filter, now time.Time, newPerDay int) Queue {
	end := StartOfDay(now).AddDate(0, 0, 1)
	var q Queue
	for _, c := range db.Cards {
		if !f.Match(c) {
			continue
		}
		switch {
		case c.IsNew():
			q.New = append(q.New, c)
		case c.Due.Before(end):
			q.Due = append(q.Due, c)
		}
	}
	slices.SortStableFunc(q.Due, func(a, b *Card) int { return a.Due.Compare(b.Due) })
	if newPerDay >= 0 {
		q.New = q.New[:min(len(q.New), max(0, newPerDay-db.newToday(now)))]
	}
	return q
}

// NextDue returns the earliest due time after the end of today among the
// cards matching f, or the zero time if there is none.
func (db *DB) NextDue(f Filter, now time.Time) time.Time {
	end := StartOfDay(now).AddDate(0, 0, 1)
	var next time.Time
	for _, c := range db.Cards {
		if f.Match(c) && !c.IsNew() && !c.Due.Before(end) && (next.IsZero() || c.Due.Before(next)) {
			next = c.Due
		}
	}
	return next
}

// Search finds cards whose front, back or tag names contain query
// (case-insensitive). A query starting with # matches tag names exactly.
func (db *DB) Search(query string, f Filter) []*Card {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil
	}
	if strings.HasPrefix(query, "#") {
		t, err := db.FindTag(query)
		if err != nil {
			return nil
		}
		f.TagID = t.ID
		return db.FilterCards(f)
	}
	q := strings.ToLower(query)
	var out []*Card
	for _, c := range db.Cards {
		if !f.Match(c) {
			continue
		}
		hit := strings.Contains(strings.ToLower(c.Front), q) || strings.Contains(strings.ToLower(c.Back), q)
		for _, name := range db.TagNames(c) {
			hit = hit || strings.Contains(strings.ToLower(name), q)
		}
		if hit {
			out = append(out, c)
		}
	}
	return out
}

type DayCount struct {
	Day   time.Time
	Cards int
}

type DeckStats struct {
	Deck      *Deck
	Cards     int
	New       int
	Learned   int
	Reviews   int
	Retention float64 // fraction of reviews not rated Again; -1 with no reviews
}

type Dashboard struct {
	TotalCards    int
	NewCards      int
	Learned       int
	ReviewsToday  int
	ReviewedToday int // distinct cards
	DueToday      int // reviewed cards due by the end of today (overdue included)
	Upcoming      []DayCount
	Streak        int
	ReviewedNow   bool // whether today already counts towards the streak
	TotalReviews  int
	Retention     float64
	Decks         []DeckStats
}

// Stats computes the dashboard for the day containing now. Upcoming covers
// the next `days` days after today.
func (db *DB) Stats(now time.Time, days int) Dashboard {
	today := StartOfDay(now)
	tomorrow := today.AddDate(0, 0, 1)
	d := Dashboard{TotalCards: len(db.Cards), Retention: -1}

	d.Upcoming = make([]DayCount, days)
	for i := range d.Upcoming {
		d.Upcoming[i].Day = today.AddDate(0, 0, i+1)
	}
	for _, c := range db.Cards {
		switch {
		case c.IsNew():
			d.NewCards++
		case c.Due.Before(tomorrow):
			d.DueToday++
		default:
			for i := range d.Upcoming {
				if StartOfDay(c.Due.In(today.Location())).Equal(d.Upcoming[i].Day) {
					d.Upcoming[i].Cards++
				}
			}
		}
		if c.Interval >= LearnedInterval {
			d.Learned++
		}
	}

	reviewDays := map[string]bool{}
	seenToday := map[int64]bool{}
	passed := 0
	for _, r := range db.History {
		day := StartOfDay(r.Time.In(now.Location()))
		reviewDays[day.Format(time.DateOnly)] = true
		if day.Equal(today) {
			d.ReviewsToday++
			seenToday[r.CardID] = true
		}
		if r.Rating != sm2.Again {
			passed++
		}
	}
	d.ReviewedToday = len(seenToday)
	d.TotalReviews = len(db.History)
	if d.TotalReviews > 0 {
		d.Retention = float64(passed) / float64(d.TotalReviews)
	}

	// The streak counts back from today, or from yesterday if nothing has
	// been reviewed yet today: the day isn't over, so the streak isn't lost.
	day := today
	d.ReviewedNow = reviewDays[today.Format(time.DateOnly)]
	if !d.ReviewedNow {
		day = today.AddDate(0, 0, -1)
	}
	for reviewDays[day.Format(time.DateOnly)] {
		d.Streak++
		day = day.AddDate(0, 0, -1)
	}

	d.Decks = db.deckStats()
	return d
}

func (db *DB) deckStats() []DeckStats {
	byID := map[int64]*DeckStats{}
	out := make([]DeckStats, len(db.Decks))
	for i, dk := range db.Decks {
		out[i] = DeckStats{Deck: dk, Retention: -1}
		byID[dk.ID] = &out[i]
	}
	deckOf := map[int64]int64{}
	for _, c := range db.Cards {
		deckOf[c.ID] = c.DeckID
		s := byID[c.DeckID]
		s.Cards++
		if c.IsNew() {
			s.New++
		}
		if c.Interval >= LearnedInterval {
			s.Learned++
		}
	}
	passed := map[int64]int{}
	for _, r := range db.History {
		s := byID[deckOf[r.CardID]]
		if s == nil {
			continue
		}
		s.Reviews++
		if r.Rating != sm2.Again {
			passed[s.Deck.ID]++
		}
	}
	for i := range out {
		if out[i].Reviews > 0 {
			out[i].Retention = float64(passed[out[i].Deck.ID]) / float64(out[i].Reviews)
		}
	}
	return out
}
