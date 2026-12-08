// Pure helpers for the Token Package key, order and management-key pages
// (portal) and the admin users view. No runtime imports, so node --test runs
// this file directly.

/** One family balance on a token key, as the key view sends it. */
export interface KeyFamilyLike {
  id: string;
  name: string;
  tokens_left: number;
  tokens_total: number;
  expires_at: string;
  active: boolean;
}

export interface KeyLike {
  name: string;
  display: string;
  disabled: boolean;
  active: boolean;
  families: KeyFamilyLike[] | null;
}

export const KEY_NAME_MAX = 80;
export const DISCOUNT_MAX = 90;
export const KEY_LIMIT_DEFAULT = 100;
export const KEY_LIMIT_MAX = 10000;
export const REASON_MAX = 500;
export const MANAGEMENT_KEY_MAX = 2;

/** The warning the management keys page and the Docs page open with. */
export const MANAGEMENT_KEY_WARNING =
  "This key spends your balance and creates keys. Store it like a password on your server, never in an agent config, a repo or browser code. It is shown once; if it is lost or leaked, rotate it.";

/** The package price after a percent discount, rounded up to the rupiah like the server. */
export function discountedIDR(normal: number, pct: number): number {
  if (!Number.isFinite(normal) || normal <= 0) return 0;
  const p = Math.min(DISCOUNT_MAX, Math.max(0, Math.trunc(pct || 0)));
  return Math.ceil((normal * (100 - p)) / 100);
}

/** A key's name for people: its own name, else its masked display. */
export function keyLabel(k: Pick<KeyLike, "name" | "display">): string {
  return k.name.trim() || k.display || "Unnamed key";
}

export type KeyStatus = "active" | "disabled" | "expired" | "empty";

/** Disabled wins over expiry; a key that never held a balance is "empty". */
export function keyStatus(k: KeyLike): KeyStatus {
  if (k.disabled) return "disabled";
  if ((k.families ?? []).length === 0) return "empty";
  return k.active ? "active" : "expired";
}

export const KEY_STATUS_LABEL: Record<KeyStatus, string> = {
  active: "Active",
  disabled: "Disabled",
  expired: "Expired",
  empty: "No balance",
};

export const KEY_STATUS_TONE: Record<KeyStatus, "success" | "danger" | "neutral" | "warning"> = {
  active: "success",
  disabled: "danger",
  expired: "neutral",
  empty: "warning",
};

/** Families with a running balance first, then by name. */
export function sortFamilies<T extends KeyFamilyLike>(families: T[] | null | undefined): T[] {
  return [...(families ?? [])].sort((a, b) => Number(b.active) - Number(a.active) || a.name.localeCompare(b.name));
}

/** Rename and new-key names: trimmed, at most 80 characters. Empty is allowed only where optional. */
export function keyNameError(name: string, required: boolean): string | null {
  const n = name.trim();
  if (!n) return required ? "Enter a name." : null;
  if (n.length > KEY_NAME_MAX) return `Use at most ${KEY_NAME_MAX} characters.`;
  return null;
}

/** USD micros as dollars with cents, for balance and balance-after figures. */
export function formatMicrosUSD(micros: number): string {
  const usd = (Number.isFinite(micros) ? micros : 0) / 1e6;
  return usd.toLocaleString("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 2 });
}

export const SOURCE_LABEL: Record<string, string> = { portal: "Portal", api: "API" };
export const PAY_METHOD_LABEL: Record<string, string> = { balance: "Balance", gateway: "Payment gateway" };

export function sourceLabel(v: string): string {
  return SOURCE_LABEL[v] ?? (v || "-");
}

export function payMethodLabel(v: string): string {
  return PAY_METHOD_LABEL[v] ?? (v || "-");
}

/**
 * The list endpoints are cursor paged. The array sits under the named field;
 * next_cursor is empty on the last page.
 */
export function readPage<T>(data: unknown, field: string): { items: T[]; next: string } {
  const obj = (data && typeof data === "object" ? data : {}) as Record<string, unknown>;
  const raw = Array.isArray(data) ? data : obj[field];
  const next = typeof obj.next_cursor === "string" ? obj.next_cursor : "";
  return { items: Array.isArray(raw) ? (raw as T[]) : [], next };
}

/**
 * Cursor paging as a stack: page n is fetched with cursors[n-1]. Next pushes
 * the cursor the current page returned; Previous pops.
 */
export function nextCursors(cursors: string[], next: string): string[] {
  return next ? [...cursors, next] : cursors;
}

export function prevCursors(cursors: string[]): string[] {
  return cursors.length > 1 ? cursors.slice(0, -1) : cursors;
}

/** What the person should do about a refused token action. */
export type ErrorAction = "topup" | "terms" | "keys" | "buy" | "retry" | "none";

export interface TokenErrorInfo {
  message: string;
  action: ErrorAction;
}

/**
 * Plain words for each stable error code of the token package endpoints.
 * Unknown codes fall back to the server's message.
 */
export function tokenErrorInfo(code: string | undefined, serverMessage = "", minGatewayIDR?: string): TokenErrorInfo {
  switch (code) {
    case "insufficient_balance":
      return { message: "Your balance is too low for this package. Top up your balance, or pay through the payment gateway.", action: "topup" };
    case "token_key_limit": {
      const n = serverMessage.match(/\d[\d.,]*/)?.[0];
      return {
        message: `You already hold the most token keys your account allows${n ? ` (${n})` : ""}. Top up one of your keys instead, or contact the admin to raise the limit.`,
        action: "keys",
      };
    }
    case "management_key_limit":
      return { message: "You already have 2 management keys, the most allowed. Delete or rotate one instead.", action: "none" };
    case "package_not_found":
      return { message: "That package is no longer for sale. Pick another one.", action: "buy" };
    case "key_not_found":
      return { message: "That key no longer exists. It may have been deleted. Refresh the list.", action: "keys" };
    case "token_key_disabled":
      return { message: "That token key is disabled, so it cannot be topped up. Enable it first, or buy a new key.", action: "keys" };
    case "payg_key_disabled":
      return { message: "Your AI PAYG key is disabled, so your balance cannot pay. Pay through the payment gateway, or ask the admin.", action: "none" };
    case "terms_not_accepted":
      return { message: "The token package terms were updated. Read them again, then tick the box to continue.", action: "terms" };
    case "not_on_sale":
      return { message: "Token packages are not on sale right now. Try again later.", action: "none" };
    case "idempotency_conflict":
      return { message: "This purchase clashed with an earlier attempt. Reload the page and try again.", action: "retry" };
    case "idempotency_key_required":
      return { message: "The purchase request was incomplete. Reload the page and try again.", action: "retry" };
    case "rate_unavailable":
      return { message: "The exchange rate is not available right now, so the balance cannot pay. Try again in a few minutes, or use the payment gateway.", action: "retry" };
    case "below_gateway_minimum":
      return {
        message: `This price is below the payment gateway minimum${minGatewayIDR ? ` of ${minGatewayIDR}` : ""}. Pay from your balance instead.`,
        action: "none",
      };
    case "acknowledgement_required":
      return { message: "Tick the box to confirm you will store the key safely.", action: "none" };
    case "family_not_on_sale":
      return { message: "That family is not on sale any more. Pick a package from another family.", action: "buy" };
    case "no_active_package":
      return { message: "Extra days need an active balance in their family on this key. Buy a tokens package of that family first.", action: "buy" };
    default:
      return { message: serverMessage || "Something went wrong. Try again.", action: "none" };
  }
}

/** Admin discount: whole percent 0..90 and a reason. */
export function discountError(value: string): string | null {
  const v = value.trim();
  if (!/^\d+$/.test(v)) return `Enter a whole number from 0 to ${DISCOUNT_MAX}.`;
  const n = Number(v);
  if (n > DISCOUNT_MAX) return `The most is ${DISCOUNT_MAX}%.`;
  return null;
}

/** Admin key limit: 0 means the default, else 1..10000. */
export function keyLimitError(value: string): string | null {
  const v = value.trim();
  if (!/^\d+$/.test(v)) return `Enter a whole number from 0 to ${KEY_LIMIT_MAX.toLocaleString("en-US")}.`;
  const n = Number(v);
  if (n > KEY_LIMIT_MAX) return `The most is ${KEY_LIMIT_MAX.toLocaleString("en-US")}.`;
  return null;
}

export function reasonError(reason: string): string | null {
  const r = reason.trim();
  if (!r) return "Write a reason. It is saved to the audit log.";
  if (r.length > REASON_MAX) return `Use at most ${REASON_MAX} characters.`;
  return null;
}

/** The limit that applies: a stored 0 means the default. */
export function effectiveKeyLimit(limit: number): number {
  return limit > 0 ? limit : KEY_LIMIT_DEFAULT;
}

/** "12 / 100 keys", marking the default. */
export function keyLimitLabel(used: number, limit: number): string {
  const eff = effectiveKeyLimit(limit);
  return `${used.toLocaleString("en-US")} / ${eff.toLocaleString("en-US")} keys${limit > 0 ? "" : " (default)"}`;
}
