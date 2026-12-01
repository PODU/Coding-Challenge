// Child tasks: one run per item.
import Anthropic from "@anthropic-ai/sdk";
import { AbortTaskRunError, idempotencyKeys, logger, task } from "@trigger.dev/sdk";
import { getDb } from "../lib/db.js";
import { anthropicEnricher, enrichStory } from "../lib/enrich.js";
import { type Dispatcher, processItem, storeHnItem } from "../lib/pipeline.js";
import { chunk, collectorRetry, failFastOnPermanent, hnApi, itemKey, llmApi, normalizeQueue } from "./shared.js";

/** The Trigger.dev Dispatcher: every fan-out is a batch of child runs. */
export const dispatcher: Dispatcher = {
  async hnItems(ids) {
    for (const part of chunk(ids, 500)) {
      const runs = await Promise.all(
        part.map(async (id) => ({
          payload: { id },
          options: { idempotencyKey: await itemKey("hn", String(id)), tags: ["source:hn", `hn:${id}`] },
        })),
      );
      await hnItem.batchTrigger(runs);
    }
  },
  async normalize(items) {
    for (const part of chunk(items, 500)) {
      const runs = await Promise.all(
        part.map(async (it) => ({
          payload: it,
          options: {
            idempotencyKey: await itemKey(it.source, it.externalId),
            tags: [`source:${it.source}`, `item:${it.itemId}`],
          },
        })),
      );
      await normalizeItemTask.batchTrigger(runs);
    }
  },
  async enrich(storyId, version) {
    // One enrichment per (story, membership). A new member changes the version.
    const idempotencyKey = await idempotencyKeys.create(["story", String(storyId), version], { scope: "global" });
    await enrichStoryTask.trigger({ storyId }, { idempotencyKey, tags: [`story:${storyId}`, "stage:enrich"] });
  },
};

/** Fetches one HN story and stores it. Shares the hn-api queue with collect-hn. */
export const hnItem = task({
  id: "hn-item",
  queue: hnApi,
  retry: collectorRetry,
  run: async (payload: { id: number }) => failFastOnPermanent(() => storeHnItem(getDb(), dispatcher, payload.id)),
});

/** Normalises one stored item and places it in a story. */
export const normalizeItemTask = task({
  id: "normalize-item",
  queue: normalizeQueue,
  retry: { maxAttempts: 3, factor: 2, minTimeoutInMs: 500, maxTimeoutInMs: 5_000 },
  run: async (payload: { itemId: number; source: string; externalId: string }) => {
    const a = await processItem(getDb(), dispatcher, payload.itemId);
    logger.info(a.joined ? "joined story" : "new story", { ...a });
    return a;
  },
});

/** Summarises a story with the LLM. Skips when its membership hasn't changed. */
export const enrichStoryTask = task({
  id: "enrich-story",
  queue: llmApi,
  retry: { maxAttempts: 4, factor: 2, minTimeoutInMs: 5_000, maxTimeoutInMs: 60_000, randomize: true },
  run: async (payload: { storyId: number; force?: boolean }) => {
    // SDK retries off: Trigger.dev owns retrying so every attempt shows in the dashboard.
    const enricher = anthropicEnricher(new Anthropic({ maxRetries: 0 }));
    try {
      const res = await enrichStory(getDb(), payload.storyId, enricher, { force: payload.force });
      if (res.status === "skipped") logger.info("enrichment skipped", { ...res });
      return res;
    } catch (err) {
      // A bad model name or key fails the same way every time.
      if (
        err instanceof Anthropic.NotFoundError ||
        err instanceof Anthropic.BadRequestError ||
        err instanceof Anthropic.AuthenticationError ||
        err instanceof Anthropic.PermissionDeniedError
      )
        throw new AbortTaskRunError(`${err.name}: ${err.message}`);
      throw err;
    }
  },
});
