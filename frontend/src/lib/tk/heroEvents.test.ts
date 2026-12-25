import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { HERO_EVENTS, isPastInWIB, toHeroEvent } from "./heroEvents.ts";

test("only known events are accepted", () => {
  assert.equal(toHeroEvent("easter"), "easter");
  for (const value of ["", "birthday", null, undefined]) assert.equal(toHeroEvent(value), null);
});

test("the last day still counts, in Jakarta time", () => {
  assert.equal(isPastInWIB("2027-01-01", new Date("2027-01-01T23:59:59+07:00")), false);
  assert.equal(isPastInWIB("2027-01-01", new Date("2027-01-02T00:00:00+07:00")), true);
  assert.equal(isPastInWIB("", new Date()), false);
});

test("the backend accepts the same events", () => {
  const go = readFileSync(new URL("../../../../backend/internal/gateway/hero_event.go", import.meta.url), "utf8");
  const ids = [...go.matchAll(/^\t"([a-z-]+)":\s+true,$/gm)].map((match) => match[1]);
  assert.deepEqual(ids.sort(), HERO_EVENTS.map((event) => event.id).sort());
});
