import assert from "node:assert/strict";
import { test } from "node:test";
import { relativeTime, feedDayKey, feedDayLabel, groupByDay } from "../src/presentation/feed/format.ts";
import { progressStatus } from "../src/presentation/feed/progress.ts";

const now = Date.parse("2026-11-30T12:00:00Z");

test("relative time picks the largest whole unit in both directions", () => {
  assert.equal(relativeTime("2026-11-30T13:58:00Z", now, "en-US"), "in 2 hours");
  assert.equal(relativeTime("2026-11-30T12:45:00Z", now, "en-US"), "in 45 minutes");
  assert.equal(relativeTime("2026-11-30T11:57:00Z", now, "en-US"), "3 minutes ago");
  assert.equal(relativeTime("2026-11-28T12:00:00Z", now, "en-US"), "2 days ago");
});

test("relative time under a minute reads as now", () => {
  assert.equal(relativeTime("2026-11-30T12:00:20Z", now, "en-US"), "now");
  assert.equal(relativeTime("2026-11-30T11:59:40Z", now, "en-US"), "now");
});

test("relative time is localized", () => {
  assert.equal(relativeTime("2026-11-30T11:57:00Z", now, "es-ES"), "hace 3 minutos");
  assert.equal(relativeTime("2026-11-30T11:57:00Z", now, "it-IT"), "3 minuti fa");
});

test("relative time tolerates missing or invalid input", () => {
  assert.equal(relativeTime(undefined, now, "en-US"), "");
  assert.equal(relativeTime("not a date", now, "en-US"), "");
});

test("day keys follow the account time zone around midnight", () => {
  assert.equal(feedDayKey("2026-11-30T23:30:00Z", "UTC"), "2026-11-30");
  assert.equal(feedDayKey("2026-11-30T23:30:00Z", "Africa/Cairo"), "2026-12-01");
  assert.equal(feedDayKey("2026-12-01T03:00:00Z", "America/New_York"), "2026-11-30");
});

test("day labels say today and yesterday, then a date", () => {
  assert.equal(feedDayLabel("2026-11-30", now, "UTC", "en-US"), "Today");
  assert.equal(feedDayLabel("2026-11-29", now, "UTC", "en-US"), "Yesterday");
  assert.equal(feedDayLabel("2026-11-29", now, "UTC", "es-ES"), "Ayer");
  assert.match(feedDayLabel("2026-11-20", now, "UTC", "en-US"), /Nov(ember)? 20, 2026/);
});

test("groupByDay keeps feed order and starts a group at each new day", () => {
  const ticks = [
    { id: "c", created_at: "2026-11-30T10:00:00Z" },
    { id: "b", created_at: "2026-11-30T01:00:00Z" },
    { id: "a", created_at: "2026-11-29T22:00:00Z" },
  ];
  assert.deepEqual(groupByDay(ticks, "UTC").map((group) => [group.day, group.items.map((tick) => tick.id)]), [
    ["2026-11-30", ["c", "b"]],
    ["2026-11-29", ["a"]],
  ]);
  // 22:00 UTC on Nov 29 is midnight on Nov 30 in Cairo, so all three share a day there.
  assert.deepEqual(groupByDay(ticks, "Africa/Cairo").map((group) => group.items.length), [3]);
});

test("an ongoing job at 100 percent reads as finishing", () => {
  assert.equal(progressStatus({ progress: { status: "ongoing", percentage: 100 } }), "finishing");
  assert.equal(progressStatus({ progress: { status: "ongoing", percentage: 99.9 } }), "ongoing");
  assert.equal(progressStatus({ progress: { status: "completed", percentage: 100 } }), "completed");
  assert.equal(progressStatus({ progress: { status: "failed", percentage: 100 } }), "failed");
});

test("admin settings use Account, Devices, Push, Preferences, Branding, Topics, and About tabs", async () => {
  const { readFileSync } = await import("node:fs");
  const admin = readFileSync(new URL("../src/presentation/admin/AdminPanel.tsx", import.meta.url), "utf8");
  assert.match(admin, /\["account", "devices", "push", "preferences", "branding", "topics", "about"\] as const/);
  assert.doesNotMatch(admin, /panes\.server|admin\.server_title/);
  const shell = readFileSync(new URL("../src/presentation/shell/App.tsx", import.meta.url), "utf8");
  assert.doesNotMatch(shell, /tickify-brand-meta/);
  const signIn = readFileSync(new URL("../src/presentation/session/SignIn.tsx", import.meta.url), "utf8");
  assert.match(signIn, /tickify-login-legal/);
  const about = readFileSync(new URL("../src/presentation/admin/AboutTab.tsx", import.meta.url), "utf8");
  assert.match(about, /props\.system\.version/);
  assert.match(about, /AGPL_LICENSE_URL/);
  assert.match(about, /GITHUB_REPO_URL/);
  assert.match(about, /TICKIFY_WEBSITE_URL/);
  // Topics are created from a dialog, and the preview uses the real theme tokens instead of literal colours.
  const topics = readFileSync(new URL("../src/presentation/admin/TopicsTab.tsx", import.meta.url), "utf8");
  const branding = readFileSync(new URL("../src/presentation/admin/BrandingTab.tsx", import.meta.url), "utf8");
  assert.match(topics, /<Dialog open=\{topicDialogOpen\(\)\}/);
  assert.doesNotMatch(branding, /bg-\[#091923\]|border-slate-/);
  assert.match(branding, /class=\{`\$\{choice\} rounded-xl border border-border bg-background/);
  const theme = readFileSync(new URL("../src/presentation/styles/tickify-theme.css", import.meta.url), "utf8");
  assert.match(theme, /:root,\s*\.light \{/);
});

test("presentation icons import directly from lucide-solid/icons/* instead of the barrel", async () => {
  const { readdirSync, readFileSync } = await import("node:fs");
  const { resolve } = await import("node:path");
  const srcDir = new URL("../src/", import.meta.url);
  const offenders = [];
  for (const entry of readdirSync(srcDir, { recursive: true, withFileTypes: true })) {
    if (!entry.isFile() || !/\.(ts|tsx)$/.test(entry.name)) continue;
    const file = resolve(entry.parentPath, entry.name);
    const content = readFileSync(file, "utf8");
    if (/from\s+["']lucide-solid["']/.test(content)) offenders.push(entry.name);
  }
  assert.deepEqual(offenders, []);
});
