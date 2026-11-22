package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"srs/internal/store"
)

func cmdDeckList(e *env, args []string) error {
	if _, err := parse(e.flags("deck list"), args, 0, 0); err != nil {
		return err
	}
	st, now, err := e.open()
	if err != nil {
		return err
	}
	if len(st.Decks) == 0 {
		fmt.Fprintln(e.out, "No decks yet. Create one with: srs deck add NAME")
		return nil
	}
	stats := st.Stats(now, 0)
	tw := tabwriter.NewWriter(e.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tDECK\tCARDS\tNEW\tDUE TODAY")
	for _, ds := range stats.Decks {
		q := st.ReviewQueue(store.Filter{DeckID: ds.Deck.ID}, now, 0)
		fmt.Fprintf(tw, "%d\t%s\t%d\t%d\t%d\n", ds.Deck.ID, ds.Deck.Name, ds.Cards, ds.New, len(q.Due))
	}
	return tw.Flush()
}

func cmdDeckAdd(e *env, args []string) error {
	pos, err := parse(e.flags("deck add"), args, 1, -1)
	if err != nil {
		return err
	}
	st, now, err := e.open()
	if err != nil {
		return err
	}
	d, err := st.AddDeck(strings.Join(pos, " "), now)
	if err != nil {
		return err
	}
	if err := st.Save(); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Created deck %q (id %d)\n", d.Name, d.ID)
	return nil
}

func cmdDeckRename(e *env, args []string) error {
	pos, err := parse(e.flags("deck rename"), args, 2, 2)
	if err != nil {
		return err
	}
	st, _, err := e.open()
	if err != nil {
		return err
	}
	d, err := st.FindDeck(pos[0])
	if err != nil {
		return err
	}
	old := d.Name
	if err := st.RenameDeck(d, pos[1]); err != nil {
		return err
	}
	if err := st.Save(); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Renamed deck %q to %q\n", old, d.Name)
	return nil
}

func cmdDeckDelete(e *env, args []string) error {
	fs := e.flags("deck delete")
	yes := fs.Bool("yes", false, "")
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	st, _, err := e.open()
	if err != nil {
		return err
	}
	d, err := st.FindDeck(pos[0])
	if err != nil {
		return err
	}
	n := len(st.DeckCards(d.ID))
	if !*yes && !e.confirm(fmt.Sprintf("Delete deck %q and its %s? This can't be undone.", d.Name, plural(n, "card"))) {
		fmt.Fprintln(e.out, "Cancelled.")
		return nil
	}
	st.DeleteDeck(d)
	if err := st.Save(); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Deleted deck %q and %s\n", d.Name, plural(n, "card"))
	return nil
}

func cmdCardAdd(e *env, args []string) error {
	fs := e.flags("card add")
	tags := fs.String("tags", "", "")
	reverse := fs.Bool("reverse", false, "")
	pos, err := parse(fs, args, 3, 3)
	if err != nil {
		return err
	}
	st, now, err := e.open()
	if err != nil {
		return err
	}
	d, err := st.FindDeck(pos[0])
	if err != nil {
		return fmt.Errorf("%w (create it with: srs deck add %q)", err, pos[0])
	}
	c, err := st.AddCard(d, pos[1], pos[2], splitList(*tags), now)
	if err != nil {
		return err
	}
	ids := []int64{c.ID}
	if *reverse {
		r, err := st.AddCard(d, pos[2], pos[1], splitList(*tags), now)
		if err != nil {
			return err
		}
		ids = append(ids, r.ID)
	}
	if err := st.Save(); err != nil {
		return err
	}
	for _, id := range ids {
		fmt.Fprintf(e.out, "Added card %d to %q\n", id, d.Name)
	}
	return nil
}

func (e *env) printCards(st *store.Store, cards []*store.Card, now time.Time) error {
	if len(cards) == 0 {
		fmt.Fprintln(e.out, "No cards.")
		return nil
	}
	tw := tabwriter.NewWriter(e.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tDECK\tFRONT\tBACK\tTAGS\tDUE")
	for _, c := range cards {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n", c.ID, clip(st.Deck(c.DeckID).Name, 20),
			clip(c.Front, 30), clip(c.Back, 30), strings.Join(st.TagNames(c), ","), dueLabel(c, now))
	}
	return tw.Flush()
}

func dueLabel(c *store.Card, now time.Time) string {
	if c.IsNew() {
		return "new"
	}
	return dayLabel(c.Due, now)
}

// dayLabel describes t relative to now's day: today, tomorrow, or a date.
func dayLabel(t, now time.Time) string {
	date := func(t time.Time) time.Time { // calendar day, free of DST shifts
		y, m, d := t.In(now.Location()).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	days := int(date(t).Sub(date(now)).Hours() / 24)
	s := t.In(now.Location()).Format(time.DateOnly)
	switch {
	case days < 0:
		return s + " (overdue)"
	case days == 0:
		return "today"
	case days == 1:
		return "tomorrow"
	}
	return s
}

func cmdCardList(e *env, args []string) error {
	fs := e.flags("card list")
	deck, tag := fs.String("deck", "", ""), fs.String("tag", "", "")
	due := fs.Bool("due", false, "")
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
	cards := st.FilterCards(f)
	if *due {
		cards = st.ReviewQueue(f, now, 0).Due
	}
	return e.printCards(st, cards, now)
}

// openCard opens the collection and finds the card with the given id.
func (e *env) openCard(id string) (*store.Store, *store.Card, time.Time, error) {
	n, err := cardID(id)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	st, now, err := e.open()
	if err != nil {
		return nil, nil, now, err
	}
	c, err := st.Card(n)
	return st, c, now, err
}

func cmdCardShow(e *env, args []string) error {
	pos, err := parse(e.flags("card show"), args, 1, 1)
	if err != nil {
		return err
	}
	st, c, now, err := e.openCard(pos[0])
	if err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Card %d in %q\n\nFront: %s\nBack:  %s\n", c.ID, st.Deck(c.DeckID).Name, c.Front, c.Back)
	if tags := st.TagNames(c); len(tags) > 0 {
		fmt.Fprintf(e.out, "Tags:  %s\n", strings.Join(tags, ", "))
	}
	fmt.Fprintf(e.out, "\nDue: %s   Interval: %s   Ease: %.2f   Streak: %d   Lapses: %d\n",
		dueLabel(c, now), plural(c.Interval, "day"), c.Ease, c.Reps, c.Lapses)
	first := true
	for _, r := range st.History {
		if r.CardID != c.ID {
			continue
		}
		if first {
			fmt.Fprintln(e.out, "\nHistory:")
			first = false
		}
		took := ""
		if r.Duration > 0 {
			took = fmt.Sprintf("  (%.1fs)", float64(r.Duration)/1000)
		}
		fmt.Fprintf(e.out, "  %s  %-5s -> %s%s\n", r.Time.In(now.Location()).Format("2006-01-02 15:04"), r.Rating, intervalLabel(r.Interval), took)
	}
	return nil
}

func cmdCardEdit(e *env, args []string) error {
	fs := e.flags("card edit")
	front, back := fs.String("front", "", ""), fs.String("back", "", "")
	deck, tags := fs.String("deck", "", ""), fs.String("tags", "", "")
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	st, c, _, err := e.openCard(pos[0])
	if err != nil {
		return err
	}
	var edit store.CardEdit
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "front":
			edit.Front = front
		case "back":
			edit.Back = back
		case "tags":
			list := splitList(*tags)
			edit.Tags = &list
		}
	})
	if *deck != "" {
		if edit.Deck, err = st.FindDeck(*deck); err != nil {
			return err
		}
	}
	if edit == (store.CardEdit{}) {
		return fmt.Errorf("%w: nothing to change (use --front, --back, --deck or --tags)", errUsage)
	}
	if err := st.EditCard(c, edit); err != nil {
		return err
	}
	if err := st.Save(); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Updated card %d\n", c.ID)
	return nil
}

func cmdCardTag(e *env, args []string) error   { return retag(e, args, "card tag", true) }
func cmdCardUntag(e *env, args []string) error { return retag(e, args, "card untag", false) }

func retag(e *env, args []string, name string, add bool) error {
	pos, err := parse(e.flags(name), args, 2, -1)
	if err != nil {
		return err
	}
	st, c, _, err := e.openCard(pos[0])
	if err != nil {
		return err
	}
	tags := st.TagNames(c)
	for _, n := range pos[1:] {
		n = strings.TrimPrefix(n, "#")
		i := indexFold(tags, n)
		if add {
			if i < 0 {
				tags = append(tags, n)
			}
			continue
		}
		if i < 0 {
			return fmt.Errorf("card %d has no tag %q", c.ID, n)
		}
		tags = slices.Delete(tags, i, i+1)
	}
	if err := st.EditCard(c, store.CardEdit{Tags: &tags}); err != nil {
		return err
	}
	if err := st.Save(); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Card %d tags: %s\n", c.ID, strings.Join(st.TagNames(c), ", "))
	return nil
}

func indexFold(list []string, s string) int {
	for i, x := range list {
		if strings.EqualFold(x, s) {
			return i
		}
	}
	return -1
}

func cmdCardDelete(e *env, args []string) error {
	pos, err := parse(e.flags("card delete"), args, 1, 1)
	if err != nil {
		return err
	}
	st, c, _, err := e.openCard(pos[0])
	if err != nil {
		return err
	}
	st.DeleteCard(c)
	if err := st.Save(); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Deleted card %d\n", c.ID)
	return nil
}

func cmdTagList(e *env, args []string) error {
	if _, err := parse(e.flags("tag list"), args, 0, 0); err != nil {
		return err
	}
	st, _, err := e.open()
	if err != nil {
		return err
	}
	if len(st.Tags) == 0 {
		fmt.Fprintln(e.out, "No tags yet.")
		return nil
	}
	tw := tabwriter.NewWriter(e.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TAG\tCARDS")
	for _, t := range st.Tags {
		fmt.Fprintf(tw, "%s\t%d\n", t.Name, st.TagUsage(t))
	}
	return tw.Flush()
}

func cmdTagAdd(e *env, args []string) error {
	pos, err := parse(e.flags("tag add"), args, 1, 1)
	if err != nil {
		return err
	}
	st, _, err := e.open()
	if err != nil {
		return err
	}
	t, err := st.AddTag(pos[0])
	if err != nil {
		return err
	}
	if err := st.Save(); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Created tag %q\n", t.Name)
	return nil
}

func cmdTagRename(e *env, args []string) error {
	pos, err := parse(e.flags("tag rename"), args, 2, 2)
	if err != nil {
		return err
	}
	st, _, err := e.open()
	if err != nil {
		return err
	}
	t, err := st.FindTag(pos[0])
	if err != nil {
		return err
	}
	old := t.Name
	if err := st.RenameTag(t, pos[1]); err != nil {
		return err
	}
	if err := st.Save(); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Renamed tag %q to %q on %s\n", old, t.Name, plural(st.TagUsage(t), "card"))
	return nil
}

func cmdTagDelete(e *env, args []string) error {
	pos, err := parse(e.flags("tag delete"), args, 1, 1)
	if err != nil {
		return err
	}
	st, _, err := e.open()
	if err != nil {
		return err
	}
	t, err := st.FindTag(pos[0])
	if err != nil {
		return err
	}
	n := st.DeleteTag(t)
	if err := st.Save(); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Deleted tag %q (removed from %s)\n", t.Name, plural(n, "card"))
	return nil
}

func cmdSearch(e *env, args []string) error {
	fs := e.flags("search")
	deck, tag := fs.String("deck", "", ""), fs.String("tag", "", "")
	pos, err := parse(fs, args, 1, -1)
	if err != nil {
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
	return e.printCards(st, st.Search(strings.Join(pos, " "), f), now)
}

func cmdStats(e *env, args []string) error {
	fs := e.flags("stats")
	days := fs.Int("days", 7, "")
	if _, err := parse(fs, args, 0, 0); err != nil {
		return err
	}
	if *days < 0 || *days > 365 {
		return fmt.Errorf("%w: --days must be 0-365", errUsage)
	}
	st, now, err := e.open()
	if err != nil {
		return err
	}
	d := st.Stats(now, *days)
	w := e.out
	fmt.Fprintf(w, "Dashboard for %s\n\n", now.Format("Mon 2 Jan 2006"))
	streak := plural(d.Streak, "day")
	if d.Streak > 0 && !d.ReviewedNow {
		streak += " (review today to keep it)"
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "Total cards\t%d\t(%d new)\n", d.TotalCards, d.NewCards)
	fmt.Fprintf(tw, "Due today\t%d\t\n", d.DueToday)
	fmt.Fprintf(tw, "Reviewed today\t%d\t(%s)\n", d.ReviewedToday, plural(d.ReviewsToday, "review"))
	fmt.Fprintf(tw, "Streak\t%s\t\n", streak)
	fmt.Fprintf(tw, "Learned\t%d\t(interval >= %d days)\n", d.Learned, store.LearnedInterval)
	fmt.Fprintf(tw, "Retention\t%s\t(%s)\n", percent(d.Retention), plural(d.TotalReviews, "review"))
	tw.Flush()

	if len(d.Upcoming) > 0 {
		peak := 1
		for _, u := range d.Upcoming {
			peak = max(peak, u.Cards)
		}
		fmt.Fprintln(w, "\nComing up")
		for _, u := range d.Upcoming {
			bar := strings.Repeat("#", (u.Cards*30+peak-1)/peak)
			fmt.Fprintf(w, "  %s  %4d  %s\n", u.Day.Format("Mon 02 Jan"), u.Cards, bar)
		}
	}
	if len(d.Decks) > 0 {
		fmt.Fprintln(w)
		tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "DECK\tCARDS\tLEARNED\tREVIEWS\tRETENTION")
		for _, s := range d.Decks {
			fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\n", s.Deck.Name, s.Cards, s.Learned, s.Reviews, percent(s.Retention))
		}
		tw.Flush()
	}
	return nil
}

func percent(f float64) string {
	if f < 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", f*100)
}

func cmdImport(e *env, args []string) error {
	fs := e.flags("import")
	deck := fs.String("deck", "Default", "")
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	st, now, err := e.open()
	if err != nil {
		return err
	}
	var res store.ImportResult
	if pos[0] == "-" {
		res, err = st.ImportCSV(e.in, *deck, now)
	} else {
		f, ferr := os.Open(pos[0])
		if ferr != nil {
			return ferr
		}
		defer f.Close()
		if strings.EqualFold(filepath.Ext(pos[0]), ".json") {
			res, err = st.ImportJSON(f, now)
		} else {
			res, err = st.ImportCSV(f, *deck, now)
		}
	}
	if err != nil {
		return fmt.Errorf("%s: %w", pos[0], err)
	}
	if err := st.Save(); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Imported: %s\n", res)
	return nil
}

func cmdExport(e *env, args []string) error {
	fs := e.flags("export")
	deck := fs.String("deck", "", "")
	format := fs.String("format", "", "")
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	path := pos[0]
	if *format == "" {
		*format = "json"
		if strings.EqualFold(filepath.Ext(path), ".csv") {
			*format = "csv"
		}
	}
	if *format != "json" && *format != "csv" {
		return fmt.Errorf("%w: --format must be json or csv", errUsage)
	}
	st, _, err := e.open()
	if err != nil {
		return err
	}
	f, err := filter(st, *deck, "")
	if err != nil {
		return err
	}

	write := func(w io.Writer) error {
		if *format == "csv" {
			return st.ExportCSV(w, f)
		}
		return st.ExportJSON(w, f.DeckID)
	}
	if path == "-" {
		return write(e.out)
	}
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := errors.Join(write(out), out.Close()); err != nil {
		return err
	}
	fmt.Fprintf(e.out, "Exported %s to %s\n", plural(len(st.FilterCards(f)), "card"), path)
	return nil
}
