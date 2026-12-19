import type { PublicLanguage } from "./publicLanguage.ts";
import { sanitizeHtml } from "./sanitizeHtml.ts";

/** Scroll speed in pixels a second. */
const SPEED = 50;

/** The text of a notification's HTML, on one line. For display as text only. */
export function htmlToText(html: string): string {
  return sanitizeHtml(html)
    .replace(/<br>/g, " ")
    .replace(/<[^>]*>/g, "")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    // Last, so an escaped "&amp;lt;" does not turn into "<".
    .replace(/&amp;/g, "&")
    .replace(/\s+/g, " ")
    .trim();
}

/** At most `max` characters, cut between words where there is a space. */
export function clipText(text: string, max: number): string {
  if (text.length <= max) return text;
  const cut = text.slice(0, max - 1);
  const space = text[max - 1] === " " ? cut.length : cut.lastIndexOf(" ");
  return `${(space > 0 ? cut.slice(0, space) : cut).replace(/[\s,.;:]+$/, "")}…`;
}

interface Announcement {
  id: string;
  tag?: string;
  title: string;
  body: string;
  href?: string;
}

interface AnnouncementText {
  tag?: string;
  title: string;
  body: string;
  tag_en?: string;
  title_en?: string;
  body_en?: string;
}

/** The announcement in the reader's language, field by field. */
export function localizeAnnouncement<T extends AnnouncementText>(item: T, language: PublicLanguage): T {
  if (language !== "en") return item;
  return { ...item, tag: item.tag_en || item.tag, title: item.title_en || item.title, body: item.body_en || item.body };
}

/** Identifies an announcement by its content, so an edited one counts as new. Pass it before localizing: closed in one language is closed in both. */
export function announcementKey({ id, tag = "", title, body, href = "" }: Announcement): string {
  return JSON.stringify([id, tag, title, body, href]);
}

/** The keys a visitor closed, from what localStorage holds. */
export function parseClosed(stored: string | null): string[] {
  try {
    const keys: unknown = JSON.parse(stored ?? "[]");
    return Array.isArray(keys) ? keys.filter((key) => typeof key === "string") : [];
  } catch {
    return [];
  }
}

/**
 * How often to repeat a run of items so the box stays full while one run
 * scrolls out of view, and how long that takes.
 */
export function tickerPlan(runWidth: number, boxWidth: number): { copies: number; seconds: number } {
  if (runWidth <= 0 || boxWidth <= 0) return { copies: 1, seconds: 0 };
  return { copies: Math.ceil(boxWidth / runWidth) + 1, seconds: runWidth / SPEED };
}
