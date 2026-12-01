// Collector and per-item logic shared by the Trigger.dev tasks and the local
// CLI runner. Fan-out goes through a Dispatcher: in Trigger.dev it triggers
// child runs; locally it calls the next step directly.
import { assignStory, normalizeItem, type Assignment } from "./cluster.js";
import { config } from "./config.js";
import { type DB, getEtag, insertItem, knownExternalIds, setEtag } from "./db.js";
import { HttpError } from "./http.js";
import { fetchFeed, fetchGithubReleases, fetchHnItem, fetchHnNewIds } from "./sources.js";

export interface ItemRef {
  itemId: number;
  source: string;
  externalId: string;
}

export interface Dispatcher {
  /** Fetch and store these HN story ids (one child run each). */
  hnItems(ids: number[]): Promise<void>;
  /** Normalise and cluster newly stored items (one child run each). */
  normalize(items: ItemRef[]): Promise<void>;
  /** Enrich a story whose membership changed. */
  enrich(storyId: number, version: string): Promise<void>;
}

export interface Log {
  info(msg: string, data?: Record<string, unknown>): void;
  warn(msg: string, data?: Record<string, unknown>): void;
}

export const consoleLog: Log = {
  info: (m, d) => console.log(m, d ? JSON.stringify(d) : ""),
  warn: (m, d) => console.warn(`WARN ${m}`, d ? JSON.stringify(d) : ""),
};

// ---- Hacker News ----

export async function collectHn(db: DB, d: Dispatcher, log: Log) {
  const ids = await fetchHnNewIds();
  const known = knownExternalIds(db, "hn", ids.map(String));
  const fresh = ids.filter((id) => !known.has(String(id)));
  log.info("hn: new story ids", { checked: ids.length, fresh: fresh.length });
  await d.hnItems(fresh);
  return { checked: ids.length, fresh: fresh.length };
}

export async function storeHnItem(db: DB, d: Dispatcher, id: number) {
  const item = await fetchHnItem(id);
  if (!item) return { id, stored: false, reason: "not a live story" };
  const itemId = insertItem(db, item);
  if (itemId === undefined) return { id, stored: false, reason: "duplicate" };
  await d.normalize([{ itemId, source: "hn", externalId: item.externalId }]);
  return { id, stored: true, itemId };
}

// ---- GitHub releases ----

export async function collectGithub(db: DB, d: Dispatcher, log: Log, repos = config.githubRepos) {
  const stored: ItemRef[] = [];
  const report: Record<string, string> = {};
  const transient: Error[] = [];
  for (const repo of repos) {
    try {
      const key = `github:${repo}`;
      const res = await fetchGithubReleases(repo, getEtag(db, key));
      if (res.notModified) {
        report[repo] = "304 not modified";
        continue;
      }
      let n = 0;
      for (const it of res.items) {
        const itemId = insertItem(db, it);
        if (itemId !== undefined) {
          stored.push({ itemId, source: "github", externalId: it.externalId });
          n++;
        }
      }
      setEtag(db, key, res.etag); // only after the rows are in
      report[repo] = `${n} new of ${res.items.length}`;
    } catch (err) {
      if (err instanceof HttpError && err.retryable) {
        report[repo] = `retryable: ${err.message}`;
        transient.push(err);
      } else {
        report[repo] = `skipped: ${(err as Error).message}`;
        log.warn("github: repo skipped", { repo, error: (err as Error).message });
      }
    }
  }
  await d.normalize(stored);
  log.info("github: done", report);
  // Rows stored so far are kept; a retry only picks up what's still missing.
  if (transient.length) throw transient[0];
  return { repos: report, newItems: stored.length };
}

// ---- RSS / Atom ----

export async function collectRss(db: DB, d: Dispatcher, log: Log, feeds = config.rssFeeds) {
  const stored: ItemRef[] = [];
  const report: Record<string, string> = {};
  for (const feed of feeds) {
    try {
      const items = await fetchFeed(feed);
      let n = 0;
      for (const it of items) {
        const itemId = insertItem(db, it);
        if (itemId !== undefined) {
          stored.push({ itemId, source: "rss", externalId: it.externalId });
          n++;
        }
      }
      report[feed] = `${n} new of ${items.length}`;
    } catch (err) {
      // One broken feed must not sink the others.
      report[feed] = `skipped: ${(err as Error).message}`;
      log.warn("rss: feed skipped", { feed, error: (err as Error).message });
    }
  }
  await d.normalize(stored);
  log.info("rss: done", report);
  return { feeds: report, newItems: stored.length };
}

// ---- per item ----

export async function processItem(db: DB, d: Dispatcher, itemId: number): Promise<Assignment> {
  normalizeItem(db, itemId);
  const a = assignStory(db, itemId);
  if (a.changed && a.size >= config.enrichMinItems) await d.enrich(a.storyId, a.version);
  return a;
}
