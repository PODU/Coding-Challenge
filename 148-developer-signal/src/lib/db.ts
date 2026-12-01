// SQLite storage via Node's built-in node:sqlite (no native build step).
// Every Trigger.dev run opens the same file, so WAL + a busy timeout let
// several child runs write at once without "database is locked" errors.
import { DatabaseSync } from "node:sqlite";
import { mkdirSync } from "node:fs";
import { dirname, resolve } from "node:path";

export type DB = DatabaseSync;

export interface Item {
  id: number;
  source: string;
  external_id: string;
  url: string;
  canonical_url: string;
  title: string;
  summary: string | null;
  author: string | null;
  published_at: string;
  fetched_at: string;
  meta: string;
  norm_title: string | null;
  keywords: string | null;
  normalized_at: string | null;
  story_id: number | null;
  confidence: number | null;
}

export interface Story {
  id: number;
  created_at: string;
  updated_at: string;
  membership_version: string;
  headline: string | null;
  summary: string | null;
  why_it_matters: string | null;
  cited_item_ids: string | null;
  uncertain: number | null;
  enriched_version: string | null;
  enriched_at: string | null;
  enriched_model: string | null;
}

const SCHEMA = `
CREATE TABLE IF NOT EXISTS items (
  id             INTEGER PRIMARY KEY,
  source         TEXT NOT NULL,
  external_id    TEXT NOT NULL,
  url            TEXT NOT NULL,
  canonical_url  TEXT NOT NULL,
  title          TEXT NOT NULL,
  summary        TEXT,
  author         TEXT,
  published_at   TEXT NOT NULL,
  fetched_at     TEXT NOT NULL,
  meta           TEXT NOT NULL DEFAULT '{}',
  norm_title     TEXT,
  keywords       TEXT,
  normalized_at  TEXT,
  story_id       INTEGER REFERENCES stories(id),
  confidence     REAL,
  UNIQUE (source, external_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS items_source_url ON items(source, canonical_url);
CREATE INDEX IF NOT EXISTS items_story ON items(story_id);
CREATE INDEX IF NOT EXISTS items_published ON items(published_at);

CREATE TABLE IF NOT EXISTS stories (
  id                 INTEGER PRIMARY KEY,
  created_at         TEXT NOT NULL,
  updated_at         TEXT NOT NULL,
  membership_version TEXT NOT NULL DEFAULT '',
  headline           TEXT,
  summary            TEXT,
  why_it_matters     TEXT,
  cited_item_ids     TEXT,
  uncertain          INTEGER,
  enriched_version   TEXT,
  enriched_at        TEXT,
  enriched_model     TEXT
);

CREATE TABLE IF NOT EXISTS users (
  id   INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE COLLATE NOCASE
);
CREATE TABLE IF NOT EXISTS user_topics (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  topic   TEXT NOT NULL COLLATE NOCASE,
  PRIMARY KEY (user_id, topic)
);
CREATE TABLE IF NOT EXISTS digests (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  entries    TEXT NOT NULL
);

-- Per-source HTTP cache validators (GitHub ETags).
CREATE TABLE IF NOT EXISTS http_cache (
  key  TEXT PRIMARY KEY,
  etag TEXT
);
`;

export function dbPath(): string {
  return resolve(process.env.SIGNAL_DB ?? "data/signal.db");
}

let shared: DB | undefined;

/** Returns the process-wide connection, creating the schema on first use. */
export function getDb(): DB {
  if (!shared) shared = openDb(dbPath());
  return shared;
}

export function openDb(path: string): DB {
  if (path !== ":memory:") mkdirSync(dirname(path), { recursive: true });
  const db = new DatabaseSync(path);
  db.exec("PRAGMA journal_mode = WAL; PRAGMA busy_timeout = 10000; PRAGMA foreign_keys = ON;");
  db.exec(SCHEMA);
  return db;
}

export const nowIso = () => new Date().toISOString();

export function tx<T>(db: DB, fn: () => T): T {
  db.exec("BEGIN IMMEDIATE");
  try {
    const out = fn();
    db.exec("COMMIT");
    return out;
  } catch (err) {
    db.exec("ROLLBACK");
    throw err;
  }
}

// ---- items ----

export interface NewItem {
  source: string;
  externalId: string;
  url: string;
  canonicalUrl: string;
  title: string;
  summary?: string | null;
  author?: string | null;
  publishedAt: string;
  meta?: Record<string, unknown>;
}

/**
 * Inserts the item unless (source, external_id) or (source, canonical_url)
 * already exists. Returns the new row id, or undefined for a duplicate.
 */
export function insertItem(db: DB, it: NewItem): number | undefined {
  const res = db
    .prepare(
      `INSERT INTO items (source, external_id, url, canonical_url, title, summary, author, published_at, fetched_at, meta)
       VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
       ON CONFLICT DO NOTHING`,
    )
    .run(
      it.source, it.externalId, it.url, it.canonicalUrl, it.title,
      it.summary ?? null, it.author ?? null, it.publishedAt, nowIso(), JSON.stringify(it.meta ?? {}),
    );
  return res.changes > 0 ? Number(res.lastInsertRowid) : undefined;
}

/** External ids already stored for a source, out of the given candidates. */
export function knownExternalIds(db: DB, source: string, ids: string[]): Set<string> {
  const known = new Set<string>();
  const stmt = db.prepare("SELECT 1 FROM items WHERE source = ? AND external_id = ?");
  for (const id of ids) if (stmt.get(source, id)) known.add(id);
  return known;
}

export function getItem(db: DB, id: number): Item | undefined {
  return db.prepare("SELECT * FROM items WHERE id = ?").get(id) as Item | undefined;
}

export function recentItems(db: DB, opts: { source?: string; limit?: number } = {}): Item[] {
  const limit = opts.limit ?? 20;
  if (opts.source)
    return db.prepare("SELECT * FROM items WHERE source = ? ORDER BY published_at DESC, id DESC LIMIT ?")
      .all(opts.source, limit) as unknown as Item[];
  return db.prepare("SELECT * FROM items ORDER BY published_at DESC, id DESC LIMIT ?").all(limit) as unknown as Item[];
}

export function countItems(db: DB): { source: string; n: number }[] {
  const rows = db.prepare("SELECT source, COUNT(*) AS n FROM items GROUP BY source ORDER BY source").all();
  return rows.map((r) => ({ source: String(r.source), n: Number(r.n) }));
}

// ---- stories ----

export function getStory(db: DB, id: number): Story | undefined {
  return db.prepare("SELECT * FROM stories WHERE id = ?").get(id) as Story | undefined;
}

export function storyItems(db: DB, storyId: number): Item[] {
  return db.prepare("SELECT * FROM items WHERE story_id = ? ORDER BY published_at, id").all(storyId) as unknown as Item[];
}

// ---- users ----

export interface User {
  id: number;
  name: string;
}

export function ensureUser(db: DB, name: string): User {
  db.prepare("INSERT INTO users (name) VALUES (?) ON CONFLICT DO NOTHING").run(name);
  return db.prepare("SELECT * FROM users WHERE name = ?").get(name) as unknown as User;
}

export function findUser(db: DB, nameOrId: string): User | undefined {
  return db.prepare("SELECT * FROM users WHERE name = ? OR CAST(id AS TEXT) = ?").get(nameOrId, nameOrId) as
    | User
    | undefined;
}

export function listUsers(db: DB): User[] {
  return db.prepare("SELECT * FROM users ORDER BY id").all() as unknown as User[];
}

export function userTopics(db: DB, userId: number): string[] {
  return (db.prepare("SELECT topic FROM user_topics WHERE user_id = ? ORDER BY topic").all(userId) as { topic: string }[])
    .map((r) => r.topic);
}

export function followTopic(db: DB, userId: number, topic: string) {
  db.prepare("INSERT INTO user_topics (user_id, topic) VALUES (?, ?) ON CONFLICT DO NOTHING").run(userId, topic.trim());
}

export function unfollowTopic(db: DB, userId: number, topic: string): boolean {
  return db.prepare("DELETE FROM user_topics WHERE user_id = ? AND topic = ?").run(userId, topic.trim()).changes > 0;
}

// ---- http cache ----

export function getEtag(db: DB, key: string): string | undefined {
  const row = db.prepare("SELECT etag FROM http_cache WHERE key = ?").get(key) as { etag: string | null } | undefined;
  return row?.etag ?? undefined;
}

export function setEtag(db: DB, key: string, etag: string | null) {
  db.prepare("INSERT INTO http_cache (key, etag) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET etag = excluded.etag")
    .run(key, etag);
}
