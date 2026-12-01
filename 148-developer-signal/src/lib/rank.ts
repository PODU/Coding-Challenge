// Personalised ranking.
//
//   score = 0.5 * relevance + 0.3 * recency + 0.2 * source_diversity
//
// All three components are in [0, 1] before weighting:
//   relevance        best match over the user's topics. A topic whose full
//                    phrase appears in the story text scores 1; otherwise the
//                    share of its words that appear, times 0.6. 0 with no topics.
//   recency          0.5 ^ (hours since the story's newest item / 24):
//                    1 now, 0.5 after a day, 0.25 after two.
//   source_diversity distinct sources in the story / number of sources (3).
import { config } from "./config.js";
import { type DB, type Item, type Story, nowIso, storyItems, userTopics } from "./db.js";
import { SOURCES } from "./sources.js";
import { keywords, normalizeTitle } from "./text.js";

export const WEIGHTS = { relevance: 0.5, recency: 0.3, diversity: 0.2 } as const;
export const RECENCY_HALF_LIFE_HOURS = 24;

export interface Ranked {
  storyId: number;
  headline: string;
  score: number;
  relevance: number;
  recency: number;
  diversity: number;
  matchedTopics: string[];
  sources: string[];
  newest: string;
  links: { itemId: number; source: string; title: string; url: string }[];
}

export function topicMatch(topic: string, text: string, words: Set<string>): number {
  const phrase = normalizeTitle(topic);
  if (!phrase) return 0;
  if (` ${text} `.includes(` ${phrase} `)) return 1;
  const kws = keywords(topic);
  if (kws.length === 0) return 0;
  const hit = kws.filter((k) => words.has(k)).length;
  return (hit / kws.length) * 0.6;
}

export function relevance(topics: string[], storyText: string): { value: number; matched: string[] } {
  const text = normalizeTitle(storyText);
  const words = new Set(keywords(storyText));
  let value = 0;
  const matched: string[] = [];
  for (const t of topics) {
    const m = topicMatch(t, text, words);
    if (m > 0) matched.push(t);
    value = Math.max(value, m);
  }
  return { value, matched };
}

export const recency = (newestIso: string, now = Date.now()) =>
  Math.min(1, 0.5 ** (Math.max(0, now - Date.parse(newestIso)) / 3_600_000 / RECENCY_HALF_LIFE_HOURS));

export const diversity = (items: Pick<Item, "source">[]) => new Set(items.map((i) => i.source)).size / SOURCES.length;

export function scoreStory(story: Story, items: Item[], topics: string[], now = Date.now()): Ranked {
  const newest = items.reduce((m, i) => (i.published_at > m ? i.published_at : m), items[0]!.published_at);
  const text = [story.headline, story.summary, ...items.map((i) => `${i.title} ${i.summary ?? ""}`)]
    .filter(Boolean)
    .join(" \n ");
  const rel = relevance(topics, text);
  const rec = recency(newest, now);
  const div = diversity(items);
  const score = WEIGHTS.relevance * rel.value + WEIGHTS.recency * rec + WEIGHTS.diversity * div;
  return {
    storyId: story.id,
    headline: story.headline ?? items[items.length - 1]!.title,
    score: Number(score.toFixed(4)),
    relevance: Number(rel.value.toFixed(3)),
    recency: Number(rec.toFixed(3)),
    diversity: Number(div.toFixed(3)),
    matchedTopics: rel.matched,
    sources: [...new Set(items.map((i) => i.source))],
    newest,
    links: items.map((i) => ({ itemId: i.id, source: i.source, title: i.title, url: i.url })),
  };
}

/** Ranks every story with an item published in the window. */
export function rankStories(db: DB, userId: number, opts: { now?: number; windowHours?: number; limit?: number } = {}): Ranked[] {
  const now = opts.now ?? Date.now();
  const since = new Date(now - (opts.windowHours ?? config.digestWindowHours) * 3_600_000).toISOString();
  const topics = userTopics(db, userId);
  const stories = db
    .prepare(
      `SELECT DISTINCT s.* FROM stories s JOIN items i ON i.story_id = s.id WHERE i.published_at >= ?`,
    )
    .all(since) as unknown as Story[];
  const ranked = stories
    .map((s) => scoreStory(s, storyItems(db, s.id), topics, now))
    .sort((a, b) => b.score - a.score || b.newest.localeCompare(a.newest));
  return ranked.slice(0, opts.limit ?? config.digestSize);
}

export function buildDigest(db: DB, userId: number, opts: { now?: number } = {}) {
  const entries = rankStories(db, userId, { now: opts.now });
  const createdAt = nowIso();
  const id = Number(
    db.prepare("INSERT INTO digests (user_id, created_at, entries) VALUES (?, ?, ?)")
      .run(userId, createdAt, JSON.stringify(entries)).lastInsertRowid,
  );
  return { id, userId, createdAt, entries };
}

export function latestDigest(db: DB, userId: number) {
  const row = db.prepare("SELECT * FROM digests WHERE user_id = ? ORDER BY id DESC LIMIT 1").get(userId) as
    | { id: number; created_at: string; entries: string }
    | undefined;
  return row && { id: row.id, createdAt: row.created_at, entries: JSON.parse(row.entries) as Ranked[] };
}
