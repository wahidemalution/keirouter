import { test } from "node:test";
import assert from "node:assert/strict";
import { loaderFrames, spinnerFrames } from "./spinners.ts";

test("spinner frames cycle three states", () => {
  assert.deepEqual(spinnerFrames, ["[■□□]", "[□■□]", "[□□■]"]);
});

test("loader frames add one token at a time and end on the whole word", () => {
  assert.deepEqual(loaderFrames(["tok", "en", "izi", "ng"]), ["tok", "tok│en", "tok│en│izi", "tok│en│izi│ng"]);
});
