// Queues, retry policies and the Trigger.dev implementation of Dispatcher.
// Not a task file itself, but it lives in src/trigger so the queues are
// registered with the tasks that use them.
import { AbortTaskRunError, idempotencyKeys, logger, queue, type RetryOptions } from "@trigger.dev/sdk";
import { HttpError } from "../lib/http.js";
import type { Log } from "../lib/pipeline.js";

// One queue per external API. Every task that calls an API runs on that API's
// queue, so collectors and their children together never exceed the limit.
export const hnApi = queue({ name: "hn-api", concurrencyLimit: 5 });
export const githubApi = queue({ name: "github-api", concurrencyLimit: 2 });
export const feedsQueue = queue({ name: "rss-feeds", concurrencyLimit: 2 });
export const llmApi = queue({ name: "llm-api", concurrencyLimit: 3 });
// Local DB work only; limited to keep SQLite write contention sane.
export const normalizeQueue = queue({ name: "normalize", concurrencyLimit: 10 });

/** Exponential backoff for collectors: 2s, 4s, 8s, 16s (+ jitter), 5 attempts. */
export const collectorRetry: RetryOptions = {
  maxAttempts: 5,
  factor: 2,
  minTimeoutInMs: 2_000,
  maxTimeoutInMs: 60_000,
  randomize: true,
};

export const triggerLog: Log = {
  info: (m, d) => logger.info(m, d),
  warn: (m, d) => logger.warn(m, d),
};

/** Same input, same key, for every run that processes this item. */
export const itemKey = (source: string, externalId: string) =>
  idempotencyKeys.create([source, externalId], { scope: "global" });

/** Retrying a 404 or 401 won't help: fail the run now instead of using up attempts. */
export async function failFastOnPermanent<T>(fn: () => Promise<T>): Promise<T> {
  try {
    return await fn();
  } catch (err) {
    if (err instanceof HttpError && !err.retryable) throw new AbortTaskRunError(err.message);
    throw err;
  }
}

export function chunk<T>(xs: T[], n: number): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < xs.length; i += n) out.push(xs.slice(i, i + n));
  return out;
}
