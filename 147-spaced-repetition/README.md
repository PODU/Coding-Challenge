# Spaced Repetition — Coding Challenge #147

A command-line flashcard trainer that schedules reviews with the SM-2
algorithm. It supports decks, cards, tags, search, a daily review session,
statistics, and CSV/JSON import and export.

Source: https://codingchallenges.substack.com/p/coding-challenge-147-spaced-repetition

## Build, run & test

```sh
go build -o srs ./cmd/srs          # srs.exe on Windows
go vet ./...
go test ./...                      # SM-2, store rules, and in-process CLI runs of each step
```

Requires Go 1.24+. It has no dependencies outside the standard library.

```sh
srs deck add Spanish
srs card add Spanish "to eat" "comer" --tags verbs,exam-prep --reverse
srs import words.csv               # front,back[,deck[,tags]]
srs review                         # today's queue, one card at a time
srs stats
```

Run `srs help` for every command.

## Global options

| Option          | Env var     | Meaning |
|-----------------|-------------|---------|
| `--data FILE`   | `SRS_DATA`  | Collection file. Default: `<user config dir>/srs/collection.json` |
| `--today DATE`  | `SRS_TODAY` | Pretend today is `YYYY-MM-DD`. The time of day is kept, so the 10-minute relearn delay still works. |

Options can go before or after the command. The flag wins over the
environment variable. Card text that starts with `-` works as long as it
isn't a known flag, so `srs card add D "-ar verbs" ...` is fine. Text that
starts with `--` needs a `--` before it.

## Features by step

1. **Cards and decks.** `deck add/rename/delete/list` and
   `card add/edit/delete/list/show`. A deck can be named by name
   (case-insensitive) or by id. `deck delete` asks
   `Delete deck "X" and its N cards? [y/N]` and removes the cards and their
   history with the deck. `--yes` skips the prompt. Everything is saved to
   one JSON file after each change. The save writes a temp file and renames
   it, so a crash can't leave a half-written collection.
2. **SM-2.** Each card stores `interval` (days), `ease`, `reps` (successes in
   a row), `lapses`, `due` and `last_review`. New cards start at ease 2.5.
   See [Scheduling](#scheduling).
3. **Daily review.** `review` queues reviewed cards due by the end of today,
   oldest first, then up to `--new N` new cards per day (default 20). New
   cards already started today count towards N. Each card shows its front
   first. Press Enter to see the back, then rate it `1`–`4` (or
   `again/hard/good/easy`). Every button shows the interval it would give.
   A card rated Again comes back at the end of the session. Progress is
   saved after every answer, so `q` or Ctrl+D loses nothing. The session ends
   with a summary and the next due date.
4. **Tags and search.** Tags are records of their own (`tag add/rename/delete/list`).
   Cards point to tags by id, so renaming a tag updates every card, and
   deleting a tag removes it from every card. Use `--tags a,b` or `card tag`
   and `card untag` to put tags on cards. A tag is created the first time a
   card uses it. `search WORD` matches front, back or tag names. `search #tag`
   finds an exact tag. `review`, `search` and `card list` accept
   `--deck` and `--tag`.
5. **History and statistics.** Each answer records the time, rating, time
   taken and resulting interval (`card show ID` lists them). `stats` shows
   total and new cards, cards due today, cards and reviews done today, the
   streak, learned cards (interval ≥ 21 days), overall retention and a
   due-forecast bar chart (`--days N`, default 7). It also shows cards,
   learned cards, reviews and retention per deck. Retention is the share of
   reviews not rated Again, so 3 Again in 20 reviews gives 85%.
6. **Import and export.** `import FILE.csv` adds cards. The columns are
   matched by name when the first row is a header that has a `front` column.
   Otherwise they are read in order as front, back, deck, tags. Tags are
   separated by `;`. Rows with no deck go to `--deck` (default `Default`).
   Missing decks and tags are created. `export FILE.json` writes a full
   snapshot of decks, tags, cards with their schedule, and review history.
   `import FILE.json` restores it. `export FILE.csv` writes the cards with
   their schedule columns, which import can read back, but no history. Both
   formats accept `--deck` to export one deck. `-` means stdout.

Going further: `card add --reverse` also creates the back→front card.

## Scheduling

The four buttons map to SM-2 grades q = 2, 3, 4 and 5. The ease factor uses
the SM-2 formula `EF' = EF + 0.1 − (5−q)(0.08 + (5−q)·0.02)`, with a floor of 1.3.

| Rating | Ease change | First review | Second review | After that (prev interval *I*) |
|--------|-------------|--------------|---------------|--------------------------------|
| Again  | −0.32       | relearn in 10 min, streak reset | same | same |
| Hard   | −0.14       | 1 day        | max(*I*+1, 1.2·*I*) | max(*I*+1, 1.2·*I*) |
| Good   | 0           | 1 day        | 6 days        | *I*·EF (SM-2) |
| Easy   | +0.10       | 4 days       | 1.3 × Good    | 1.3 × Good |

Good matches SM-2 exactly. Plain SM-2 gives every passing grade the same
interval, so Hard and Easy stretch it down or up. That way each button gives
a different interval, and a passed card's interval always grows. Intervals
are capped at 100 years. Day intervals fall due at local midnight, so a card
is due for the whole day.

The ease formula can fall into "ease hell": nine Hards take a card to the
floor. Real apps fight this with FSRS or ease recovery. This one keeps
plain SM-2.

## Testing across days

```sh
export SRS_DATA=/tmp/test.json
SRS_TODAY=2026-11-01 srs review     # day 1
SRS_TODAY=2026-11-02 srs review     # day 2
SRS_TODAY=2026-11-03 srs stats      # streak 2 (review today to keep it)
SRS_TODAY=2026-11-04 srs stats      # streak 0: day 3 was skipped
```

The streak counts back from today. If you haven't reviewed yet today, it
counts back from yesterday instead, because the day isn't over. The
`TestStreakWithTodayOverride` test runs this script.

## Layout

```
cmd/srs/            CLI: argument parsing, commands, the interactive review loop
internal/sm2/       the scheduling algorithm (pure functions)
internal/store/     data model, JSON persistence, queue/search/stats, CSV/JSON import/export
```

## Notes and limits

- The whole collection is one JSON file that is rewritten on every change.
  That is fine for thousands of cards. There is no locking, so don't run two
  sessions against the same file at once.
- A JSON import merges into the current collection. Decks and tags are
  matched by name. A card that already exists, meaning the same deck, front
  and back, is skipped along with its history, so importing a file twice
  is harmless.
- Deleting a card or deck also deletes its review history, so stats only
  ever describe cards that still exist.
