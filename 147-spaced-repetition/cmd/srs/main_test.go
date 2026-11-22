package main

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type harness struct {
	t    *testing.T
	data string
	env  map[string]string
}

func newHarness(t *testing.T) *harness {
	return &harness{t: t, data: filepath.Join(t.TempDir(), "c.json"), env: map[string]string{}}
}

// runCode runs one srs command with the given stdin and returns its output.
// It fails the test unless the exit code is want.
func (h *harness) runCode(want int, stdin string, args ...string) string {
	h.t.Helper()
	var out, errOut bytes.Buffer
	e := &env{
		in:     bufio.NewReader(strings.NewReader(stdin)),
		out:    &out,
		errOut: &errOut,
		getenv: func(k string) string { return h.env[k] },
		clock:  func() time.Time { return time.Date(2026, 11, 22, 10, 0, 0, 0, time.Local) },
	}
	if code := e.run(append([]string{"--data", h.data}, args...)); code != want {
		h.t.Fatalf("srs %s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), code, want, out.String(), errOut.String())
	}
	return out.String() + errOut.String()
}

func (h *harness) run(stdin string, args ...string) string {
	h.t.Helper()
	return h.runCode(0, stdin, args...)
}

func contains(t *testing.T, out string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(out, s) {
			t.Fatalf("output lacks %q:\n%s", s, out)
		}
	}
}

func TestDecksAndCards(t *testing.T) {
	h := newHarness(t)
	h.run("", "deck", "add", "Spanish", "Vocabulary")
	h.run("", "deck", "add", "Capitals")
	h.run("", "card", "add", "spanish vocabulary", "to eat", "comer", "--tags", "verbs", "--reverse")
	h.run("", "card", "add", "Capitals", "France", "Paris")
	contains(t, h.runCode(1, "", "card", "add", "Nope", "a", "b"), "srs deck add")
	h.runCode(2, "", "card", "add", "Capitals", "only-front")

	out := h.run("", "card", "list")
	contains(t, out, "to eat", "comer", "France", "verbs", "new")
	contains(t, h.run("", "card", "show", "2"), "Front: comer", "Back:  to eat")

	h.run("", "card", "edit", "3", "--back", "Paris (city)", "--tags", "europe,exam")
	h.run("", "card", "tag", "3", "difficult")
	h.run("", "card", "untag", "3", "europe")
	contains(t, h.run("", "card", "show", "3"), "Paris (city)", "Tags:  exam, difficult")

	// Deleting a deck asks first and says how many cards go with it.
	out = h.run("n\n", "deck", "delete", "Spanish Vocabulary")
	contains(t, out, `Delete deck "Spanish Vocabulary" and its 2 cards?`, "Cancelled")
	out = h.run("y\n", "deck", "delete", "spanish vocabulary")
	contains(t, out, "Deleted deck")
	out = h.run("", "card", "list")
	if strings.Contains(out, "comer") || !strings.Contains(out, "France") {
		t.Fatalf("after deck delete:\n%s", out)
	}
	h.run("", "card", "delete", "3")
	contains(t, h.run("", "card", "list"), "No cards.")
	h.runCode(1, "", "card", "show", "3")
}

func TestReviewSession(t *testing.T) {
	h := newHarness(t)
	h.run("", "deck", "add", "D")
	h.run("", "card", "add", "D", "q1", "a1")
	h.run("", "card", "add", "D", "q2", "a2", "--tags", "hard")

	// q1: Good. q2: Again, then (shown again at the end) Easy after one bad answer.
	out := h.run("\n3\n\nagain\n\nzzz\n4\n", "review")
	contains(t, out, "0 cards due, 2 new cards", "Q: q1", "A: a1", "3 Good (1d)", "4 Easy (4d)",
		"Please answer 1-4", "Session complete: 3 answers given (1 Again, 1 Good, 1 Easy)")
	if n := strings.Count(out, "Q: q2"); n != 2 {
		t.Fatalf("q2 shown %d times, want 2 (Again re-queues it)", n)
	}
	contains(t, h.run("", "review"), "Nothing to review today. Next card is due tomorrow.")
	contains(t, h.run("", "review", "--today", "2026-11-23"), "1 card due", "Q: q1")

	// Both cards are due on 1 Dec; the tag filter keeps only q2.
	out = h.run("q\n", "review", "--today", "2026-12-01", "--tag", "hard")
	contains(t, out, "1 card due", "Q: q2", "Stopped with 1 card left: 0 answers given")
	if strings.Contains(out, "q1") {
		t.Fatalf("tag filter let q1 through:\n%s", out)
	}

	// Quitting keeps what was answered.
	out = h.run("\n3\nq\n", "review", "--today", "2026-12-01", "--deck", "D")
	contains(t, out, "2 cards due", "[2 left]", "Stopped with 1 card left: 1 answer given")
	contains(t, h.run("", "review", "--today", "2026-12-01"), "1 card due", "Q: q2")
	contains(t, h.run("", "card", "show", "2"), "History:", "Again", "Easy")
}

// The Step 5 walkthrough: review on day 1 and day 2, skip day 3.
func TestStreakWithTodayOverride(t *testing.T) {
	h := newHarness(t)
	h.run("", "deck", "add", "D")
	for _, f := range []string{"a", "b", "c"} {
		h.run("", "card", "add", "D", f, "x")
	}
	h.env["SRS_TODAY"] = "2026-11-01"
	h.run("\n3\n\n3\n\n1\n\n3\n", "review")
	contains(t, h.run("", "stats"), "Total cards     3", "Reviewed today  3      (4 reviews)", "Streak          1 day ", "Retention       75%")

	h.env["SRS_TODAY"] = "2026-11-02"
	contains(t, h.run("", "stats"), "Due today       3", "1 day (review today to keep it)")
	h.run("\n3\n\n3\n\n3\n", "review")
	contains(t, h.run("", "stats"), "Streak          2 days", "Due today       0")

	contains(t, h.run("", "stats", "--today", "2026-11-03"), "2 days (review today to keep it)")
	contains(t, h.run("", "stats", "--today", "2026-11-04"), "Streak          0 days")
	// The --today flag wins over the environment.
	contains(t, h.run("", "--today", "2026-11-02", "stats"), "Streak          2 days")
	h.runCode(1, "", "stats", "--today", "tomorrow")
}

func TestSearchAndTags(t *testing.T) {
	h := newHarness(t)
	h.run("", "deck", "add", "D")
	h.run("", "card", "add", "D", "to eat", "comer", "--tags", "verbs")
	h.run("", "card", "add", "D", "house", "casa")
	out := h.run("", "search", "eat")
	if !strings.Contains(out, "to eat") || strings.Contains(out, "house") {
		t.Fatalf("search:\n%s", out)
	}
	h.run("", "tag", "add", "difficult")
	contains(t, h.run("", "tag", "rename", "verbs", "verbos"), `"verbs" to "verbos" on 1 card`)
	contains(t, h.run("", "search", "#verbos"), "to eat")
	contains(t, h.run("", "tag", "list"), "difficult", "verbos")
	contains(t, h.run("", "tag", "delete", "verbos"), "removed from 1 card")
}

func TestImportExportRestore(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "in.csv")
	os.WriteFile(csvPath, []byte("front,back,deck,tags\nto eat,comer,Spanish,verbs\nFrance,Paris,Capitals,\nhola,hello,,\n"), 0o644)
	contains(t, h.run("", "import", csvPath, "--deck", "Misc"), "3 cards added", "3 decks and 1 tags created")
	h.run("\n3\n\n1\n\n3\n\n3\n", "review")

	snap := filepath.Join(dir, "all.json")
	h.run("", "export", snap)
	before := h.run("", "stats")
	for _, d := range []string{"Spanish", "Capitals", "Misc"} {
		h.run("", "deck", "delete", d, "--yes")
	}
	h.run("", "tag", "delete", "verbs")
	contains(t, h.run("", "stats"), "Total cards     0")

	contains(t, h.run("", "import", snap), "3 cards added", "4 reviews restored")
	if after := h.run("", "stats"); after != before {
		t.Fatalf("stats differ after restore:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	contains(t, h.run("", "search", "#verbs"), "to eat")

	out := h.run("", "export", "-", "--deck", "Spanish", "--format", "csv")
	contains(t, out, "front,back,deck,tags,interval", "to eat,comer,Spanish,verbs,")
	if strings.Contains(out, "Paris") {
		t.Fatalf("deck export leaked other decks:\n%s", out)
	}
}

func TestUsageErrors(t *testing.T) {
	h := newHarness(t)
	contains(t, h.run("", "help"), "spaced repetition")
	h.runCode(2, "", "bogus")
	h.runCode(2, "", "deck")
	h.runCode(2, "", "deck", "frobnicate")
	h.runCode(2, "", "card", "show", "abc")
	h.runCode(2, "", "stats", "--bogus")
	h.runCode(2, "", "export", "x.txt", "--format", "xml")
}

func TestDashArguments(t *testing.T) {
	h := newHarness(t)
	h.run("", "deck", "add", "D")
	h.run("", "card", "add", "D", "-ar verbs", "-1")
	contains(t, h.run("", "card", "list"), "-ar verbs", "-1")
	h.runCode(2, "", "card", "list", "--dekc", "D")
}
