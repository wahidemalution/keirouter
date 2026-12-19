// Options, prices and wording for the portal "Buat Gambar" page. The option
// lists match what the server accepts per image family.

import { formatImagePrice } from "../components/chains/chainUtils.ts";

export interface FamilyOptions {
  sizes?: string[];
  aspectRatios?: string[];
  resolutions?: string[];
}

const FAMILY_OPTIONS: Record<string, FamilyOptions> = {
  "gpt-image": { sizes: ["1024x1024", "1536x1024", "1024x1536", "auto"] },
  "grok-imagine": {
    aspectRatios: ["1:1", "16:9", "9:16", "4:3", "3:4", "3:2", "2:3", "21:9"],
    resolutions: ["1k", "2k"],
  },
  "gemini-image": { aspectRatios: ["1:1", "16:9", "9:16", "4:3", "3:4"] },
};

export function optionsForFamily(family: string): FamilyOptions {
  return FAMILY_OPTIONS[family] ?? {};
}

export const FAMILY_LABELS: Record<string, string> = {
  "gpt-image": "GPT Image",
  "grok-imagine": "Grok Imagine",
  "gemini-image": "Gemini Image",
};

/**
 * Resolutions a model can make. grok-imagine offers 2K only when the server
 * sent a 2K price; without one a 2K image cannot be billed.
 */
export function resolutionsFor(model: { family: string; price_2k_micro?: number }): string[] | undefined {
  const all = optionsForFamily(model.family).resolutions;
  if (!all) return undefined;
  return model.price_2k_micro ? all : all.filter((r) => r !== "2k");
}

/**
 * The per-image price the page shows and sends as expected_price_micro: the
 * 2K price for a 2K image, else the standard price. 0 when 2K has no price.
 */
export function unitPriceMicro(priceMicro: number, price2kMicro: number, resolution: string): number {
  return resolution.toLowerCase() === "2k" ? price2kMicro : priceMicro;
}

/** Price of n images at unitPriceMicro. */
export function totalPriceMicro(priceMicro: number, price2kMicro: number, resolution: string, n: number): number {
  return unitPriceMicro(priceMicro, price2kMicro, resolution) * n;
}

/** Micro-USD as "$0,0084", formatted like the admin chain editor's prices. */
export function formatImagePriceMicro(micro: number): string {
  return formatImagePrice(micro / 1_000_000);
}

/** Time left before a finished job's images are removed. */
export function deletesIn(expiresAt: string | null | undefined, now: number = Date.now(), language: "id" | "en" = "id"): string {
  if (!expiresAt) return "";
  const ms = Date.parse(expiresAt) - now;
  if (!Number.isFinite(ms) || ms <= 0) return language === "en" ? "deleting shortly" : "segera dihapus";
  const hours = Math.floor(ms / 3_600_000);
  if (hours >= 1) return language === "en" ? `deletes in ${hours} hour${hours === 1 ? "" : "s"}` : `dihapus dalam ${hours} jam`;
  const minutes = Math.max(1, Math.floor(ms / 60_000));
  return language === "en" ? `deletes in ${minutes} minute${minutes === 1 ? "" : "s"}` : `dihapus dalam ${minutes} menit`;
}

const ALT_MAX = 120;

export function imageAlt(prompt: string): string {
  const p = prompt.trim().replace(/\s+/g, " ");
  return p.length > ALT_MAX ? `${p.slice(0, ALT_MAX).trimEnd()}…` : p;
}

const ERROR_TEXT: Record<string, string> = {
  empty_prompt: "Tulis prompt terlebih dahulu.",
  prompt_too_long: "Prompt terlalu panjang. Maksimal 4000 karakter.",
  invalid_n: "Jumlah gambar harus 1 sampai 4.",
  invalid_size: "Ukuran ini tidak didukung model yang dipilih.",
  invalid_resolution: "Resolusi ini tidak didukung model yang dipilih.",
  invalid_aspect_ratio: "Rasio aspek ini tidak didukung model yang dipilih.",
  chain_required: "Pilih model terlebih dahulu.",
  insufficient_balance: "Saldo PAYG tidak cukup. Dibutuhkan minimal $0,05 tersisa ditambah harga gambar.",
  key_disabled: "API key Anda sedang dinonaktifkan. Hubungi admin.",
  model_not_available: "Model ini tidak lagi tersedia untuk akun Anda. Pilih model lain.",
  too_many_active: "Masih ada 2 job yang berjalan. Tunggu salah satunya selesai, lalu coba lagi.",
  queue_full: "Antrean sedang penuh. Coba lagi dalam beberapa menit.",
  image_generation_unavailable: "Pembuatan gambar sedang tidak tersedia. Coba lagi nanti.",
  job_active: "Job ini masih berjalan dan belum bisa dihapus.",
  request_too_large: "Permintaan terlalu besar. Persingkat prompt Anda.",
  price_changed: "Harga berubah, silakan cek lagi lalu buat ulang.",
};

/** User-facing sentence for an error code from the image endpoints. */
const ERROR_TEXT_EN: Record<string, string> = {
  empty_prompt: "Write a prompt to get started.",
  prompt_too_long: "Your prompt is too long. Maximum 4,000 characters.",
  invalid_n: "Choose between 1 and 4 images.",
  invalid_size: "The selected model does not support this size.",
  invalid_resolution: "The selected model does not support this resolution.",
  invalid_aspect_ratio: "The selected model does not support this aspect ratio.",
  chain_required: "Choose a model first.",
  insufficient_balance: "Insufficient PAYG credit. You need at least $0.05 remaining in addition to the image price.",
  key_disabled: "Your API key is disabled. Contact an administrator.",
  model_not_available: "This model is no longer available to your account. Choose another model.",
  too_many_active: "Two jobs are already running. Wait until one finishes, then try again.",
  queue_full: "The queue is full. Try again in a few minutes.",
  image_generation_unavailable: "Image generation is currently unavailable. Try again later.",
  job_active: "This job is still running and cannot be deleted yet.",
  request_too_large: "The request is too large. Shorten your prompt.",
  price_changed: "The price has changed. Check the updated price and generate again.",
};

export function imageErrorText(code: string | undefined, fallback: string, language: "id" | "en" = "id"): string {
  return (code && (language === "en" ? ERROR_TEXT_EN : ERROR_TEXT)[code]) || fallback;
}
