import { test } from "node:test";
import assert from "node:assert/strict";
import { setTkScope } from "./scope.ts";

function fakeElement(...initial: string[]) {
  const classes = new Set(initial);
  return {
    classes,
    classList: {
      add: (c: string) => void classes.add(c),
      remove: (c: string) => void classes.delete(c),
    },
  };
}

test("setTkScope adds and removes tk-root", () => {
  const el = fakeElement();
  setTkScope(el, true);
  assert.ok(el.classes.has("tk-root"));
  setTkScope(el, false);
  assert.ok(!el.classes.has("tk-root"));
});

test("setTkScope leaves the element's other classes alone", () => {
  const el = fakeElement("overflow-hidden");
  setTkScope(el, true);
  setTkScope(el, false);
  assert.deepEqual([...el.classes], ["overflow-hidden"]);
});
