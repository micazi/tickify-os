import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { pushSummary, relayKeyLooksValid } from "../src/presentation/admin/push-display.ts";

const base = { relay_url: "https://relay.tickify.dev", devices: { total: 0, encrypted: 0, ready: 0, waiting: 0 } };
const check = (status, extra = {}) => ({ at: "2026-12-08T12:00:00Z", status, platforms: ["android"], used_this_month: 3, ...extra });

test("push status headline follows the relay check", () => {
  assert.equal(pushSummary({ ...base, configured: false }).headline.key, "push.status_off");
  assert.equal(pushSummary({ ...base, configured: true }).headline.key, "push.status_untested");
  assert.equal(pushSummary({ ...base, configured: true, check: check("rejected") }).tone, "error");
  assert.equal(pushSummary({ ...base, configured: true, check: check("unreachable") }).headline.key, "push.status_unreachable");
  assert.equal(pushSummary({ ...base, configured: true, check: check("ok") }).headline.key, "push.status_ok_no_devices");
});

test("connected status counts encrypted devices and explains the rest", () => {
  const all = pushSummary({ ...base, configured: true, check: check("ok", { monthly_cap: 500 }), devices: { total: 2, encrypted: 2, ready: 2, waiting: 0 } });
  assert.deepEqual(all.headline, { key: "push.status_ok", values: { count: 2, total: 2 } });
  assert.equal(all.tone, "ok");
  assert.deepEqual(all.usage, { key: "push.usage_capped", values: { used: 3, cap: 500 } });

  const mixed = pushSummary({ ...base, configured: true, check: check("ok"), devices: { total: 4, encrypted: 3, ready: 1, waiting: 1 } });
  assert.equal(mixed.tone, "warn");
  assert.deepEqual(mixed.notes.map((note) => note.key), ["push.note_needs_update", "push.note_no_token", "push.note_ios_waiting"]);
});

test("relay key check mirrors the server rule", () => {
  assert.ok(relayKeyLooksValid("  tkr_live_abcdefghijkl "));
  assert.ok(!relayKeyLooksValid("tk_live_abcdefghijkl"));
  assert.ok(!relayKeyLooksValid("tkr_short"));
  assert.ok(!relayKeyLooksValid("tkr_live_abc defghijkl"));
});

test("push UI is Zaidan-only and keyed through the locale files", () => {
  const ui = readFileSync(new URL("../src/presentation/admin/PushTab.tsx", import.meta.url), "utf8");
  assert.doesNotMatch(ui, /<(input|button|select)\b/);
  const en = JSON.parse(readFileSync(new URL("../src/presentation/locales/en.json", import.meta.url), "utf8"));
  for (const key of ui.matchAll(/props\.t\("([a-z_.]+)"/g)) assert.ok(en[key[1]], key[1]);
});

test("relay key sign-up is a plain external link, shown until a key is saved", () => {
  const ui = readFileSync(new URL("../src/presentation/admin/PushTab.tsx", import.meta.url), "utf8");
  const domain = readFileSync(new URL("../src/domain/push.ts", import.meta.url), "utf8");
  assert.match(domain, /PUSH_RELAY_SIGNUP_URL = "https:\/\/tickify\.dev\/relay\?ref=os"/);
  assert.match(ui, /<Show when=\{!status\(\)\?\.configured\}>[\s\S]*?href=\{PUSH_RELAY_SIGNUP_URL\} target="_blank" rel="noopener noreferrer"/);
  assert.doesNotMatch(ui, /fetch\(\s*PUSH_RELAY_SIGNUP_URL/);
  for (const lang of ["en", "es", "it", "de"]) {
    const strings = JSON.parse(readFileSync(new URL(`../src/presentation/locales/${lang}.json`, import.meta.url), "utf8"));
    for (const key of ["push.get_key_lead", "push.get_key_link", "push.get_key_plan"]) assert.ok(strings[key], `${lang} ${key}`);
    assert.match(strings["push.get_key_plan"], /500/);
  }
});
