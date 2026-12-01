// Fetchers for the three sources. They only talk HTTP and map responses to
// NewItem; storage and fan-out live in pipeline.ts.
import { XMLParser } from "fast-xml-parser";
import { config } from "./config.js";
import type { NewItem } from "./db.js";
import { getJson, HttpError, request } from "./http.js";
import { canonicalizeUrl } from "./url.js";

export const SOURCES = ["hn", "github", "rss"] as const;
export type Source = (typeof SOURCES)[number];

const toIso = (v: unknown): string | undefined => {
  if (v === undefined || v === null || v === "") return undefined;
  const d = typeof v === "number" ? new Date(v * 1000) : new Date(String(v));
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
};

export function stripHtml(s: string): string {
  return s
    .replace(/<script[\s\S]*?<\/script>|<style[\s\S]*?<\/style>/gi, " ")
    .replace(/<[^>]+>/g, " ")
    .replace(/&nbsp;/g, " ")
    .replace(/&amp;/g, "&")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, '"')
    .replace(/&#0?39;|&apos;/g, "'")
    .replace(/&#(\d+);/g, (_, n) => String.fromCodePoint(Number(n)))
    .replace(/\s+/g, " ")
    .trim();
}

const clip = (s: string | undefined, n: number) => (s && s.length > n ? `${s.slice(0, n - 1)}…` : s);

// ---------------- Hacker News ----------------

interface HnItem {
  id: number;
  type?: string;
  by?: string;
  time?: number;
  title?: string;
  url?: string;
  text?: string;
  score?: number;
  descendants?: number;
  dead?: boolean;
  deleted?: boolean;
}

/** The newest story ids, newest first. */
export async function fetchHnNewIds(limit = config.hnLimit): Promise<number[]> {
  const ids = await getJson<number[]>(`${config.hnApiBase}/newstories.json`);
  return ids.slice(0, limit);
}

/** One HN story mapped to an item, or null for deleted/dead/non-story ids. */
export async function fetchHnItem(id: number): Promise<NewItem | null> {
  const it = await getJson<HnItem | null>(`${config.hnApiBase}/item/${id}.json`);
  if (!it || it.deleted || it.dead || it.type !== "story" || !it.title) return null;
  const discussion = `https://news.ycombinator.com/item?id=${it.id}`;
  const url = it.url ?? discussion;
  return {
    source: "hn",
    externalId: String(it.id),
    url,
    canonicalUrl: canonicalizeUrl(url),
    title: it.title,
    summary: it.text ? clip(stripHtml(it.text), 600) : null,
    author: it.by ?? null,
    publishedAt: toIso(it.time) ?? new Date().toISOString(),
    meta: { score: it.score ?? 0, comments: it.descendants ?? 0, discussion },
  };
}

// ---------------- GitHub releases ----------------

interface GhRelease {
  id: number;
  html_url: string;
  tag_name: string;
  name: string | null;
  body: string | null;
  draft: boolean;
  prerelease: boolean;
  created_at: string;
  published_at: string | null;
  author?: { login: string };
}

export interface ReleasesResult {
  notModified: boolean;
  etag: string | null;
  items: NewItem[];
}

/**
 * Releases for "owner/repo". Sends If-None-Match when we have an ETag: a 304
 * costs nothing against GitHub's primary rate limit.
 */
export async function fetchGithubReleases(repo: string, etag?: string): Promise<ReleasesResult> {
  const headers: Record<string, string> = {
    Accept: "application/vnd.github+json",
    "X-GitHub-Api-Version": "2022-11-28",
  };
  if (config.githubToken) headers.Authorization = `Bearer ${config.githubToken}`;
  if (etag) headers["If-None-Match"] = etag;
  const res = await request(`${config.githubApiBase}/repos/${repo}/releases?per_page=20`, { headers });
  if (res.status === 304) return { notModified: true, etag: etag ?? null, items: [] };
  const releases = (await res.json()) as GhRelease[];
  const repoName = repo.split("/")[1] ?? repo;
  const items = releases
    .filter((r) => !r.draft)
    .map((r): NewItem => {
      const name = r.name?.trim() || r.tag_name;
      const title = name.toLowerCase().includes(repoName.toLowerCase()) ? name : `${repo} ${name}`;
      return {
        source: "github",
        externalId: `${repo}#${r.id}`,
        url: r.html_url,
        canonicalUrl: canonicalizeUrl(r.html_url),
        title,
        summary: clip(r.body?.trim() || undefined, 2000) ?? null,
        author: r.author?.login ?? null,
        publishedAt: toIso(r.published_at) ?? toIso(r.created_at) ?? new Date().toISOString(),
        meta: { repo: repo.toLowerCase(), tag: r.tag_name, prerelease: r.prerelease },
      };
    });
  return { notModified: false, etag: res.headers.get("etag"), items };
}

// ---------------- RSS / Atom ----------------

const xml = new XMLParser({
  ignoreAttributes: false,
  attributeNamePrefix: "@_",
  textNodeName: "#text",
  processEntities: true,
  htmlEntities: true,
});

const arr = <T>(v: T | T[] | undefined): T[] => (v === undefined ? [] : Array.isArray(v) ? v : [v]);

const text = (v: unknown): string | undefined => {
  if (v === undefined || v === null) return undefined;
  if (typeof v === "string" || typeof v === "number") return String(v).trim();
  if (typeof v === "object" && "#text" in (v as object)) return String((v as Record<string, unknown>)["#text"]).trim();
  return undefined;
};

function atomLink(link: unknown): string | undefined {
  const links = arr(link as Record<string, string> | Record<string, string>[]);
  const alt = links.find((l) => typeof l === "object" && (!l["@_rel"] || l["@_rel"] === "alternate"));
  return alt?.["@_href"] ?? (typeof links[0] === "string" ? (links[0] as string) : links[0]?.["@_href"]);
}

export class FeedError extends Error {
  name = "FeedError";
}

/** Parses an RSS 2.0, RSS 1.0 (RDF) or Atom document into items. */
export function parseFeed(body: string, feedUrl: string): NewItem[] {
  let doc: Record<string, any>;
  try {
    doc = xml.parse(body);
  } catch (err) {
    throw new FeedError(`${feedUrl}: not valid XML (${(err as Error).message})`);
  }
  const rss = doc.rss?.channel;
  const atom = doc.feed;
  const rdf = doc["rdf:RDF"];
  if (!rss && !atom && !rdf) throw new FeedError(`${feedUrl}: not an RSS or Atom feed`);

  const now = new Date().toISOString();
  const entries: { id?: string; link?: string; title?: string; date?: string; summary?: string; author?: string }[] = [];
  if (atom) {
    for (const e of arr(atom.entry))
      entries.push({
        id: text(e.id),
        link: atomLink(e.link),
        title: text(e.title),
        date: toIso(text(e.published) ?? text(e.updated)),
        summary: text(e.summary) ?? text(e.content),
        author: text(e.author?.name),
      });
  } else {
    for (const e of arr(rss?.item ?? rdf?.item))
      entries.push({
        id: text(e.guid),
        link: text(e.link) ?? (e["@_rdf:about"] as string | undefined),
        title: text(e.title),
        date: toIso(text(e.pubDate) ?? text(e["dc:date"])),
        summary: text(e.description) ?? text(e["content:encoded"]),
        author: text(e["dc:creator"]) ?? text(e.author),
      });
  }

  const out: NewItem[] = [];
  for (const e of entries) {
    const link = e.link ? new URL(e.link, feedUrl).toString() : undefined;
    if (!link || !e.title) continue;
    const canonical = canonicalizeUrl(link);
    out.push({
      source: "rss",
      // guid when present; otherwise the canonical link is the most stable id
      externalId: e.id || canonical,
      url: link,
      canonicalUrl: canonical,
      title: stripHtml(e.title),
      summary: e.summary ? clip(stripHtml(e.summary), 600) : null,
      author: e.author ?? null,
      publishedAt: e.date ?? now,
      meta: { feed: feedUrl },
    });
  }
  return out;
}

export async function fetchFeed(url: string): Promise<NewItem[]> {
  const res = await request(url, { headers: { Accept: "application/rss+xml, application/atom+xml, application/xml, text/xml" } });
  return parseFeed(await res.text(), url);
}

export { HttpError };
