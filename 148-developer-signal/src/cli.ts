// `signal` - look at what the pipeline collected, manage users and topics,
// and run any stage locally without Trigger.dev.
import { parseArgs } from "node:util";
import { findStory, sourceLabel, assignStory, normalizeItem } from "./lib/cluster.js";
import {
  countItems, dbPath, ensureUser, findUser, followTopic, getDb, getStory, insertItem, listUsers,
  recentItems, storyItems, unfollowTopic, userTopics,
} from "./lib/db.js";
import { anthropicEnricher, enrichStory } from "./lib/enrich.js";
import {
  type Dispatcher, collectGithub, collectHn, collectRss, consoleLog, processItem, storeHnItem,
} from "./lib/pipeline.js";
import { buildDigest, latestDigest, type Ranked } from "./lib/rank.js";
import { canonicalizeUrl } from "./lib/url.js";

try {
  process.loadEnvFile(".env");
} catch {
  /* no .env - fine */
}

const HELP = `signal - Developer Signal (Coding Challenge #148)

View
  items [--source hn|github|rss] [--limit N]   newest stored items
  count                                         row count per source
  stories [--limit N]                           newest stories with their item counts
  story <id | url | text>                       one story and every item behind it

Users & digests
  user add <name>                               create a user
  users                                         list users and their topics
  follow <user> <topic>...                      e.g. follow alice TypeScript "distributed systems"
  unfollow <user> <topic>...
  digest <user> [--build]                       show the latest digest (--build makes a new one now)

Run stages locally (no Trigger.dev)
  run hn|github|rss|all [--enrich]              collect, normalise, cluster (+ LLM if --enrich)
  enrich <storyId> [--force]                    LLM-enrich one story
  add --title T --url U [--source S] [--id X]   store one item by hand (tests dedupe)

Database: ${dbPath()}  (SIGNAL_DB to change)`;

const { values: flags, positionals } = parseArgs({
  allowPositionals: true,
  options: {
    source: { type: "string" },
    limit: { type: "string" },
    build: { type: "boolean" },
    enrich: { type: "boolean" },
    force: { type: "boolean" },
    title: { type: "string" },
    url: { type: "string" },
    id: { type: "string" },
    help: { type: "boolean", short: "h" },
  },
});

const db = getDb();
const [cmd, ...args] = positionals;
const limit = Number(flags.limit ?? 20);

const short = (iso: string) => iso.slice(0, 16).replace("T", " ");
const die = (msg: string): never => {
  console.error(msg);
  process.exit(1);
};
const user = (name: string | undefined) =>
  findUser(db, name ?? die("user name required")) ?? die(`no such user: ${name} (create with: user add ${name})`);

/** Runs every fan-out inline, a few at a time, like the queues would. */
function localDispatcher(withEnrich: boolean): Dispatcher {
  const d: Dispatcher = {
    async hnItems(ids) {
      await pool(ids, 5, (id) => storeHnItem(db, d, id));
    },
    async normalize(items) {
      for (const it of items) {
        const a = await processItem(db, d, it.itemId);
        if (a.joined) console.log(`  item ${a.itemId} joined story ${a.storyId} (confidence ${a.confidence})`);
      }
    },
    async enrich(storyId) {
      if (!withEnrich) return;
      const r = await enrichStory(db, storyId, anthropicEnricher());
      console.log(`  story ${storyId}: ${r.status}${r.enrichment ? ` - ${r.enrichment.headline}` : ""}`);
    },
  };
  return d;
}

async function pool<T>(xs: T[], n: number, fn: (x: T) => Promise<unknown>) {
  let i = 0;
  await Promise.all(
    Array.from({ length: Math.min(n, xs.length) }, async () => {
      while (i < xs.length) await fn(xs[i++]!);
    }),
  );
}

function printDigest(entries: Ranked[]) {
  if (!entries.length) return console.log("(empty - nothing collected in the window)");
  entries.forEach((e, i) => {
    console.log(
      `${String(i + 1).padStart(2)}. [${e.score.toFixed(3)}] ${e.headline}\n` +
        `    rel ${e.relevance} · rec ${e.recency} · div ${e.diversity} · ${e.sources.join("+")}` +
        `${e.matchedTopics.length ? ` · topics: ${e.matchedTopics.join(", ")}` : ""} · story ${e.storyId}`,
    );
  });
}

switch (cmd) {
  case "items": {
    for (const it of recentItems(db, { source: flags.source, limit }))
      console.log(`${String(it.id).padStart(5)}  ${short(it.published_at)}  ${sourceLabel(it).padEnd(22)} ${it.title}\n       ${it.url}`);
    break;
  }
  case "count": {
    const rows = countItems(db);
    for (const r of rows) console.log(`${r.source.padEnd(8)} ${r.n}`);
    console.log(`${"total".padEnd(8)} ${rows.reduce((s, r) => s + r.n, 0)}`);
    break;
  }
  case "stories": {
    const rows = db
      .prepare(
        `SELECT s.id, s.headline, COUNT(i.id) AS n, MAX(i.published_at) AS newest, MIN(i.title) AS title,
                GROUP_CONCAT(DISTINCT i.source) AS sources
         FROM stories s JOIN items i ON i.story_id = s.id GROUP BY s.id ORDER BY n DESC, newest DESC LIMIT ?`,
      )
      .all(limit) as { id: number; headline: string | null; n: number; newest: string; title: string; sources: string }[];
    for (const r of rows) console.log(`${String(r.id).padStart(5)}  ${r.n} item(s)  ${r.sources.padEnd(15)} ${r.headline ?? r.title}`);
    break;
  }
  case "story": {
    const q = args.join(" ") || die("usage: story <id | url | text>");
    const id = findStory(db, q) ?? die(`no story matches "${q}"`);
    const s = getStory(db, id) ?? die(`no story ${id}`);
    const items = storyItems(db, id);
    console.log(`Story ${s.id}  (membership ${s.membership_version}, ${items.length} item(s))`);
    if (s.headline) {
      console.log(`\n${s.headline}${s.uncertain ? "  [UNCERTAIN]" : ""}\n${s.summary}\nWhy it matters: ${s.why_it_matters}`);
      console.log(`cited items: ${s.cited_item_ids}   enriched ${s.enriched_at} by ${s.enriched_model} for ${s.enriched_version}`);
      if (s.enriched_version !== s.membership_version) console.log("(stale: membership changed since enrichment)");
    } else console.log("(not enriched yet)");
    console.log("\nEvidence:");
    for (const it of items)
      console.log(
        `  #${it.id} ${sourceLabel(it)} ${short(it.published_at)} confidence ${it.confidence ?? "-"}\n` +
          `     ${it.title}\n     ${it.url}`,
      );
    break;
  }
  case "user": {
    if (args[0] !== "add" || !args[1]) die("usage: user add <name>");
    const u = ensureUser(db, args[1]!);
    console.log(`user ${u.id}: ${u.name}`);
    break;
  }
  case "users": {
    for (const u of listUsers(db)) console.log(`${u.id}  ${u.name}: ${userTopics(db, u.id).join(", ") || "(no topics)"}`);
    break;
  }
  case "follow":
  case "unfollow": {
    const u = user(args[0]);
    if (args.length < 2) die(`usage: ${cmd} <user> <topic>...`);
    for (const t of args.slice(1)) cmd === "follow" ? followTopic(db, u.id, t) : unfollowTopic(db, u.id, t);
    console.log(`${u.name} follows: ${userTopics(db, u.id).join(", ") || "(nothing)"}`);
    break;
  }
  case "digest": {
    const u = user(args[0]);
    if (flags.build) {
      const d = buildDigest(db, u.id);
      console.log(`Digest ${d.id} for ${u.name} (topics: ${userTopics(db, u.id).join(", ") || "none"})`);
      printDigest(d.entries);
    } else {
      const d = latestDigest(db, u.id) ?? die(`no digest yet for ${u.name}; run: digest ${u.name} --build`);
      console.log(`Digest ${d.id} for ${u.name}, built ${d.createdAt}`);
      printDigest(d.entries);
    }
    break;
  }
  case "run": {
    const which = args[0] ?? die("usage: run hn|github|rss|all");
    const d = localDispatcher(!!flags.enrich);
    const jobs = { hn: collectHn, github: collectGithub, rss: collectRss } as const;
    const names = which === "all" ? (Object.keys(jobs) as (keyof typeof jobs)[]) : [which as keyof typeof jobs];
    for (const n of names) {
      const job = jobs[n] ?? die(`unknown source ${n}`);
      console.log(`== ${n}`);
      try {
        console.log(JSON.stringify(await job(db, d, consoleLog), null, 2));
      } catch (err) {
        console.error(`${n} failed: ${(err as Error).message}`);
        process.exitCode = 1;
      }
    }
    break;
  }
  case "enrich": {
    const id = Number(args[0] ?? die("usage: enrich <storyId> [--force]"));
    const r = await enrichStory(db, id, anthropicEnricher(), { force: flags.force });
    console.log(JSON.stringify(r, null, 2));
    break;
  }
  case "add": {
    const url = flags.url ?? die("--url required");
    const title = flags.title ?? die("--title required");
    const source = flags.source ?? "manual";
    const canonical = canonicalizeUrl(url);
    const itemId = insertItem(db, {
      source, externalId: flags.id ?? canonical, url, canonicalUrl: canonical, title, publishedAt: new Date().toISOString(),
    });
    if (itemId === undefined) {
      console.log(`duplicate - already stored (canonical ${canonical})`);
      break;
    }
    normalizeItem(db, itemId);
    const a = assignStory(db, itemId);
    console.log(`stored item ${itemId} -> story ${a.storyId} (${a.joined ? `joined, confidence ${a.confidence}` : "new story"})`);
    break;
  }
  default:
    console.log(HELP);
    if (cmd && cmd !== "help") process.exitCode = 1;
}
