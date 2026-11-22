// Command srs is a spaced repetition flashcard trainer using SM-2.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"srs/internal/store"
)

const usage = `srs - spaced repetition flashcards (SM-2)

Usage: srs [--data FILE] [--today YYYY-MM-DD] <command> [args]

Decks
  deck list
  deck add NAME
  deck rename DECK NEW-NAME
  deck delete DECK [--yes]            deletes the deck and all its cards

Cards
  card add DECK FRONT BACK [--tags a,b] [--reverse]
  card list [--deck DECK] [--tag TAG] [--due]
  card show ID                        details and review history
  card edit ID [--front T] [--back T] [--deck DECK] [--tags a,b]
  card tag ID TAG...  /  card untag ID TAG...
  card delete ID

Tags
  tag list
  tag add NAME
  tag rename NAME NEW-NAME            updates every card with the tag
  tag delete NAME                     removes it from every card

Studying
  review [--deck DECK] [--tag TAG] [--new N]   due cards plus N new (default 20)
  search QUERY [--deck DECK] [--tag TAG]      front, back or tag; #tag = exact tag
  stats [--days N]                            dashboard and per-deck statistics

Import / export
  import FILE [--deck DECK]           .json snapshot, or CSV (front,back[,deck[,tags]])
  export FILE [--deck DECK] [--format json|csv]   FILE "-" = stdout

Global options (also as environment variables)
  --data FILE        collection file (SRS_DATA; default <config dir>/srs/collection.json)
  --today DATE       pretend today is DATE, for testing schedules (SRS_TODAY)
`

func main() {
	e := &env{
		in:     bufio.NewReader(os.Stdin),
		out:    os.Stdout,
		errOut: os.Stderr,
		getenv: os.Getenv,
		clock:  time.Now,
	}
	os.Exit(e.run(os.Args[1:]))
}

// env is everything a command touches, so tests can run commands in-process.
type env struct {
	in          *bufio.Reader
	out, errOut io.Writer
	getenv      func(string) string
	clock       func() time.Time

	dataPath string
	today    string
}

var errUsage = errors.New("usage")

func (e *env) run(args []string) int {
	// Global options may come before the command; commands accept them too.
	for len(args) >= 2 && (isFlag(args[0], "data") || isFlag(args[0], "today")) {
		if isFlag(args[0], "data") {
			e.dataPath = args[1]
		} else {
			e.today = args[1]
		}
		args = args[2:]
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(e.out, usage)
		return 0
	}
	cmd, rest := args[0], args[1:]
	if group, ok := groups[cmd]; ok {
		if len(rest) == 0 {
			fmt.Fprintf(e.errOut, "srs %s: missing subcommand\n", cmd)
			return 2
		}
		fn, ok := group[rest[0]]
		if !ok {
			fmt.Fprintf(e.errOut, "srs %s: unknown subcommand %q\n", cmd, rest[0])
			return 2
		}
		cmd, rest = cmd+" "+rest[0], rest[1:]
		return e.report(cmd, fn(e, rest))
	}
	if fn, ok := commands[cmd]; ok {
		return e.report(cmd, fn(e, rest))
	}
	fmt.Fprintf(e.errOut, "srs: unknown command %q (try srs help)\n", cmd)
	return 2
}

func (e *env) report(cmd string, err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprintf(e.errOut, "srs %s: %v\nRun srs help for usage.\n", cmd, err)
		return 2
	default:
		fmt.Fprintf(e.errOut, "srs %s: %v\n", cmd, err)
		return 1
	}
}

func isFlag(arg, name string) bool { return arg == "-"+name || arg == "--"+name }

type command func(*env, []string) error

var commands = map[string]command{
	"review": cmdReview,
	"search": cmdSearch,
	"stats":  cmdStats,
	"import": cmdImport,
	"export": cmdExport,
}

// groups are the commands that take a subcommand, like "deck add".
var groups = map[string]map[string]command{
	"deck": {
		"list":   cmdDeckList,
		"add":    cmdDeckAdd,
		"rename": cmdDeckRename,
		"delete": cmdDeckDelete,
	},
	"card": {
		"add":    cmdCardAdd,
		"list":   cmdCardList,
		"show":   cmdCardShow,
		"edit":   cmdCardEdit,
		"tag":    cmdCardTag,
		"untag":  cmdCardUntag,
		"delete": cmdCardDelete,
	},
	"tag": {
		"list":   cmdTagList,
		"add":    cmdTagAdd,
		"rename": cmdTagRename,
		"delete": cmdTagDelete,
	},
}

// flags returns a FlagSet with the global options registered.
func (e *env) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&e.dataPath, "data", e.dataPath, "")
	fs.StringVar(&e.today, "today", e.today, "")
	return fs
}

// parse lets flags appear anywhere among the arguments (the flag package
// stops at the first positional one) and checks there are between lo and
// hi positional arguments (hi < 0: no limit).
func parse(fs *flag.FlagSet, args []string, lo, hi int) ([]string, error) {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			pos = append(pos, a)
			continue
		}
		// A single-dash argument that isn't a known flag is text, so a
		// card like "-ar verbs" or "-1" works without needing "--".
		name, _, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		f := fs.Lookup(name)
		if f == nil && !strings.HasPrefix(a, "--") {
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		if f != nil && !hasValue && !isBool(f) && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	if err := fs.Parse(flags); err != nil {
		return nil, fmt.Errorf("%w: %v", errUsage, err)
	}
	if len(pos) < lo || (hi >= 0 && len(pos) > hi) {
		return nil, fmt.Errorf("%w: wrong number of arguments", errUsage)
	}
	return pos, nil
}

func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// now is the current time. With --today (or SRS_TODAY) the date is replaced
// but the time of day kept, so minute-level delays still behave.
func (e *env) now() (time.Time, error) {
	t := e.clock()
	day := e.today
	if day == "" {
		day = e.getenv("SRS_TODAY")
	}
	if day == "" {
		return t, nil
	}
	d, err := time.ParseInLocation(time.DateOnly, day, t.Location())
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid --today %q (want YYYY-MM-DD)", day)
	}
	h, m, s := t.Clock()
	return time.Date(d.Year(), d.Month(), d.Day(), h, m, s, t.Nanosecond(), t.Location()), nil
}

func (e *env) open() (*store.Store, time.Time, error) {
	now, err := e.now()
	if err != nil {
		return nil, now, err
	}
	path := e.dataPath
	if path == "" {
		path = e.getenv("SRS_DATA")
	}
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil, now, fmt.Errorf("no --data given and %v", err)
		}
		path = filepath.Join(dir, "srs", "collection.json")
	}
	st, err := store.Open(path)
	return st, now, err
}

// filter builds a Filter from --deck / --tag values.
func filter(st *store.Store, deck, tag string) (store.Filter, error) {
	var f store.Filter
	if deck != "" {
		d, err := st.FindDeck(deck)
		if err != nil {
			return f, err
		}
		f.DeckID = d.ID
	}
	if tag != "" {
		t, err := st.FindTag(tag)
		if err != nil {
			return f, err
		}
		f.TagID = t.ID
	}
	return f, nil
}

func cardID(s string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(s, "#"), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: card id %q is not a number", errUsage, s)
	}
	return id, nil
}

func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
}

// readLine reads one line of input; ok is false at end of input.
func (e *env) readLine() (string, bool) {
	line, err := e.in.ReadString('\n')
	if err != nil && line == "" {
		return "", false
	}
	return strings.TrimSpace(line), true
}

func (e *env) confirm(prompt string) bool {
	fmt.Fprint(e.out, prompt+" [y/N] ")
	line, _ := e.readLine()
	line = strings.ToLower(line)
	return line == "y" || line == "yes"
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// clip shortens s to n runes for table output, flattening newlines.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
