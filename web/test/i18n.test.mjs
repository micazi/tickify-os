import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { languageLabel, languages, localizedError, normalizeLanguage, translate } from "../src/presentation/i18n.ts";

const localesDir = new URL("../src/presentation/locales/", import.meta.url);
const localeFiles = readdirSync(localesDir).filter((name) => name.endsWith(".json")).sort();
const loadLocale = (file) => JSON.parse(readFileSync(new URL(file, localesDir), "utf8"));
const en = loadLocale("en.json");
const es = loadLocale("es.json");
const it = loadLocale("it.json");
const de = loadLocale("de.json");

test("all discovered locale files have identical keys and placeholders", () => {
  const expectedCodes = ["en", ...localeFiles.map((file) => file.replace(/\.json$/, "")).filter((code) => code !== "en").sort()];
  assert.deepEqual(languages, expectedCodes);
  assert.ok(languages.includes("de"));
  for (const file of localeFiles) {
    const dictionary = loadLocale(file);
    assert.deepEqual(Object.keys(dictionary).sort(), Object.keys(en).sort(), file);
    for (const key of Object.keys(en)) {
      const placeholders = (text) => [...text.matchAll(/\{([a-z_]+)\}/g)].map((match) => match[1]).sort();
      assert.deepEqual(placeholders(dictionary[key]), placeholders(en[key]), `${file}:${key}`);
    }
  }
});

test("supported languages resolve dynamically and produce native labels", () => {
  assert.equal(normalizeLanguage("ar"), "en");
  assert.equal(normalizeLanguage("unknown"), "en");
  assert.equal(normalizeLanguage("de"), "de");
  assert.equal(languageLabel("en"), "English");
  assert.equal(languageLabel("es"), "Español");
  assert.equal(languageLabel("it"), "Italiano");
  assert.equal(languageLabel("de"), "Deutsch");
  for (const code of languages) {
    const dictionary = loadLocale(`${code}.json`);
    assert.equal(translate(code, "app.name"), dictionary["app.name"]);
    assert.equal(translate(code, "feed.live"), dictionary["feed.live"]);
  }
  assert.equal(translate("en", "feed.steps", { count: 3 }), "Steps: 3");
});

test("account errors use the selected language dictionary", () => {
  assert.equal(localizedError("es", new Error("unexpected internal detail")), es["common.error"]);
  assert.equal(localizedError("it", new Error("unexpected internal detail")), it["common.error"]);
  assert.equal(localizedError("de", new Error("unexpected internal detail")), de["common.error"]);
  assert.equal(localizedError("en", new Error("unexpected internal detail")), en["common.error"]);
});

test("Topic and Ticker allowlist errors use the selected language dictionary", () => {
  assert.equal(localizedError("es", new Error("conflicting update or terminal Tick: topic already exists")), es["error.topic_exists"]);
  assert.equal(localizedError("it", new Error("conflicting update or terminal Tick: cannot update topics of a revoked Ticker")), it["error.ticker_revoked"]);
  assert.equal(localizedError("de", new Error("unknown topic: Café")), de["error.unknown_topic"]);
  assert.equal(localizedError("en", new Error("unknown topic: Café")), en["error.unknown_topic"]);
});

test("i18n avoids guarding import.meta.glob with typeof so Vite compiles locale loading", () => {
  const source = readFileSync(new URL("../src/presentation/i18n.ts", import.meta.url), "utf8");
  assert.doesNotMatch(source, /typeof\s+import\.meta\.glob/);
  assert.match(source, /import\.meta\.glob<[^>]+>\("\.\/locales\/\*\.json"/);
});
