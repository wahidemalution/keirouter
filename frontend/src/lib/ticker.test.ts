import { test } from "node:test";
import assert from "node:assert/strict";
import { announcementKey, clipText, htmlToText, localizeAnnouncement, parseClosed, tickerPlan } from "./ticker.ts";

test("an announcement keeps its key until its content changes", () => {
  const item = { id: "a1", title: "Promo", body: "Diskon" };
  assert.equal(announcementKey(item), announcementKey({ ...item, tag: "", href: undefined }));
  for (const change of [{ id: "a2" }, { tag: "BARU" }, { title: "Promo 2" }, { body: "Habis" }, { href: "https://x.test" }]) {
    assert.notEqual(announcementKey(item), announcementKey({ ...item, ...change }));
  }
});

test("English text replaces the Indonesian one only where it is filled in", () => {
  const item = { id: "a1", tag: "BARU", title: "Promo", body: "Diskon", tag_en: "", title_en: "Sale", body_en: "Discount" };
  assert.equal(localizeAnnouncement(item, "id"), item);
  const english = localizeAnnouncement(item, "en");
  assert.deepEqual([english.tag, english.title, english.body], ["BARU", "Sale", "Discount"]);
  assert.equal(localizeAnnouncement({ title: "Promo", body: "Diskon" }, "en").title, "Promo");
});

test("closed keys survive storage, and bad storage closes nothing", () => {
  assert.deepEqual(parseClosed(JSON.stringify(["a", "b"])), ["a", "b"]);
  assert.deepEqual(parseClosed('["a", 1, null]'), ["a"]);
  for (const bad of [null, "", "not json", "{}", "null", "5"]) assert.deepEqual(parseClosed(bad), []);
});

test("markup is dropped and its text kept on one line", () => {
  assert.equal(htmlToText('Promo <b>50%</b><br>sampai <a href="https://x.test">Jumat</a>\n  ini'), "Promo 50% sampai Jumat ini");
});

test("scripts are dropped with their content", () => {
  assert.equal(htmlToText("Halo<script>alert(1)</script> dunia"), "Halo dunia");
});

test("signs the sanitizer escapes come back as typed, once", () => {
  assert.equal(htmlToText("A & B, 1 < 2"), "A & B, 1 < 2");
  assert.equal(htmlToText("&lt;b&gt;"), "&lt;b&gt;");
});

test("long text is cut between words, with an ellipsis", () => {
  assert.equal(clipText("satu dua tiga", 20), "satu dua tiga");
  assert.equal(clipText("satu dua tiga", 10), "satu dua…");
  assert.equal(clipText("satu dua, tiga", 10), "satu dua…");
  assert.equal(clipText("a".repeat(30), 10), `${"a".repeat(9)}…`);
  assert.ok(clipText("kata ".repeat(50), 40).length <= 40);
});

test("copies always cover the box while one run scrolls away", () => {
  for (const [run, box] of [[300, 1000], [1500, 900], [1000, 1000], [50, 2000]]) {
    const { copies } = tickerPlan(run, box);
    assert.ok(copies * run - run >= box, `${run} in ${box}: ${copies}`);
    assert.ok((copies - 1) * run - run < box || copies === 2, `${run} in ${box}: ${copies} is too many`);
  }
});

test("every ticker moves at the same speed, whatever its length", () => {
  const a = tickerPlan(500, 900);
  const b = tickerPlan(2000, 900);
  assert.equal(500 / a.seconds, 2000 / b.seconds);
});

test("nothing is planned before the sizes are known", () => {
  assert.deepEqual(tickerPlan(0, 900), { copies: 1, seconds: 0 });
  assert.deepEqual(tickerPlan(500, 0), { copies: 1, seconds: 0 });
});
