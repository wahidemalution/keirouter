import { test } from "node:test";
import assert from "node:assert/strict";
import { groupByVendor } from "./modelVendor.ts";

const model = (name: string, provider_id = "combo", provider = "combo") => ({ name, provider_id, provider });

test("a model without a display provider groups by its family", () => {
  const groups = groupByVendor([model("glm-5.3"), model("kimi-k3"), model("glm-5.2")]);
  assert.deepEqual(groups.map((g) => [g.id, g.label, g.models.map((m) => m.name)]), [
    ["glm", "Z.ai", ["glm-5.3", "glm-5.2"]],
    ["kimi", "Moonshot", ["kimi-k3"]],
  ]);
});

test("a display provider wins over the family", () => {
  const [group] = groupByVendor([model("glm-5.3", "acme", "Acme AI")]);
  assert.equal(group.id, "acme");
  assert.equal(group.label, "Acme AI");
});

test("a display provider without a label falls back to its id", () => {
  assert.equal(groupByVendor([model("x-1", "acme", "")])[0].label, "acme");
});

test("bigger groups come first and unknown models come last", () => {
  const groups = groupByVendor([model("foo-1"), model("foo-2"), model("foo-3"), model("kimi-k3"), model("glm-5.2"), model("glm-5.3")]);
  assert.deepEqual(groups.map((g) => g.id), ["glm", "kimi", "other"]);
});

test("groups of one size sort by label", () => {
  assert.deepEqual(groupByVendor([model("kimi-k3"), model("claude-haiku-5.5")]).map((g) => g.label), ["Anthropic", "Moonshot"]);
});
