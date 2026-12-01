// URL canonicalisation: the same article reached with different tracking
// parameters (or trivially different spellings) maps to one string.

const TRACKING_PARAMS = new Set([
  "ref", "ref_src", "ref_url",
  "fbclid", "gclid", "dclid", "msclkid", "yclid", "mc_cid", "mc_eid",
  "igshid", "_hsenc", "_hsmi", "mkt_tok", "s_kwcid", "spm",
]);

const isTracking = (name: string) => {
  const n = name.toLowerCase();
  return n.startsWith("utm_") || TRACKING_PARAMS.has(n);
};

/**
 * - lower-cases scheme and host, drops "www." and default ports
 * - removes tracking query params (utm_*, ref, fbclid, ...)
 * - sorts the remaining params, drops the fragment and a trailing slash
 * Unparseable input is returned trimmed, unchanged.
 */
export function canonicalizeUrl(raw: string): string {
  let u: URL;
  try {
    u = new URL(raw.trim());
  } catch {
    return raw.trim();
  }
  if (u.protocol !== "http:" && u.protocol !== "https:") return u.toString();
  u.protocol = "https:";
  u.hostname = u.hostname.toLowerCase().replace(/^www\./, "");
  if (u.port === "80" || u.port === "443") u.port = "";
  u.hash = "";

  const kept = [...u.searchParams.entries()].filter(([k]) => !isTracking(k));
  kept.sort(([a, av], [b, bv]) => (a === b ? av.localeCompare(bv) : a.localeCompare(b)));
  u.search = "";
  for (const [k, v] of kept) u.searchParams.append(k, v);

  // "https://x.com/a/" and "https://x.com/a" are the same page; the bare origin keeps its "/".
  if (u.pathname.length > 1) u.pathname = u.pathname.replace(/\/+$/, "");
  return u.toString();
}

/** "owner/repo" for github.com URLs, else undefined. */
export function githubRepo(url: string): string | undefined {
  try {
    const u = new URL(url);
    if (u.hostname.replace(/^www\./, "") !== "github.com") return undefined;
    const [owner, repo] = u.pathname.split("/").filter(Boolean);
    return owner && repo ? `${owner}/${repo}`.toLowerCase() : undefined;
  } catch {
    return undefined;
  }
}

export function hostOf(url: string): string {
  try {
    return new URL(url).hostname.replace(/^www\./, "");
  } catch {
    return "";
  }
}
