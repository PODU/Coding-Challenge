// LLM enrichment for a story: headline, neutral summary, why-it-matters,
// and the item ids the model relied on. Runs once per membership version.
import Anthropic from "@anthropic-ai/sdk";
import { betaZodOutputFormat } from "@anthropic-ai/sdk/helpers/beta/zod";
import { z } from "zod";
import { config } from "./config.js";
import { type DB, getStory, nowIso, storyItems } from "./db.js";
import { membershipVersion, sourceLabel } from "./cluster.js";

export const EnrichmentSchema = z.object({
  headline: z.string().describe("Neutral headline, at most 90 characters"),
  summary: z.string().describe("Neutral summary of 2 to 4 sentences, using only facts in the supplied items"),
  why_it_matters: z.string().describe("One sentence on why a software engineer might care"),
  cited_item_ids: z.array(z.number().int()).describe("Ids of the supplied items that support the text"),
  uncertain: z.boolean().describe("True when the items do not support a confident summary"),
  uncertain_reason: z.string().nullable().describe("What is unclear, or null"),
});
export type Enrichment = z.infer<typeof EnrichmentSchema>;

export interface EnrichInputItem {
  id: number;
  source: string;
  title: string;
  url: string;
  published_at: string;
  summary: string | null;
}

/** Anything that turns items into an Enrichment. Swappable for tests. */
export type Enricher = (items: EnrichInputItem[]) => Promise<{ enrichment: Enrichment; model: string }>;

const SYSTEM = `You write entries for a developer news digest.
You receive a story made of one or more source items, each with a numeric id.
Rules:
- Use only facts stated in the supplied items. Do not add outside knowledge, numbers, dates or names.
- cited_item_ids may contain only ids from the supplied items, and only items you actually used.
- If the items conflict, are too thin to say what happened, or you would have to guess, set uncertain to true,
  say why in uncertain_reason, and keep the summary to what the items do say. Never invent a claim to fill a gap.
- Neutral tone: no hype, no marketing language.`;

export function anthropicEnricher(client = new Anthropic(), model = config.llmModel): Enricher {
  return async (items) => {
    const response = await client.beta.messages.parse({
      model,
      max_tokens: 4000,
      // Low effort is enough for a short structured summary.
      output_config: { effort: "low", format: betaZodOutputFormat(EnrichmentSchema) },
      // On a safety-classifier decline, the API re-runs the request on a fallback model.
      betas: ["server-side-fallback-2026-07-01"],
      fallbacks: "default",
      system: SYSTEM,
      messages: [{ role: "user", content: `Story items (JSON):\n${JSON.stringify(items, null, 2)}` }],
    });
    if (response.stop_reason === "refusal") throw new Error(`model refused to summarise story items`);
    if (!response.parsed_output) throw new Error(`no structured output (stop_reason: ${response.stop_reason})`);
    return { enrichment: response.parsed_output, model: response.model };
  };
}

export interface EnrichResult {
  storyId: number;
  status: "enriched" | "skipped";
  reason?: string;
  version: string;
  enrichment?: Enrichment;
  droppedCitations?: number[];
}

/**
 * Enriches a story unless it was already enriched for its current set of
 * items. Citations outside the supplied ids are dropped and mark the result
 * uncertain, so nothing unsupported is stored as cited.
 */
export async function enrichStory(db: DB, storyId: number, enricher: Enricher, opts: { force?: boolean } = {}): Promise<EnrichResult> {
  const story = getStory(db, storyId);
  if (!story) throw new Error(`story ${storyId} not found`);
  const items = storyItems(db, storyId);
  if (items.length === 0) throw new Error(`story ${storyId} has no items`);
  const version = membershipVersion(items.map((i) => i.id));
  if (!opts.force && story.enriched_version === version)
    return { storyId, status: "skipped", reason: `already enriched for membership ${version}`, version };

  const input: EnrichInputItem[] = items.map((i) => ({
    id: i.id,
    source: sourceLabel(i),
    title: i.title,
    url: i.url,
    published_at: i.published_at,
    summary: i.summary,
  }));
  const { enrichment, model } = await enricher(input);

  const supplied = new Set(input.map((i) => i.id));
  const cited = [...new Set(enrichment.cited_item_ids)].filter((id) => supplied.has(id));
  const dropped = enrichment.cited_item_ids.filter((id) => !supplied.has(id));
  const result: Enrichment = {
    ...enrichment,
    cited_item_ids: cited,
    uncertain: enrichment.uncertain || dropped.length > 0 || cited.length === 0,
    uncertain_reason:
      enrichment.uncertain_reason ??
      (dropped.length ? `model cited unknown ids ${dropped.join(", ")}` : cited.length === 0 ? "no citations" : null),
  };

  db.prepare(
    `UPDATE stories SET headline = ?, summary = ?, why_it_matters = ?, cited_item_ids = ?, uncertain = ?,
       enriched_version = ?, enriched_at = ?, enriched_model = ? WHERE id = ?`,
  ).run(
    result.headline, result.summary, result.why_it_matters, JSON.stringify(cited), result.uncertain ? 1 : 0,
    version, nowIso(), model, storyId,
  );
  return { storyId, status: "enriched", version, enrichment: result, droppedCitations: dropped.length ? dropped : undefined };
}
