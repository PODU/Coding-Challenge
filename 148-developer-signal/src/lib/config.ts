// Runtime configuration. Everything can be overridden with environment
// variables (put them in .env for `trigger dev`).

const list = (v: string | undefined, fallback: string[]) =>
  v ? v.split(",").map((s) => s.trim()).filter(Boolean) : fallback;

export const config = {
  hnApiBase: process.env.HN_API_BASE ?? "https://hacker-news.firebaseio.com/v0",
  /** How many of the newest HN story ids each run looks at. */
  hnLimit: Number(process.env.HN_LIMIT ?? 60),

  githubApiBase: process.env.GITHUB_API_BASE ?? "https://api.github.com",
  githubToken: process.env.GITHUB_TOKEN,
  githubRepos: list(process.env.GITHUB_REPOS, ["vercel/next.js", "triggerdotdev/trigger.dev", "nodejs/node"]),

  rssFeeds: list(process.env.RSS_FEEDS, [
    "https://blog.cloudflare.com/rss/",
    "https://github.blog/engineering/feed/",
    "https://netflixtechblog.com/feed",
    "https://nextjs.org/feed.xml",
    "https://vercel.com/atom",
  ]),

  /** Minimum similarity for an item to join an existing story. */
  clusterThreshold: Number(process.env.CLUSTER_THRESHOLD ?? 0.55),
  /** Only stories touched within this window are merge candidates. */
  clusterWindowDays: Number(process.env.CLUSTER_WINDOW_DAYS ?? 14),

  /** Automatic enrichment only for stories with at least this many items. */
  enrichMinItems: Number(process.env.ENRICH_MIN_ITEMS ?? 2),
  llmModel: process.env.LLM_MODEL ?? "claude-opus-5-5",

  digestSize: Number(process.env.DIGEST_SIZE ?? 10),
  digestWindowHours: Number(process.env.DIGEST_WINDOW_HOURS ?? 72),
};
