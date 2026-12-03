import assert from "node:assert/strict";
import { test } from "node:test";
import { DEFAULT_LAYOUT_WIDTH, normalizeLayoutWidth } from "../src/presentation/shell/layout.ts";

test("layout width restores saved preferences, bounds values, and rejects corrupt settings", () => {
  assert.equal(normalizeLayoutWidth("1600"), 1600);
  assert.equal(normalizeLayoutWidth(1341), 1360);
  assert.equal(normalizeLayoutWidth(100), 960);
  assert.equal(normalizeLayoutWidth(3000), 1920);
  for (const invalid of [null, "", "1280px", "Infinity", " "]) {
    assert.equal(normalizeLayoutWidth(invalid), DEFAULT_LAYOUT_WIDTH);
  }
});
