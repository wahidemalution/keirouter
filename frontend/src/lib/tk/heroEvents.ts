/** Events the public heroes can show. Ids match hero_event.go in the backend. */
export const HERO_EVENTS = [
  { id: "christmas", label: "Christmas", art: "Fir trees and snow" },
  { id: "lunar-new-year", label: "Lunar New Year", art: "Dragon and lanterns" },
  { id: "valentine", label: "Valentine", art: "Rising hearts" },
  { id: "ramadan", label: "Ramadan", art: "Lanterns and a crescent" },
  { id: "eid", label: "Eid", art: "Crescent over a mosque skyline" },
  { id: "easter", label: "Easter", art: "Painted eggs in the grass" },
  { id: "halloween", label: "Halloween", art: "Pumpkins and bats" },
] as const;

export type HeroEvent = (typeof HERO_EVENTS)[number]["id"];

export function toHeroEvent(value: string | null | undefined): HeroEvent | null {
  return HERO_EVENTS.find((event) => event.id === value)?.id ?? null;
}

/** Whether a last day (YYYY-MM-DD) is over in Jakarta (WIB). */
export function isPastInWIB(day: string, now: Date = new Date()): boolean {
  const today = new Date(now.getTime() + 7 * 60 * 60 * 1000).toISOString().slice(0, 10);
  return day !== "" && today > day;
}
