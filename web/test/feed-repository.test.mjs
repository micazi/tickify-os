import assert from "node:assert/strict";
import { test } from "node:test";
import { feedRepository } from "../src/data/feed/repository.ts";

test("History preview and deletion preserve both selector shapes and the server confirmation", async (t) => {
  const requests = [];
  t.mock.method(globalThis, "fetch", async (path, options) => {
    requests.push({ path, options });
    return Response.json({ count: 1, confirmation: "signed-preview" });
  });
  const signal = new AbortController().signal;
  const selectors = [
    { ids: ["tick-1"] },
    { all: true, filter_key: "scope", from: "", to: "", topics: ["work"], tickers: [], types: [], exclude_ids: ["keep"] },
  ];
  for (const selector of selectors) {
    const preview = await feedRepository.previewHistory(selector, signal);
    await feedRepository.deleteHistory({ selector, count: preview.count, confirmation: preview.confirmation });
    const [first, second] = requests.splice(0);
    assert.equal(first.path, "/api/v1/feed/history/preview");
    assert.equal(first.options.signal, signal);
    assert.equal(first.options.credentials, "same-origin");
    assert.deepEqual(JSON.parse(first.options.body), selector);
    assert.equal(second.path, "/api/v1/feed/history/delete");
    assert.deepEqual(JSON.parse(second.options.body), { ...selector, confirmation: "signed-preview" });
  }
});
