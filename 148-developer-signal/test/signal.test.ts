import assert from "node:assert/strict";
import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { after, before, describe, test } from "node:test";
import { assignStory, normalizeItem, similarity, features } from "../src/lib/cluster.js";
import { config } from "../src/lib/config.js";
import {
  type DB, countItems, ensureUser, followTopic, getStory, insertItem, type NewItem, openDb, storyItems,
} from "../src/lib/db.js";
import { enrichStory, type Enricher } from "../src/lib/enrich.js";
import { HttpError } from "../src/lib/http.js";
import { type Dispatcher, collectGithub, collectHn, collectRss, processItem, storeHnItem } from "../src/lib/pipeline.js";
import { buildDigest, recency, relevance } from "../src/lib/rank.js";
import { parseFeed } from "../src/lib/sources.js";
import { canonicalizeUrl } from "../src/lib/url.js";

const silent = { info() {}, warn() {} };
const hoursAgo = (h: number) => new Date(Date.now() - h * 3_600_000).toISOString();

function item(db: DB, p: Partial<NewItem> & { title: string; url: string }, source = "rss"): number {
  const canonical = canonicalizeUrl(p.url);
  const id = insertItem(db, {
    source, externalId: p.externalId ?? canonical, canonicalUrl: canonical, publishedAt: hoursAgo(1), ...p,
  });
  assert.ok(id, `insert ${p.title}`);
  return id;
}

/** Inline dispatcher that records what it was asked to do. */
function recorder(db: DB) {
  const calls = { hn: [] as number[], normalize: [] as number[], enrich: [] as string[] };
  const d: Dispatcher = {
    async hnItems(ids) {
      calls.hn.push(...ids);
      for (const id of ids) await storeHnItem(db, d, id);
    },
    async normalize(items) {
      for (const it of items) {
        calls.normalize.push(it.itemId);
        await processItem(db, d, it.itemId);
      }
    },
    async enrich(storyId, version) {
      calls.enrich.push(`${storyId}@${version}`);
    },
  };
  return { d, calls };
}

// ---------------------------------------------------------------- Step 3

describe("canonical URLs", () => {
  test("tracking params, case, www, fragment and trailing slash are dropped", () => {
    assert.equal(
      canonicalizeUrl("HTTP://www.Example.com/post/?utm_source=hn&b=2&utm_medium=x&a=1&ref=rss#top"),
      "https://example.com/post?a=1&b=2",
    );
    assert.equal(canonicalizeUrl("https://example.com/a/"), canonicalizeUrl("https://example.com/a?utm_source=test"));
    assert.equal(canonicalizeUrl("https://example.com/"), "https://example.com/");
  });

  test("the same URL with ?utm_source=test is not stored twice", () => {
    const db = openDb(":memory:");
    item(db, { title: "Post", url: "https://blog.example.com/post", externalId: "guid-1" });
    const again = insertItem(db, {
      source: "rss", externalId: "guid-2", url: "https://blog.example.com/post?utm_source=test",
      canonicalUrl: canonicalizeUrl("https://blog.example.com/post?utm_source=test"), title: "Post", publishedAt: hoursAgo(1),
    });
    assert.equal(again, undefined);
    assert.deepEqual(countItems(db), [{ source: "rss", n: 1 }]);
  });

  test("(source, external id) is unique, other sources may store the same URL", () => {
    const db = openDb(":memory:");
    item(db, { title: "A", url: "https://x.dev/a", externalId: "1" }, "hn");
    assert.equal(insertItem(db, { source: "hn", externalId: "1", url: "https://x.dev/b", canonicalUrl: "https://x.dev/b", title: "B", publishedAt: hoursAgo(1) }), undefined);
    assert.ok(item(db, { title: "A", url: "https://x.dev/a", externalId: "1" }, "rss"));
  });
});

// ---------------------------------------------------------------- feeds

describe("feed parsing", () => {
  test("RSS 2.0", () => {
    const items = parseFeed(
      `<?xml version="1.0"?><rss version="2.0"><channel><title>B</title>
        <item><title>Hello &amp; welcome</title><link>https://b.dev/hello?utm_source=rss</link>
          <guid isPermaLink="false">abc</guid><pubDate>Mon, 30 Nov 2026 10:00:00 GMT</pubDate>
          <description><![CDATA[<p>Some <b>text</b></p>]]></description></item>
      </channel></rss>`,
      "https://b.dev/feed",
    );
    assert.equal(items.length, 1);
    assert.equal(items[0]!.title, "Hello & welcome");
    assert.equal(items[0]!.externalId, "abc");
    assert.equal(items[0]!.canonicalUrl, "https://b.dev/hello");
    assert.equal(items[0]!.summary, "Some text");
    assert.equal(items[0]!.publishedAt, "2026-11-30T10:00:00.000Z");
  });

  test("Atom with relative link", () => {
    const items = parseFeed(
      `<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>tag:x,1</id><title type="html">Post</title>
        <link rel="alternate" href="/p/1"/><updated>2026-11-29T00:00:00Z</updated></entry></feed>`,
      "https://x.dev/atom",
    );
    assert.equal(items[0]!.url, "https://x.dev/p/1");
    assert.equal(items[0]!.externalId, "tag:x,1");
  });

  test("not a feed", () => {
    assert.throws(() => parseFeed("<html><body>nope</body></html>", "u"), /not an RSS or Atom feed/);
  });
});

// ---------------------------------------------------------------- Steps 1-4: collectors

describe("collectors against a local server", () => {
  let server: Server;
  let base = "";
  let hnFailures = 0;
  let ghHits = 0;
  const savedHn = config.hnApiBase;
  const savedGh = config.githubApiBase;

  before(async () => {
    server = createServer((req, res) => {
      const url = req.url ?? "";
      if (url.startsWith("/hn/")) {
        if (hnFailures > 0) {
          hnFailures--;
          return res.writeHead(503).end();
        }
        if (url === "/hn/newstories.json") return res.end(JSON.stringify([3, 2, 1]));
        const id = Number(url.match(/item\/(\d+)/)?.[1]);
        if (id === 2) return res.end(JSON.stringify({ id, type: "comment", text: "x" }));
        return res.end(JSON.stringify({ id, type: "story", title: `HN story ${id} about compilers`, time: 1764500000, url: `https://n.dev/${id}?utm_source=hn` }));
      }
      if (url.startsWith("/gh/repos/acme/tool/releases")) {
        ghHits++;
        if (req.headers["if-none-match"] === '"v1"') return res.writeHead(304).end();
        res.setHeader("ETag", '"v1"');
        return res.end(JSON.stringify([
          { id: 11, html_url: "https://github.com/acme/tool/releases/tag/v2.1.0", tag_name: "v2.1.0", name: "v2.1.0", body: "notes", draft: false, prerelease: false, created_at: hoursAgo(2), published_at: hoursAgo(2) },
          { id: 12, html_url: "https://github.com/acme/tool/releases/tag/v3.0.0", tag_name: "v3.0.0", name: null, body: null, draft: true, prerelease: false, created_at: hoursAgo(1), published_at: null },
        ]));
      }
      if (url === "/feed.xml")
        return res.end(`<rss><channel><item><title>Feed post</title><link>https://f.dev/1</link></item><item><title>Second</title><link>https://f.dev/2</link></item></channel></rss>`);
      if (url === "/broken.xml") return res.end("this is not xml <<<");
      res.writeHead(404).end();
    });
    await new Promise<void>((r) => server.listen(0, r));
    base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    config.hnApiBase = `${base}/hn`;
    config.githubApiBase = `${base}/gh`;
  });
  after(() => {
    config.hnApiBase = savedHn;
    config.githubApiBase = savedGh;
    server.close();
  });

  test("HN: only new stories are stored, a second run adds nothing", async () => {
    const db = openDb(":memory:");
    const { d, calls } = recorder(db);
    assert.deepEqual(await collectHn(db, d, silent), { checked: 3, fresh: 3 });
    assert.equal(countItems(db)[0]!.n, 2); // id 2 is a comment
    assert.equal(calls.normalize.length, 2);
    const again = await collectHn(db, d, silent);
    assert.equal(again.fresh, 1); // the comment is re-checked, never stored
    assert.equal(countItems(db)[0]!.n, 2);
  });

  test("HN: 5xx surfaces as a retryable error (Trigger.dev retries it)", async () => {
    const db = openDb(":memory:");
    hnFailures = 1;
    await assert.rejects(collectHn(db, recorder(db).d, silent), (e: unknown) => e instanceof HttpError && e.retryable && e.status === 503);
    assert.equal((await collectHn(db, recorder(db).d, silent)).fresh, 3); // recovered
  });

  test("GitHub: drafts skipped, ETag sent back, 304 stores nothing", async () => {
    const db = openDb(":memory:");
    const { d } = recorder(db);
    const first = await collectGithub(db, d, silent, ["acme/tool"]);
    assert.equal(first.newItems, 1);
    const second = await collectGithub(db, d, silent, ["acme/tool"]);
    assert.equal(second.repos["acme/tool"], "304 not modified");
    assert.equal(ghHits, 2);
  });

  test("GitHub: a missing repo is skipped, others still collected", async () => {
    const db = openDb(":memory:");
    const res = await collectGithub(db, recorder(db).d, silent, ["acme/missing", "acme/tool"]);
    assert.match(res.repos["acme/missing"]!, /^skipped: .*404/);
    assert.equal(res.newItems, 1);
  });

  test("RSS: a 404 feed and a malformed feed are skipped, the good one is stored", async () => {
    const db = openDb(":memory:");
    const res = await collectRss(db, recorder(db).d, silent, [`${base}/missing.xml`, `${base}/broken.xml`, `${base}/feed.xml`]);
    assert.match(res.feeds[`${base}/missing.xml`]!, /skipped: .*404/);
    assert.match(res.feeds[`${base}/broken.xml`]!, /skipped/);
    assert.equal(res.feeds[`${base}/feed.xml`], "2 new of 2");
    // replaying the run changes nothing
    const before = countItems(db);
    await collectRss(db, recorder(db).d, silent, [`${base}/feed.xml`]);
    assert.deepEqual(countItems(db), before);
  });
});

// ---------------------------------------------------------------- Step 6

describe("grouping", () => {
  test("a GitHub release and its announcement post join one story", () => {
    const db = openDb(":memory:");
    const rel = item(db, {
      title: "vercel/next.js v15.2.0", url: "https://github.com/vercel/next.js/releases/tag/v15.2.0",
      meta: { repo: "vercel/next.js", tag: "v15.2.0" },
    }, "github");
    const blog = item(db, { title: "Next.js 15.2", url: "https://nextjs.org/blog/next-15-2" });
    const hn = item(db, { title: "Next.js 15.2 is out", url: "https://news.ycombinator.com/item?id=1", externalId: "1" }, "hn");
    const noise = item(db, { title: "Rust 1.80 is out", url: "https://blog.rust-lang.org/1.80" });
    for (const id of [rel, blog, hn, noise]) normalizeItem(db, id);

    const a1 = assignStory(db, rel);
    const a2 = assignStory(db, blog);
    const a3 = assignStory(db, hn);
    const a4 = assignStory(db, noise);
    assert.equal(a1.joined, false);
    assert.equal(a2.storyId, a1.storyId);
    assert.ok(a2.confidence >= config.clusterThreshold, `confidence ${a2.confidence}`);
    assert.equal(a3.storyId, a1.storyId);
    assert.notEqual(a4.storyId, a1.storyId);
    assert.deepEqual(storyItems(db, a1.storyId).map((i) => i.id).sort(), [rel, blog, hn].sort());
    // assigning again is a no-op
    assert.equal(assignStory(db, blog).changed, false);
  });

  test("unrelated items that share a title word are not merged", () => {
    const db = openDb(":memory:");
    const a = item(db, { title: "Faster builds with Bazel remote caching", url: "https://a.dev/1" });
    const b = item(db, { title: "Rust compiler makes builds faster on ARM", url: "https://b.dev/2" });
    const c = item(db, { title: "PostgreSQL 17 replication deep dive", url: "https://c.dev/3" });
    const d = item(db, { title: "Kafka replication explained", url: "https://d.dev/4" });
    for (const id of [a, b, c, d]) normalizeItem(db, id);
    const s = [a, b, c, d].map((id) => assignStory(db, id));
    assert.equal(new Set(s.map((x) => x.storyId)).size, 4, JSON.stringify(s));
  });

  test("different versions of the same project stay apart", () => {
    const f = (title: string) => ({ f: features({ title, url: "https://x.dev", meta: "{}" }), url: title, published: hoursAgo(1) });
    assert.ok(similarity(f("Next.js 15.2"), f("Next.js 15.3")).score < config.clusterThreshold);
    assert.ok(similarity(f("Announcing Rust 1.80"), f("Rust 1.80 released")).score >= config.clusterThreshold);
  });

  test("the same canonical URL from two sources always groups", () => {
    const db = openDb(":memory:");
    const a = item(db, { title: "A post about things", url: "https://blog.dev/p?utm_source=rss" });
    const b = item(db, { title: "Totally different words here", url: "https://blog.dev/p", externalId: "99" }, "hn");
    normalizeItem(db, a);
    normalizeItem(db, b);
    assignStory(db, a);
    const r = assignStory(db, b);
    assert.equal(r.joined, true);
    assert.equal(r.confidence, 1);
  });

  test("membership change asks for enrichment once per version", async () => {
    const db = openDb(":memory:");
    const { d, calls } = recorder(db);
    const a = item(db, { title: "Kubernetes 1.32 released", url: "https://k8s.io/blog/1-32" });
    const b = item(db, { title: "Kubernetes 1.32: what's new", url: "https://news.dev/k8s-132" });
    await processItem(db, d, a); // singleton: below ENRICH_MIN_ITEMS
    assert.deepEqual(calls.enrich, []);
    await processItem(db, d, b);
    assert.equal(calls.enrich.length, 1);
    await processItem(db, d, b); // replay: nothing changes
    assert.equal(calls.enrich.length, 1);
  });
});

// ---------------------------------------------------------------- Step 7

describe("enrichment", () => {
  function storyWithTwo() {
    const db = openDb(":memory:");
    const a = item(db, { title: "Kubernetes 1.32 released", url: "https://k8s.io/blog/1-32", summary: "K8s 1.32 adds X." });
    const b = item(db, { title: "Kubernetes 1.32: what's new", url: "https://news.dev/k8s-132" });
    normalizeItem(db, a);
    normalizeItem(db, b);
    const s = assignStory(db, a).storyId;
    assignStory(db, b);
    return { db, s, a, b };
  }

  test("stores output, re-running with the same membership is skipped", async () => {
    const { db, s, a, b } = storyWithTwo();
    let calls = 0;
    const fake: Enricher = async (items) => {
      calls++;
      assert.deepEqual(items.map((i) => i.id).sort(), [a, b].sort());
      return {
        model: "fake",
        enrichment: { headline: "Kubernetes 1.32", summary: "One. Two.", why_it_matters: "Ops.", cited_item_ids: [a, b], uncertain: false, uncertain_reason: null },
      };
    };
    const r1 = await enrichStory(db, s, fake);
    assert.equal(r1.status, "enriched");
    assert.equal(getStory(db, s)!.headline, "Kubernetes 1.32");
    const r2 = await enrichStory(db, s, fake);
    assert.equal(r2.status, "skipped");
    assert.equal(calls, 1);
    await enrichStory(db, s, fake, { force: true });
    assert.equal(calls, 2);
  });

  test("citations of ids that weren't supplied are dropped and flagged", async () => {
    const { db, s, a } = storyWithTwo();
    const r = await enrichStory(db, s, async () => ({
      model: "fake",
      enrichment: { headline: "h", summary: "s", why_it_matters: "w", cited_item_ids: [a, 9999], uncertain: false, uncertain_reason: null },
    }));
    assert.deepEqual(r.enrichment!.cited_item_ids, [a]);
    assert.deepEqual(r.droppedCitations, [9999]);
    assert.equal(r.enrichment!.uncertain, true);
    assert.equal(getStory(db, s)!.uncertain, 1);
  });
});

// ---------------------------------------------------------------- Step 8

describe("ranking", () => {
  test("components are in [0, 1]", () => {
    assert.equal(recency(new Date().toISOString()), 1);
    assert.ok(Math.abs(recency(hoursAgo(24)) - 0.5) < 0.01);
    assert.equal(relevance(["TypeScript"], "TypeScript 6.0 beta").value, 1);
    assert.equal(relevance(["distributed systems"], "Testing distributed databases").value, 0.3);
    assert.equal(relevance([], "anything").value, 0);
  });

  test("top ten favours the user's topics", () => {
    const db = openDb(":memory:");
    const on = [
      "TypeScript 6.0 beta ships faster type checking",
      "PostgreSQL 18 adds async I/O",
      "Lessons from running distributed systems at scale",
      "How we migrated to PostgreSQL logical replication",
      "TypeScript decorators in practice",
    ];
    const off = Array.from({ length: 15 }, (_, i) => `Gardening tip number ${i}: ${["tomatoes", "roses", "compost", "mulch", "bees"][i % 5]} season ${i}`);
    let n = 0;
    // Off-topic items are newer, so recency alone would put them first.
    for (const t of on) item(db, { title: t, url: `https://on.dev/${n++}`, publishedAt: hoursAgo(20) });
    for (const t of off) item(db, { title: t, url: `https://off.dev/${n++}`, publishedAt: hoursAgo(0.5) });
    for (const row of db.prepare("SELECT id FROM items").all() as { id: number }[]) {
      normalizeItem(db, row.id);
      assignStory(db, row.id);
    }
    const u = ensureUser(db, "test");
    for (const t of ["TypeScript", "PostgreSQL", "distributed systems"]) followTopic(db, u.id, t);
    const d = buildDigest(db, u.id);
    assert.equal(d.entries.length, 10);
    assert.deepEqual(
      d.entries.slice(0, 5).map((e) => e.headline).sort(),
      [...on].sort(),
    );
    for (const e of d.entries.slice(0, 5)) assert.ok(e.matchedTopics.length > 0);
  });
});
