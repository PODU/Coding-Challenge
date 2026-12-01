// Daily personalised digests: one child run per user.
import { idempotencyKeys, logger, schedules, task } from "@trigger.dev/sdk";
import { getDb, listUsers } from "../lib/db.js";
import { buildDigest } from "../lib/rank.js";

export const buildDigestTask = task({
  id: "build-digest",
  run: async (payload: { userId: number }) => {
    const d = buildDigest(getDb(), payload.userId);
    logger.info("digest built", { digestId: d.id, entries: d.entries.length });
    return {
      digestId: d.id,
      top: d.entries.map((e, i) => ({
        rank: i + 1,
        score: e.score,
        headline: e.headline,
        topics: e.matchedTopics,
        parts: { relevance: e.relevance, recency: e.recency, diversity: e.diversity },
      })),
    };
  },
});

export const dailyDigestTask = schedules.task({
  id: "daily-digest",
  cron: "0 7 * * *", // 07:00 UTC
  run: async (payload) => {
    const users = listUsers(getDb());
    const day = payload.timestamp.toISOString().slice(0, 10);
    if (users.length === 0) return { users: 0 };
    await buildDigestTask.batchTrigger(
      await Promise.all(
        users.map(async (u) => ({
          payload: { userId: u.id },
          options: {
            // At most one scheduled digest per user per day.
            idempotencyKey: await idempotencyKeys.create(["digest", String(u.id), day], { scope: "global" }),
            tags: [`user:${u.id}`],
          },
        })),
      ),
    );
    return { users: users.length, day };
  },
});
