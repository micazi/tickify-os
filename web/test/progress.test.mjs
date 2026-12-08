import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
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

test("progress bars use GPU transform transitions and reduced-motion-gated enter sweep", () => {
  const progressComponent = readFileSync(new URL("../src/presentation/components/ui/progress.tsx", import.meta.url), "utf8");
  assert.match(progressComponent, /"z-progress-indicator h-full w-full"/);
  assert.doesNotMatch(progressComponent, /transition-all|w-\(--kb-progress-fill-width\)/);

  const css = readFileSync(new URL("../src/presentation/style.css", import.meta.url), "utf8");
  assert.match(css, /\[data-slot="progress"\] \[data-slot="progress-indicator"\]\s*\{\s*transform:\s*translateX\(calc\(var\(--kb-progress-fill-width, 0%\) - 100%\)\);/);
  assert.match(css, /\[data-slot="progress"\]\[data-indeterminate\] \[data-slot="progress-indicator"\][^}]*transform:\s*none;/s);
  assert.match(css, /@media \(prefers-reduced-motion: no-preference\)[\s\S]*transition:\s*transform 320ms var\(--tickify-ease\)[\s\S]*@starting-style[\s\S]*transform:\s*translateX\(-100%\)/);
});
