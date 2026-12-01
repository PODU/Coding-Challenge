# Developer Signal — Coding Challenge #148

A curated developer news feed. Scheduled [Trigger.dev](https://trigger.dev)
tasks collect Hacker News stories, GitHub releases and engineering-blog
RSS/Atom feeds into one SQLite table without duplicates. Items about the same
event are grouped into a story, Claude summarises each story, and a daily
digest ranks stories for each user by the topics they follow.

Source: https://codingchallenges.substack.com/p/coding-challenge-148-developer-signal

## Layout

```
src/lib/        plain TypeScript, no Trigger.dev imports (unit-tested)
  db.ts         SQLite schema + queries (node:sqlite, WAL)
  url.ts        URL canonicalisation
  sources.ts    HN, GitHub releases and RSS/Atom fetchers/parsers
  http.ts       fetch wrapper: retryable (network/429/5xx) vs permanent errors
  cluster.ts    normalisation, similarity score, story assignment
  enrich.ts     Claude structured-output enrichment
  rank.ts       relevance / recency / diversity ranking and digests
  pipeline.ts   collectors and per-item steps, written against a Dispatcher
src/trigger/    the Trigger.dev tasks (thin wrappers over src/lib)
src/cli.ts      `signal` CLI: view items/stories/digests, run stages locally
scripts/flaky-server.ts   fake HN API that fails N times, for Steps 4-5
test/           node:test suite (local HTTP server, in-memory DB)
```

`pipeline.ts` hands fan-out to a `Dispatcher`. Inside Trigger.dev it
batch-triggers child runs with idempotency keys and tags. In the CLI it calls
the next step directly. So the same code runs both ways, and you can try the
whole pipeline without a Trigger.dev account.

## Setup

Requires Node 22.13+ (for the built-in `node:sqlite`).

```sh
npm install
cp .env.example .env          # set SIGNAL_DB (absolute path), ANTHROPIC_API_KEY
npm test                      # 20 tests
npm run typecheck
```

Without Trigger.dev:

```sh
npm run signal -- run all             # collect + normalise + group (add --enrich for Claude)
npm run signal -- items --limit 10
npm run signal -- stories
npm run signal -- story 42            # or a URL, or text from the title
npm run signal -- help
```

With Trigger.dev:

1. Create a project at cloud.trigger.dev, then `npx trigger.dev@latest login`.
2. Put the project ref in `trigger.config.ts`, or export `TRIGGER_PROJECT_REF`.
3. `npm run dev` (= `trigger dev`). Tasks run locally against the same
   SQLite file the CLI reads. Trigger them from the dashboard's Test page.

SQLite works for `trigger dev`. A deployed worker's disk is temporary, so
for `trigger deploy` you would move `db.ts` to Postgres.

## Tasks

| Task | Kind | Queue (limit) | What it does |
|---|---|---|---|
| `collect-hn` | schedule `0 * * * *` | `hn-api` (5) | Gets the newest `HN_LIMIT` ids, keeps the unseen ones, fans out `hn-item` |
| `hn-item` | child | `hn-api` (5) | Fetches one HN item, stores it, triggers `normalize-item` |
| `collect-github` | schedule `15 */2 * * *` | `github-api` (2) | Releases for `GITHUB_REPOS`, sending `If-None-Match` with the stored ETag |
| `collect-rss` | schedule `30 */3 * * *` | `rss-feeds` (2) | Polls `RSS_FEEDS`. A 404 or malformed feed is logged and skipped |
| `normalize-item` | child | `normalize` (10) | Extracts title features, assigns a story, triggers enrichment if membership changed |
| `enrich-story` | child | `llm-api` (3) | Claude summary for a story, once per membership version |
| `daily-digest` | schedule `0 7 * * *` | — | One `build-digest` per user (idempotent per user per day) |
| `build-digest` | child | — | Ranks stories for a user and stores the top `DIGEST_SIZE` |

## How each step is met

**1. HN on a schedule.** The `items` table has source, external id, URL,
canonical URL, title, published and fetched dates. `UNIQUE(source,
external_id)` plus `ON CONFLICT DO NOTHING` means a second run never
duplicates a row. `signal items` and `signal count` show what's stored.

**2. Three independent collectors.** They are separate scheduled tasks with
separate queues, so one source failing can't touch another. Within GitHub, a
404 repo is skipped and the rest are still collected. A 5xx repo is retried
after the good repos are saved. Within RSS, every feed sits in its own
try/catch, and the run report shows `skipped: ... HTTP 404` for a bad feed.

**3. Idempotent writes.** `canonicalizeUrl` lower-cases the host, drops
`www.`, the fragment and a trailing `/`, sorts the query string, and removes
`utm_*`, `ref`, `fbclid`, `gclid` and similar params. A second unique index
on `(source, canonical_url)` stops `?utm_source=test` copies. Every child
trigger uses `idempotencyKeys.create([source, externalId], { scope:
"global" })`, so replaying a collector reuses the existing child runs instead
of creating new ones. To check by hand:
`signal count`, replay the run, `signal count` again. Then
`signal add --source rss --title x --url "<stored url>?utm_source=test"`
prints `duplicate`.

**4. Retries.** Collectors use exponential backoff: 5 attempts, factor 2,
starting at 2s, with jitter. `http.ts` marks network errors, 408, 429 and 5xx
as retryable. A 404 or 401 becomes `AbortTaskRunError`, so it fails at once
instead of retrying something that can't succeed. To try it:

```sh
npm run flaky-server -- --fail 3 --status 429   # or --status 500
# .env: HN_API_BASE=http://localhost:4010   (restart `trigger dev`)
```

Trigger `collect-hn`. Attempts 1-3 fail with growing gaps, attempt 4
succeeds. Remove `HN_API_BASE` to go back to the real API.

**5. Fan-out with concurrency control.** Per-item work runs in child tasks.
Every task that calls the HN API (`collect-hn` and every `hn-item`) shares the
`hn-api` queue (limit 5), so all of them together never make more than 5
concurrent requests. Children are started with `batchTrigger`, not
`triggerAndWait`. Waiting would hold a slot in the same queue the children
need, and could deadlock it. For a 50+ item burst:
`npm run flaky-server -- --fail 0 --items 80` with `HN_LIMIT=100`, then
watch the `hn-api` queue in the dashboard. At most 5 run at once.

**6. Grouping.** Each item's features are its title keywords (lower-cased,
light stemming, `Next.js` folded to `nextjs`), the versions it mentions
(reduced to major.minor), and project names (from GitHub repo URLs or
release metadata). The similarity score, in [0, 1], is:

```
  0.60 × keyword Jaccard, words weighted by IDF over the candidate window
+ 0.25 if one item names the other's GitHub project
+ 0.15 if both name the same major.minor version (and share a project or most keywords)
× 0.3  if both name versions but none agree      (Next.js 15.2 vs 15.3)
× 0.7  if published more than 7 days apart
= 1    for an identical canonical URL
```

An item is compared with every grouped item published within 14 days. It
joins the best story if the score is at least `CLUSTER_THRESHOLD` (0.55).
Otherwise it starts a new story. Two releases of the same repo with
different tags are never merged. The IDF weighting stops a blog's brand name
(every Vercel post says "Vercel") from linking unrelated posts. Each item
stores its best score as `confidence`. `signal story <id|url|text>` lists
every linked item with its source, link and confidence. The tests check that
a GitHub release, its blog post and an HN post end up in one story, and that
four titles sharing words like "builds" or "replication" stay apart.

**7. LLM enrichment.** `enrich-story` calls `claude-opus-5-5` through
`client.beta.messages.parse` with a Zod schema (`headline`, `summary`,
`why_it_matters`, `cited_item_ids`, `uncertain`, `uncertain_reason`) and
effort `low`. The prompt allows citing only the ids supplied, and asks the
model to set `uncertain` rather than guess. The code checks this too: any
cited id that wasn't supplied is dropped, and the story is marked
uncertain. Server-side refusal fallback (`fallbacks: "default"`) is on.
Membership is a hash of the sorted item ids. Enrichment runs only when that
hash differs from `enriched_version`, and the trigger's idempotency key is
`[story, id, version]`. Triggering it again for an unchanged story returns
`skipped: already enriched for membership <hash>`. Pass `{ "force": true }`
to override. Automatic enrichment starts at `ENRICH_MIN_ITEMS` (2) items, so
singleton stories don't each cost an LLM call. A manual trigger works for
any story.

**8. Ranked digest.** `score = 0.5·relevance + 0.3·recency + 0.2·source_diversity`,
with each component in [0, 1]:
- relevance: the best match across the user's topics. The whole phrase
  present scores 1. Otherwise the share of the topic's words present × 0.6.
- recency: `0.5^(hours since newest item / 24)`.
- diversity: distinct sources in the story ÷ 3.

```sh
npm run signal -- user add alice
npm run signal -- follow alice TypeScript PostgreSQL "distributed systems"
npm run signal -- digest alice --build
```

Each line shows the score and its three parts. The test seeds 5 on-topic
items and 15 newer off-topic ones, and checks that the on-topic five come
first.

**9. Findable failures.** Runs are tagged `source:<hn|github|rss>`,
`item:<id>`, `hn:<id>`, `story:<id>`, `stage:enrich` or `user:<id>`. To
practise: set `LLM_MODEL=claude-nope` and restart `trigger dev`. The 404 from
the API becomes `AbortTaskRunError`, so each run fails at once. Filter runs
by task `enrich-story` and status Failed. Fix `LLM_MODEL`, restart, then
Replay one run and bulk-replay the rest. Replays succeed with the same
payload.

## Notes

- GitHub: set `GITHUB_TOKEN` to raise the rate limit from 60/h. The ETag
  means an unchanged repo costs a 304, which doesn't count against the
  primary limit.
- `node:sqlite` prints an ExperimentalWarning. The npm scripts silence it.
- Weak spot: version-like numbers that aren't versions (a CVSS "9.8") can
  link two similar titles. Embeddings would be the next step (see "Going
  Further").
