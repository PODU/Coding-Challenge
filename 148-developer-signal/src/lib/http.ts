// Small fetch wrapper that sorts failures into "worth retrying" (network
// errors, timeouts, 429, 5xx) and "will fail the same way again" (other 4xx).
// Trigger.dev retries any thrown error; tasks turn non-retryable ones into
// AbortTaskRunError so a bad config doesn't burn through every attempt.

export class HttpError extends Error {
  constructor(
    message: string,
    readonly status: number | undefined,
    readonly retryable: boolean,
  ) {
    super(message);
    this.name = "HttpError";
  }
}

export const USER_AGENT = "developer-signal/1.0 (+https://codingchallenges.fyi)";
const TIMEOUT_MS = Number(process.env.HTTP_TIMEOUT_MS ?? 15000);

export async function request(url: string, init: RequestInit = {}): Promise<Response> {
  let res: Response;
  try {
    res = await fetch(url, {
      ...init,
      headers: { "User-Agent": USER_AGENT, ...(init.headers as Record<string, string>) },
      signal: init.signal ?? AbortSignal.timeout(TIMEOUT_MS),
    });
  } catch (err) {
    throw new HttpError(`GET ${url} failed: ${(err as Error).message}`, undefined, true);
  }
  if (res.ok || res.status === 304) return res;
  const retryable = res.status === 429 || res.status === 408 || res.status >= 500;
  const retryAfter = res.headers.get("retry-after");
  await res.body?.cancel();
  throw new HttpError(
    `GET ${url} -> HTTP ${res.status}${retryAfter ? ` (retry-after ${retryAfter})` : ""}`,
    res.status,
    retryable,
  );
}

export async function getJson<T>(url: string, headers?: Record<string, string>): Promise<T> {
  const res = await request(url, { headers: { Accept: "application/json", ...headers } });
  return (await res.json()) as T;
}
