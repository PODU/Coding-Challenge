// A fake Hacker News API for Steps 4 and 5.
//
//   npm run flaky-server -- [--port 4010] [--fail 3] [--status 500|429] [--items 80]
//
// The first --fail requests get --status (429 responses carry Retry-After);
// after that it serves --items stories. Point the collector at it with
// HN_API_BASE=http://localhost:4010 (and HN_LIMIT >= --items for Step 5).
import { createServer } from "node:http";
import { parseArgs } from "node:util";

const { values } = parseArgs({
  options: {
    port: { type: "string", default: "4010" },
    fail: { type: "string", default: "3" },
    status: { type: "string", default: "500" },
    items: { type: "string", default: "80" },
  },
});

let failuresLeft = Number(values.fail);
const status = Number(values.status);
const count = Number(values.items);
const base = 90_000_000; // well away from real HN ids
// Pseudo-words keep fake titles from all clustering into one story.
const syl = ["ka", "zo", "mi", "tru", "vel", "pon", "dra", "shi", "lux", "ber", "qua", "nim"];
const word = (n: number) => syl[n % 12]! + syl[Math.floor(n / 12) % 12]! + syl[Math.floor(n / 144) % 12]!;
const topics = ["TypeScript", "PostgreSQL", "Rust", "Kubernetes", "distributed systems", "WebAssembly", "SQLite", "Go"];

const server = createServer((req, res) => {
  const url = req.url ?? "/";
  const stamp = new Date().toISOString().slice(11, 19);
  if (failuresLeft > 0) {
    failuresLeft--;
    console.log(`${stamp} ${url} -> ${status} (${failuresLeft} failures left)`);
    res.writeHead(status, status === 429 ? { "Retry-After": "2" } : {});
    return res.end(status === 429 ? "rate limited" : "internal error");
  }
  console.log(`${stamp} ${url} -> 200`);
  res.setHeader("Content-Type", "application/json");
  if (url.startsWith("/newstories.json"))
    return res.end(JSON.stringify(Array.from({ length: count }, (_, i) => base + count - i)));
  const m = url.match(/^\/item\/(\d+)\.json/);
  if (m) {
    const id = Number(m[1]);
    const n = id - base;
    const topic = topics[n % topics.length];
    return res.end(
      JSON.stringify({
        id, type: "story", by: "fake", time: Math.floor(Date.now() / 1000) - n * 60,
        title: `${word(n * 7 + 3)} ${word(n * 13 + 5)} brings ${word(n)} to ${topic}`,
        url: `https://example.com/fake/${n}?utm_source=hn`, score: n, descendants: 0,
      }),
    );
  }
  res.writeHead(404).end("not found");
});

server.listen(Number(values.port), () =>
  console.log(`fake HN API on http://localhost:${values.port}: first ${values.fail} requests -> ${status}, then ${count} stories`),
);
