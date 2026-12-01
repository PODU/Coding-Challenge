// Normalisation and story grouping.
//
// Each item gets a feature set (keywords, versions, project names). A new
// item is compared with every item already in a story from the same time
// window; the best-scoring story wins if its score clears the threshold,
// otherwise the item founds a new story.
import { createHash } from "node:crypto";
import { config } from "./config.js";
import { type DB, type Item, getItem, nowIso, storyItems, tx } from "./db.js";
import { idf, jaccard, keywords, normalizeTitle, projectToken, versions } from "./text.js";
import { githubRepo, hostOf } from "./url.js";

export interface Features {
  kw: string[];
  ver: string[];
  proj: string[];
}

export function features(item: Pick<Item, "title" | "url" | "meta">): Features {
  const meta = JSON.parse(item.meta || "{}") as { repo?: string };
  const proj = new Set<string>();
  const repo = meta.repo ?? githubRepo(item.url);
  if (repo) proj.add(projectToken(repo));
  return { kw: keywords(item.title), ver: versions(item.title), proj: [...proj] };
}

/** Per-item cleanup done before an item counts as fully stored. */
export function normalizeItem(db: DB, itemId: number): Item {
  const item = getItem(db, itemId);
  if (!item) throw new Error(`item ${itemId} not found`);
  if (item.normalized_at) return item;
  const f = features(item);
  db.prepare("UPDATE items SET norm_title = ?, keywords = ?, normalized_at = ? WHERE id = ?").run(
    normalizeTitle(item.title),
    JSON.stringify(f),
    nowIso(),
    itemId,
  );
  return getItem(db, itemId)!;
}

export interface ScoreParts {
  score: number;
  keyword: number;
  project: boolean;
  version: "match" | "conflict" | "none";
  sameUrl: boolean;
}

const DAY = 86_400_000;

/**
 * Similarity in [0, 1]:
 *   0.60 * keyword Jaccard, each word weighted by its IDF over the
 *          candidate window (so a blog's brand name barely counts)
 * + 0.25 if one item names the other's project (a GitHub repo)
 * + 0.15 if both mention the same major.minor version and they already
 *        share a project or most keywords
 * x 0.3 when both mention versions but none agree (15.2 vs 15.3)
 * x 0.7 when published more than a week apart
 * An identical canonical URL scores 1.
 */
export function similarity(
  a: { f: Features; url: string; published: string },
  b: { f: Features; url: string; published: string },
  weight?: (word: string) => number,
): ScoreParts {
  if (a.url === b.url) return { score: 1, keyword: 1, project: true, version: "none", sameUrl: true };
  const keyword = jaccard(a.f.kw, b.f.kw, weight);
  const names = (f: Features) => new Set([...f.kw, ...f.proj]);
  const project =
    a.f.proj.some((p) => names(b.f).has(p)) || b.f.proj.some((p) => names(a.f).has(p));
  const shared = a.f.ver.filter((v) => b.f.ver.includes(v));
  const version = shared.length ? "match" : a.f.ver.length && b.f.ver.length ? "conflict" : "none";

  let score = 0.6 * keyword + (project ? 0.25 : 0);
  if (version === "match" && (project || keyword >= 0.5)) score += 0.15;
  if (version === "conflict") score *= 0.3;
  if (Math.abs(Date.parse(a.published) - Date.parse(b.published)) > 7 * DAY) score *= 0.7;
  return { score: Math.min(1, score), keyword, project, version, sameUrl: false };
}

export function membershipVersion(itemIds: number[]): string {
  const ids = [...itemIds].sort((x, y) => x - y).join(",");
  return createHash("sha1").update(ids).digest("hex").slice(0, 12);
}

export interface Assignment {
  itemId: number;
  storyId: number;
  joined: boolean; // false = founded a new story
  confidence: number;
  matchedItemId?: number;
  version: string;
  size: number;
  changed: boolean; // membership changed by this call
}

const featuresOf = (it: Item): Features => (it.keywords ? JSON.parse(it.keywords) : features(it));

/** Puts a normalised item into a story. Idempotent: an assigned item is left alone. */
export function assignStory(db: DB, itemId: number, threshold = config.clusterThreshold): Assignment {
  return tx(db, () => {
    const item = getItem(db, itemId);
    if (!item) throw new Error(`item ${itemId} not found`);
    if (item.story_id !== null) {
      const members = storyItems(db, item.story_id);
      return {
        itemId, storyId: item.story_id, joined: members.length > 1, confidence: item.confidence ?? 1,
        version: membershipVersion(members.map((m) => m.id)), size: members.length, changed: false,
      };
    }

    const me = { f: featuresOf(item), url: item.canonical_url, published: item.published_at };
    const t = Date.parse(item.published_at);
    const from = new Date(t - config.clusterWindowDays * DAY).toISOString();
    const to = new Date(t + config.clusterWindowDays * DAY).toISOString();
    const candidates = db
      .prepare("SELECT * FROM items WHERE story_id IS NOT NULL AND id != ? AND published_at BETWEEN ? AND ?")
      .all(itemId, from, to) as unknown as Item[];

    const candFeatures = new Map(candidates.map((c) => [c.id, featuresOf(c)]));
    const weight = idf([me.f.kw, ...[...candFeatures.values()].map((f) => f.kw)]);

    let best: { score: number; storyId: number; itemId: number } | undefined;
    for (const c of candidates) {
      // Two releases from one repo are distinct events unless they share a URL.
      if (item.source === "github" && c.source === "github" && item.canonical_url !== c.canonical_url) {
        const same = JSON.parse(c.meta).repo === JSON.parse(item.meta).repo;
        if (same && JSON.parse(c.meta).tag !== JSON.parse(item.meta).tag) continue;
      }
      const s = similarity(me, { f: candFeatures.get(c.id)!, url: c.canonical_url, published: c.published_at }, weight);
      if (!best || s.score > best.score) best = { score: s.score, storyId: c.story_id!, itemId: c.id };
    }

    const now = nowIso();
    let storyId: number;
    let joined: boolean;
    if (best && best.score >= threshold) {
      storyId = best.storyId;
      joined = true;
    } else {
      storyId = Number(db.prepare("INSERT INTO stories (created_at, updated_at) VALUES (?, ?)").run(now, now).lastInsertRowid);
      joined = false;
    }
    const confidence = best ? Number(best.score.toFixed(3)) : 0;
    db.prepare("UPDATE items SET story_id = ?, confidence = ? WHERE id = ?").run(storyId, confidence, itemId);
    const members = storyItems(db, storyId);
    const version = membershipVersion(members.map((m) => m.id));
    db.prepare("UPDATE stories SET updated_at = ?, membership_version = ? WHERE id = ?").run(now, version, storyId);
    return {
      itemId, storyId, joined, confidence, matchedItemId: joined ? best!.itemId : undefined,
      version, size: members.length, changed: true,
    };
  });
}

/** Story id from an id, an item URL, or a free-text title search. */
export function findStory(db: DB, query: string): number | undefined {
  if (/^\d+$/.test(query)) return Number(query);
  const byUrl = db
    .prepare("SELECT story_id FROM items WHERE (url = ? OR canonical_url = ?) AND story_id IS NOT NULL")
    .get(query, query) as { story_id: number } | undefined;
  if (byUrl) return byUrl.story_id;
  const byTitle = db
    .prepare(
      `SELECT i.story_id FROM items i LEFT JOIN stories s ON s.id = i.story_id
       WHERE i.story_id IS NOT NULL AND (i.title LIKE ? OR s.headline LIKE ?)
       ORDER BY i.published_at DESC LIMIT 1`,
    )
    .get(`%${query}%`, `%${query}%`) as { story_id: number } | undefined;
  return byTitle?.story_id;
}

export const sourceLabel = (it: Item) => (it.source === "rss" ? `rss:${hostOf(it.url)}` : it.source);
