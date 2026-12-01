// Text features used for normalisation, clustering and topic matching.

const STOPWORDS = new Set(
  (
    "a an and are as at be by for from has have how i in into is it its new of on or our that the this to " +
    "was we what when where which who why will with you your vs via just now get gets got using use used " +
    "can more than about after before over out up all any not no do does did make makes made show hn ask " +
    "tell launch launched release released releases announcing introducing today week part one two three " +
    "my me they their there here been being were also into should could would"
  ).split(" "),
);

/** Lower-case, fold "Next.js" -> "nextjs", "C++" -> "c++", drop other punctuation. */
export function normalizeTitle(title: string): string {
  return title
    .normalize("NFKC")
    .toLowerCase()
    .replace(/[“”‘’]/g, "'")
    .replace(/\b([a-z0-9]+)\.(js|ts|io|net|rs|py)\b/g, "$1$2")
    .replace(/[^\p{L}\p{N}+#.\s-]/gu, " ")
    .replace(/\s+/g, " ")
    .trim();
}

/** Very light stemming so "builds"/"build" and "caching"/"cache" meet. */
function stem(w: string): string {
  if (w.length > 5 && w.endsWith("ing")) return w.slice(0, -3);
  if (w.length > 4 && w.endsWith("ies")) return `${w.slice(0, -3)}y`;
  if (w.length > 3 && w.endsWith("s") && !w.endsWith("ss") && !w.endsWith("us")) return w.slice(0, -1);
  return w;
}

/** Content words: no stopwords, no pure numbers/versions, length >= 2. */
export function keywords(text: string): string[] {
  const out = new Set<string>();
  for (let w of normalizeTitle(text).split(/[\s/-]+/)) {
    w = w.replace(/^[.#]+|[.]+$/g, "");
    if (w.length < 2 || STOPWORDS.has(w) || /^v?\d[\d.]*$/.test(w)) continue;
    out.add(stem(w));
  }
  return [...out];
}

/** Version mentions reduced to major.minor: "v15.2.0" and "15.2" -> "15.2". */
export function versions(text: string): string[] {
  const out = new Set<string>();
  for (const m of text.matchAll(/(?<![\w.])v?(\d{1,4})\.(\d{1,4})(?:\.\d+)?(?:-[\w.]+)?(?![\w])/gi))
    out.add(`${Number(m[1])}.${Number(m[2])}`);
  return [...out];
}

/** Project names: repo names from GitHub URLs/metadata, folded like keywords. */
export function projectToken(repo: string): string {
  const name = repo.split("/").pop() ?? repo;
  return keywords(name).join("") || name.toLowerCase();
}

/** Weighted Jaccard: sum of weights of shared words / sum over the union. */
export function jaccard<T>(a: Iterable<T>, b: Iterable<T>, weight: (x: T) => number = () => 1): number {
  const A = new Set(a);
  const B = new Set(b);
  if (A.size === 0 || B.size === 0) return 0;
  let inter = 0;
  let union = 0;
  for (const x of new Set([...A, ...B])) {
    const w = weight(x);
    union += w;
    if (A.has(x) && B.has(x)) inter += w;
  }
  return union === 0 ? 0 : inter / union;
}

/**
 * Inverse document frequency over a set of keyword lists, floored at 1 so a
 * word every item shares (a blog's own brand name) still counts a little.
 */
export function idf(docs: string[][]): (w: string) => number {
  const df = new Map<string, number>();
  for (const d of docs) for (const w of new Set(d)) df.set(w, (df.get(w) ?? 0) + 1);
  const n = docs.length;
  return (w) => 1 + Math.log((n + 1) / ((df.get(w) ?? 0) + 1));
}
