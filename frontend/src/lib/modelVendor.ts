import { familySlug } from "./providerResolve.ts";

// Labels for model families, used when a chain has no display provider.
const FAMILY_LABELS: Record<string, string> = {
  anthropic: "Anthropic",
  openai: "OpenAI",
  gemini: "Google",
  deepseek: "DeepSeek",
  kimi: "Moonshot",
  qwen: "Qwen",
  minimax: "MiniMax",
  glm: "Z.ai",
  xai: "xAI",
  mistral: "Mistral",
  nvidia: "NVIDIA",
  perplexity: "Perplexity",
  qoder: "Qoder",
  "xiaomi-mimo": "Xiaomi",
  cohere: "Cohere",
};

interface VendorModel {
  name: string;
  provider_id?: string;
  provider?: string;
}

export interface VendorGroup<T> {
  id: string;
  label: string;
  models: T[];
}

// A chain groups under its display provider. "combo" means none was set, so
// the model name decides the family (gpt -> OpenAI, glm -> Z.ai).
export function vendorOf(m: VendorModel): { id: string; label: string } {
  if (m.provider_id && m.provider_id !== "combo") return { id: m.provider_id, label: m.provider || m.provider_id };
  const fam = familySlug(m.name);
  if (fam) return { id: fam, label: FAMILY_LABELS[fam] ?? fam };
  return { id: "other", label: "Other" };
}

/** Groups models by vendor: bigger groups first, "Other" last. */
export function groupByVendor<T extends VendorModel>(models: T[]): VendorGroup<T>[] {
  const map = new Map<string, VendorGroup<T>>();
  for (const m of models) {
    const vendor = vendorOf(m);
    const group = map.get(vendor.id) ?? { ...vendor, models: [] };
    group.models.push(m);
    map.set(vendor.id, group);
  }
  return [...map.values()].sort((a, b) => {
    if (a.id === "other") return 1;
    if (b.id === "other") return -1;
    return b.models.length - a.models.length || a.label.localeCompare(b.label);
  });
}
