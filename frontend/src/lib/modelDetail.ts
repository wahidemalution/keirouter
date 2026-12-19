// Formatting and state helpers for the model detail popup. Pure, so they run
// under node --test without a DOM.

import type { PublicModelDetail } from "./publicApi.ts";


const DASH = "–";

export function fmtPct(v: number | null, locale = "id-ID"): string {
  if (v == null) return DASH;
  return `${v.toLocaleString(locale, { maximumFractionDigits: 1 })}%`;
}

/** Input and output price per 1M token, e.g. "$0,0003 / $0,015". */
export function fmtPricePair(input: number | null, output: number | null, locale = "id-ID"): string {
  if (input == null || output == null) return DASH;
  const rate = (n: number) => `$${n.toLocaleString(locale, { maximumFractionDigits: 6 })}`;
  return `${rate(input)} / ${rate(output)}`;
}

export function fmtLatency(ms: number | null, locale = "id-ID"): string {
  if (ms == null) return DASH;
  return `${(ms / 1000).toLocaleString(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 })} ${locale === "en-US" ? "s" : "dtk"}`;
}

export function fmtTps(v: number | null, locale = "id-ID"): string {
  if (v == null) return DASH;
  return `${Math.round(v).toLocaleString(locale)} ${locale === "en-US" ? "tok/s" : "tok/dtk"}`;
}

export function agoLabel(asOf: string | null, now: number, locale = "id-ID"): string | null {
  if (!asOf) return null;
  const at = Date.parse(asOf);
  if (Number.isNaN(at)) return null;
  const secs = Math.max(0, Math.floor((now - at) / 1000));
  if (locale === "en-US") {
    const rtf = new Intl.RelativeTimeFormat(locale, { numeric: "always" });
    const relative = secs < 60 ? rtf.format(-secs, "second") : secs < 3600 ? rtf.format(-Math.floor(secs / 60), "minute") : rtf.format(-Math.floor(secs / 3600), "hour");
    return `Updated ${relative}`;
  }
  if (secs < 60) return `Diperbarui ${secs} detik lalu`;
  const mins = Math.floor(secs / 60);
  if (mins < 60) return `Diperbarui ${mins} menit lalu`;
  return `Diperbarui ${Math.floor(mins / 60)} jam lalu`;
}

/** The empty-book notice; only a trusted-only chain is missing trusted offers in particular. */
export function noOffersText(d: PublicModelDetail, locale = "id-ID"): string {
  if (locale === "en-US") return d.offer_trust ? "No offers available right now" : "No trusted offers available right now";
  return d.offer_trust ? "Belum ada penawaran saat ini" : "Belum ada penawaran trusted saat ini";
}

export function detailState(d: PublicModelDetail): "unavailable" | "no-offers" | "ok" {
  // An empty book is a real answer, not a missing source.
  if (d.offer_count === 0) return "no-offers";
  if (d.best == null && d.performance == null) return "unavailable";
  return "ok";
}
