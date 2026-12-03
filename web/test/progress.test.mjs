import assert from "node:assert/strict";
import { test } from "node:test";
import { progressDescription, childProgressDescription, childProgressPercent } from "../src/presentation/feed/progress.ts";

test("raw progress uses explicit raw fields and the calculated percentage", () => {
  assert.equal(progressDescription({ progress: { progress_type: "raw", raw_current: 540, raw_total: 1500, percentage: 36 } }), "540 / 1500 · 36%");
});
test("percentage progress preserves zero and fractional values", () => {
  assert.equal(progressDescription({ progress: { progress_type: "percentage", percentage: 0 } }), "0%");
  assert.equal(progressDescription({ progress: { progress_type: "percentage", percentage: 34.25 } }), "34.3%");
});
test("child descriptions use their own type and stored progress rather than inferred status", () => {
  const child = { progress: { progress_type: "raw", raw_current: 250, raw_total: 500, percentage: 50, status: "failed" } };
  assert.equal(childProgressDescription(child), "250 / 500 · 50% · failed");
  assert.equal(childProgressPercent(child), 50);
  assert.equal(childProgressPercent({ progress: { progress_type: "percentage", percentage: 100, status: "ongoing" } }), 100);
});
