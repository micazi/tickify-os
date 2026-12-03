import assert from "node:assert/strict";
import { test } from "node:test";
import { createLocalSettings } from "../src/data/settings/local-settings.ts";

test("dashboard settings use the existing theme and width keys", () => {
  const values = new Map([["tickify-theme", "tickify-dark"], ["tickify-layout-width", "1440"]]);
  const settings = createLocalSettings(() => ({
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, value) => values.set(key, value),
  }));
  assert.equal(settings.readTheme(), "tickify-dark");
  assert.equal(settings.readLayoutWidth(), "1440");
  settings.writeTheme("tickify-light");
  settings.writeLayoutWidth(1280);
  assert.equal(values.get("tickify-theme"), "tickify-light");
  assert.equal(values.get("tickify-layout-width"), "1280");
});

test("unavailable storage does not prevent rendering or changing settings", () => {
  const settings = createLocalSettings(() => { throw new Error("storage blocked"); });
  assert.equal(settings.readTheme(), null);
  assert.equal(settings.readLayoutWidth(), null);
  assert.doesNotThrow(() => settings.writeTheme("tickify-dark"));
  assert.doesNotThrow(() => settings.writeLayoutWidth(1440));
});
