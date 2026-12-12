import { getSession } from "./session";
import { apiClient, pluginPath } from "../api/client";

export interface PriceRow {
  input_price_per_million: number | null;
  output_price_per_million: number | null;
  cache_read_price_per_million: number | null;
}
export type PriceTable = Map<string, PriceRow>;
const perMillion = (v: unknown): number | null =>
  typeof v === "number" && Number.isFinite(v) && v >= 0 ? v * 1_000_000 : null;
export function parseLiteLLM(raw: Record<string, unknown>): PriceTable {
  const table: PriceTable = new Map();
  for (const [key, value] of Object.entries(raw)) {
    if (key === "sample_spec" || !value || typeof value !== "object") continue;
    const e = value as Record<string, unknown>;
    table.set(key.toLowerCase(), {
      input_price_per_million: perMillion(e.input_cost_per_token),
      output_price_per_million: perMillion(e.output_cost_per_token),
      cache_read_price_per_million: perMillion(e.cache_read_input_token_cost),
    });
  }
  return table;
}
let cached: { session: ReturnType<typeof getSession>; expires: number; request: Promise<PriceTable | null> } | null = null;
export function getPriceTable(): Promise<PriceTable | null> {
 const session=getSession();
 if(cached && cached.session===session && Date.now()<cached.expires) return cached.request;
 const request=(async()=>{
  try { const {data}=await apiClient().get(pluginPath("/prices"));return parseLiteLLM(data.models ?? {}); }
  catch { cached=null;return null; }
 })();
 cached={session,expires:Date.now()+60_000,request};
 return request;
}
const QUALIFIER_SUFFIXES = new Set(["xhigh", "high", "medium", "low", "max", "tiered", "sonar"]);

export function lookupPrice(table: PriceTable | null, model: string, provider = ""): PriceRow | null {
  if (!table) return null;
  let m = model.trim().toLowerCase();
  let p = provider.trim().toLowerCase();
  const agClaude = p === "antigravity" && m.startsWith("claude-");
  if (p === "codex") p = "openai";
  else if (p === "claude") p = "anthropic";
  else if (p === "antigravity" || p === "gemini-cli" || p === "aistudio" || p === "google") p = "gemini";

  const find = (name: string): PriceRow | null =>
    (p ? table.get(p + "/" + name) : undefined) ?? table.get(name) ??
    (agClaude ? table.get("anthropic/" + name) : undefined) ?? null;

  const exact = find(m);
  if (exact) return exact;

  // Mirror backend pricing.go: strip CPA thinking suffix in parentheses.
  const open = m.lastIndexOf("(");
  if (open > 0 && m.endsWith(")")) {
    m = m.slice(0, open);
    const hit = find(m);
    if (hit) return hit;
  }

  // Mirror backend pricing.go: strip stacked effort/variant qualifiers.
  for (;;) {
    const dash = m.lastIndexOf("-");
    if (dash <= 0 || !QUALIFIER_SUFFIXES.has(m.slice(dash + 1))) return null;
    m = m.slice(0, dash);
    const hit = find(m);
    if (hit) return hit;
  }
}
export const formatPrice = (price: number | null | undefined): string =>
  price == null ? "Unknown" : "$" + price.toLocaleString("en-US", { maximumFractionDigits: 6 });
