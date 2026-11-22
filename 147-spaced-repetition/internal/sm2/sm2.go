// Package sm2 implements the SuperMemo-2 scheduling algorithm, adapted to the
// four answer buttons (Again, Hard, Good, Easy) that most flashcard apps use.
package sm2

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Rating is how well the user recalled a card.
type Rating int

const (
	Again Rating = 1 + iota
	Hard
	Good
	Easy
)

const (
	DefaultEase  = 2.5
	MinEase      = 1.3
	MaxInterval  = 36500 // days
	RelearnDelay = 10 * time.Minute
)

var names = [...]string{Again: "Again", Hard: "Hard", Good: "Good", Easy: "Easy"}

func (r Rating) String() string {
	if r.Valid() {
		return names[r]
	}
	return fmt.Sprintf("Rating(%d)", int(r))
}

func (r Rating) Valid() bool { return r >= Again && r <= Easy }

// Quality maps the rating onto SM-2's 0-5 grade. Again counts as 2.
func (r Rating) Quality() int { return int(r) + 1 }

// ParseRating accepts 1-4 or a (prefix of a) rating name, case-insensitively.
func ParseRating(s string) (Rating, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) == 1 && s[0] >= '1' && s[0] <= '4' {
		return Rating(s[0] - '0'), nil
	}
	if s != "" {
		for r := Again; r <= Easy; r++ {
			if strings.HasPrefix(strings.ToLower(names[r]), s) {
				return r, nil
			}
		}
	}
	return 0, fmt.Errorf("invalid rating %q (want 1-4 or again/hard/good/easy)", s)
}

// State is the scheduling state SM-2 keeps per card.
type State struct {
	Interval int     // days until the next review; 0 while relearning
	Ease     float64 // ease factor, >= MinEase
	Reps     int     // successful reviews in a row
	Lapses   int     // times the card was forgotten
}

// New returns the state of a card that has never been reviewed.
func New() State { return State{Ease: DefaultEase} }

// Next returns the state after answering a card with rating r.
//
// Ease uses the SM-2 formula EF' = EF + 0.1 - (5-q)(0.08 + (5-q)0.02).
// Good gets the SM-2 intervals (1 day, 6 days, then previous * EF). Plain
// SM-2 gives every passing grade the same interval, so Hard is shorter and
// Easy longer to make each button mean something.
func Next(s State, r Rating) State {
	if s.Ease < MinEase {
		s.Ease = DefaultEase
	}
	q := float64(r.Quality())
	ease := s.Ease + 0.1 - (5-q)*(0.08+(5-q)*0.02)
	ease = math.Max(MinEase, math.Round(ease*100)/100) // drop float noise

	if r == Again {
		return State{Ease: ease, Lapses: s.Lapses + 1}
	}

	var interval int
	if s.Reps == 0 {
		interval = 1
		if r == Easy {
			interval = 4
		}
	} else {
		hard := max(s.Interval+1, round(float64(s.Interval)*1.2))
		good := round(float64(s.Interval) * s.Ease)
		if s.Reps == 1 {
			good = 6
		}
		good = max(good, hard)

		switch r {
		case Hard:
			interval = hard
		case Good:
			interval = good
		case Easy:
			interval = max(good+1, round(float64(good)*1.3))
		}
	}
	return State{Interval: min(interval, MaxInterval), Ease: ease, Reps: s.Reps + 1, Lapses: s.Lapses}
}

func round(f float64) int { return int(math.Round(f)) }
