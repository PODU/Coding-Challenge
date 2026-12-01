// Scheduled collectors. Each is independent: its own schedule, queue and
// retry policy, so one source failing never touches the others.
import { schedules, tags } from "@trigger.dev/sdk";
import { getDb } from "../lib/db.js";
import { collectGithub, collectHn, collectRss } from "../lib/pipeline.js";
import { dispatcher } from "./items.js";
import { collectorRetry, failFastOnPermanent, feedsQueue, githubApi, hnApi, triggerLog } from "./shared.js";

export const collectHnTask = schedules.task({
  id: "collect-hn",
  cron: "0 * * * *", // hourly, UTC
  queue: hnApi,
  retry: collectorRetry,
  run: async () => {
    await tags.add("source:hn");
    return failFastOnPermanent(() => collectHn(getDb(), dispatcher, triggerLog));
  },
});

export const collectGithubTask = schedules.task({
  id: "collect-github",
  cron: "15 */2 * * *", // every two hours
  queue: githubApi,
  retry: collectorRetry,
  run: async () => {
    await tags.add("source:github");
    return collectGithub(getDb(), dispatcher, triggerLog);
  },
});

export const collectRssTask = schedules.task({
  id: "collect-rss",
  cron: "30 */3 * * *", // every three hours
  queue: feedsQueue,
  retry: collectorRetry,
  run: async () => {
    await tags.add("source:rss");
    return collectRss(getDb(), dispatcher, triggerLog);
  },
});
