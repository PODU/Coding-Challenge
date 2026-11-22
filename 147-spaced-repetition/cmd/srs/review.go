package main

import (
	"fmt"
	"strings"

	"srs/internal/sm2"
	"srs/internal/store"
)

func cmdReview(e *env, args []string) error {
	fs := e.flags("review")
	deck, tag := fs.String("deck", "", ""), fs.String("tag", "", "")
	newPerDay := fs.Int("new", 20, "")
	if _, err := parse(fs, args, 0, 0); err != nil {
		return err
	}
	st, now, err := e.open()
	if err != nil {
		return err
	}
	f, err := filter(st, *deck, *tag)
	if err != nil {
		return err
	}
	q := st.ReviewQueue(f, now, *newPerDay)
	queue := q.Cards()
	if len(queue) == 0 {
		fmt.Fprint(e.out, "Nothing to review today.")
		if next := st.NextDue(f, now); !next.IsZero() {
			fmt.Fprintf(e.out, " Next card is due %s.", dayLabel(next, now))
		}
		fmt.Fprintln(e.out)
		return nil
	}
	fmt.Fprintf(e.out, "%s due, %s. Press Enter to show the answer; q quits (progress is saved).\n",
		plural(len(q.Due), "card"), plural(len(q.New), "new card"))

	done, ratings := 0, map[sm2.Rating]int{}
	for len(queue) > 0 {
		c := queue[0] // removed from the queue only once answered
		if now, err = e.now(); err != nil {
			return err
		}
		start := e.clock()

		where := st.Deck(c.DeckID).Name
		if tags := st.TagNames(c); len(tags) > 0 {
			where += "  #" + strings.Join(tags, " #")
		}
		if c.IsNew() {
			where += "  (new)"
		}
		fmt.Fprintf(e.out, "\n[%d left] %s\nQ: %s\n", len(queue), where, c.Front)
		fmt.Fprint(e.out, "   (Enter to show answer) ")
		if line, ok := e.readLine(); !ok || strings.EqualFold(line, "q") {
			break
		}
		fmt.Fprintf(e.out, "A: %s\n", c.Back)

		var opts []string
		for r := sm2.Again; r <= sm2.Easy; r++ {
			next, _ := store.Preview(c, r, now)
			opts = append(opts, fmt.Sprintf("%d %s (%s)", r, r, intervalLabel(next.Interval)))
		}
		r, ok := e.askRating(strings.Join(opts, "   "))
		if !ok {
			break
		}
		if err := st.Answer(c, r, now, e.clock().Sub(start)); err != nil {
			return err
		}
		if err := st.Save(); err != nil {
			return err
		}
		done++
		ratings[r]++
		queue = queue[1:]
		if r == sm2.Again {
			queue = append(queue, c) // see it again before the session ends
		}
	}

	status := "Session complete"
	if len(queue) > 0 {
		status = fmt.Sprintf("Stopped with %s left", plural(len(queue), "card"))
	}
	fmt.Fprintf(e.out, "\n%s: %s given", status, plural(done, "answer"))
	if done > 0 {
		var parts []string
		for r := sm2.Again; r <= sm2.Easy; r++ {
			if ratings[r] > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", ratings[r], r))
			}
		}
		fmt.Fprintf(e.out, " (%s)", strings.Join(parts, ", "))
	}
	fmt.Fprintln(e.out, ".")
	if len(queue) == 0 {
		if next := st.NextDue(f, now); !next.IsZero() {
			fmt.Fprintf(e.out, "Next review: %s.\n", dayLabel(next, now))
		}
	}
	return nil
}

// askRating prompts until it gets a valid rating; ok is false on quit or EOF.
func (e *env) askRating(options string) (sm2.Rating, bool) {
	for {
		fmt.Fprintf(e.out, "   %s\n   > ", options)
		line, ok := e.readLine()
		if !ok || strings.EqualFold(line, "q") {
			return 0, false
		}
		if r, err := sm2.ParseRating(line); err == nil {
			return r, true
		}
		fmt.Fprintln(e.out, "   Please answer 1-4 (or again/hard/good/easy).")
	}
}

func intervalLabel(days int) string {
	switch {
	case days == 0:
		return fmt.Sprintf("%.0fm", sm2.RelearnDelay.Minutes())
	case days < 31:
		return fmt.Sprintf("%dd", days)
	case days < 365:
		return fmt.Sprintf("%.1fmo", float64(days)/30.4)
	}
	return fmt.Sprintf("%.1fy", float64(days)/365.25)
}
