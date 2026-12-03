import assert from "node:assert/strict";
import { test } from "node:test";
test("history compares nanoseconds and uses the same tie break as SQLite", async () => {
  const { compareFeedOrder } = await import("../src/domain/feed/state.ts");
  const ticks = [
    { id: "a", created_at: "2026-11-25T12:00:00Z" },
    { id: "a", created_at: "2026-11-25T12:00:00.000000001Z" },
    { id: "b", created_at: "2026-11-25T12:00:00.000000001Z" },
  ];
  assert.deepEqual(ticks.toSorted(compareFeedOrder), [ticks[2], ticks[1], ticks[0]]);
});

test("filter URLs preserve literal comma topics and the opaque cursor", async () => {
  const { feedURL } = await import("../src/data/feed/query.ts");
  const url = new URL(feedURL({ from: "2026-11-25", to: "", topics: ["ci,build"], tickers: ["a"], types: ["progress"] }, "abc_-"), "http://localhost");
  assert.equal(url.searchParams.get("from"), "2026-11-25");
  assert.equal(url.searchParams.has("to"), false);
  assert.deepEqual(JSON.parse(url.searchParams.get("topics")), ["ci,build"]);
  assert.equal(url.searchParams.get("cursor"), "abc_-");
});

test("a delayed page respects newer live status and topic changes", async () => {
  const { emptyFeed, reconcileFeedPage, updateFeedTick, emptyFeedFilters } = await import("../src/domain/feed/state.ts");
  const filters = { ...emptyFeedFilters(), topics: ["ops"] };
  const top = { id: "top", event_sequence: 5, type: "notification", topics: ["ops"], created_at: "2026-11-25T12:00:00Z" };
  const older = { id: "older", event_sequence: 3, type: "progress", topics: ["ops"], created_at: "2026-11-24T12:00:00Z", progress: { status: "completed" } };
  const changed = { ...older, event_sequence: 7, topics: ["new-topic"] };
  const snapshot = { event_sequence: 5, items: [top], active: [], decisions: [], next_cursor: "next" };
  const state = reconcileFeedPage(emptyFeed(), snapshot, filters, [], "first");
  const next = reconcileFeedPage(state, { ...snapshot, items: [older], next_cursor: "" }, filters, [changed], "older");
  assert.deepEqual(next.items, [top]);
  assert.deepEqual(updateFeedTick(next, changed, filters).items, [top]);
});

test("a live completion enters history only once its date is within the loaded window", async () => {
  const { emptyFeed, reconcileFeedPage, updateFeedTick, emptyFeedFilters } = await import("../src/domain/feed/state.ts");
  const filters = emptyFeedFilters();
  const top = { id: "top", event_sequence: 5, type: "notification", created_at: "2026-11-25T12:00:00Z" };
  const older = { id: "older", event_sequence: 3, type: "progress", created_at: "2026-11-24T12:00:00Z", progress: { status: "ongoing" } };
  const done = { ...older, event_sequence: 6, progress: { status: "completed" } };
  const state = reconcileFeedPage(emptyFeed(), { event_sequence: 5, items: [top], active: [older], decisions: [], next_cursor: "next" }, filters, [], "first");
  assert.deepEqual(updateFeedTick(state, done, filters).items, [top]);
  assert.deepEqual(updateFeedTick(state, done, filters).active, []);
  const page = { event_sequence: 5, items: [], active: [], decisions: [], next_cursor: "" };
  const next = reconcileFeedPage(state, page, filters, [done], "older");
  assert.deepEqual(next.items, [top, done]);
  assert.deepEqual(next.active, []);
});

test("active-only reconciliation does not discard history events or regress live cards", async () => {
  const { emptyFeed, reconcileFeedPage, updateFeedTick, emptyFeedFilters } = await import("../src/domain/feed/state.ts");
  const filters = emptyFeedFilters();
  const top = { id: "top", event_sequence: 2, type: "notification", created_at: "2026-11-25T12:00:00Z" };
  const older = { id: "older", event_sequence: 1, type: "progress", created_at: "2026-11-24T12:00:00Z", progress: { status: "ongoing" } };
  const snapshot = { event_sequence: 2, items: [top], active: [older], decisions: [], next_cursor: "" };
  const initial = reconcileFeedPage(emptyFeed(), snapshot, filters, [], "first");
  const fresh = { ...older, event_sequence: 7 };
  const activeRefresh = { event_sequence: 5, items: [], active: [older], decisions: [], next_cursor: "" };
  const next = reconcileFeedPage(initial, activeRefresh, filters, [fresh], "active");
  assert.deepEqual(next.active, [fresh]);
  assert.deepEqual(next.items, [top]);
  const notification = { ...top, id: "new", event_sequence: 4 };
  assert.equal(updateFeedTick(next, notification, filters).items.length, 2);
});

test("a first-page reconnect discards old cards and keeps events newer than the snapshot", async () => {
  const { emptyFeed, reconcileFeedPage, emptyFeedFilters } = await import("../src/domain/feed/state.ts");
  const filters = emptyFeedFilters();
  const original = { id: "job", event_sequence: 1, type: "progress", created_at: "2025-11-25T12:00:00Z", progress: { status: "ongoing" } };
  const newer = { ...original, id: "new-job", event_sequence: 5 };
  const before = reconcileFeedPage(emptyFeed(), { event_sequence: 1, items: [], active: [original], decisions: [], next_cursor: "" }, filters, [], "first");
  const after = reconcileFeedPage(before, { event_sequence: 4, items: [], active: [], decisions: [], next_cursor: "" }, filters, [original, newer], "first");
  assert.deepEqual(after.active, [newer]);
});

test("an expired failed job moves to history on the active refresh", async () => {
  const { emptyFeed, reconcileFeedPage, emptyFeedFilters } = await import("../src/domain/feed/state.ts");
  const filters = emptyFeedFilters();
  const failed = { id: "job", event_sequence: 2, type: "progress", created_at: "2026-11-25T12:00:00Z", updated_at: "2026-11-25T12:15:00Z", progress: { status: "failed", acknowledged: false } };
  const before = reconcileFeedPage(emptyFeed(), { event_sequence: 2, items: [], active: [failed], decisions: [], next_cursor: "" }, filters, [], "first");
  const after = reconcileFeedPage(before, { event_sequence: 2, items: [], active: [], decisions: [], next_cursor: "" }, filters, [], "active", Date.parse("2026-11-25T13:15:00Z"));
  assert.deepEqual(after.active, []);
  assert.deepEqual(after.items, [failed]);
});

test("an older matching topic event cannot resurrect a Tick that already changed topics", async () => {
  const { emptyFeed, reconcileFeedPage, updateFeedTick, emptyFeedFilters } = await import("../src/domain/feed/state.ts");
  const filters = { ...emptyFeedFilters(), topics: ["ops"] };
  const state = reconcileFeedPage(emptyFeed(), { event_sequence: 1, items: [], active: [], decisions: [], next_cursor: "" }, filters, [], "first");
  const job = { id: "job", event_sequence: 3, type: "progress", topics: ["new"], created_at: "2026-11-25T12:00:00Z", progress: { status: "ongoing" } };
  const next = updateFeedTick(state, job, filters);
  const delayed = { ...job, event_sequence: 2, topics: ["ops"] };
  assert.deepEqual(updateFeedTick(next, delayed, filters).active, []);
});

test("the server's failure cutoff governs history and active refreshes when browser time lags", async () => {
  const { emptyFeed, reconcileFeedPage, emptyFeedFilters } = await import("../src/domain/feed/state.ts");
  const filters = emptyFeedFilters();
  const failed = { id: "job", event_sequence: 2, type: "progress", created_at: "2026-11-25T12:00:00Z", updated_at: "2026-11-25T12:15:00Z", progress: { status: "failed", acknowledged: false } };
  const initial = { event_sequence: 2, items: [], active: [failed], decisions: [], next_cursor: "" };
  const before = reconcileFeedPage(emptyFeed(), initial, filters, [], "first");
  const expired = { ...initial, failed_cutoff: "2026-11-25T12:16:00.000000000Z", active: [] };
  const browserTime = Date.parse("2026-11-25T13:14:00Z");
  const refreshed = reconcileFeedPage(before, expired, filters, [], "active", browserTime);
  assert.deepEqual(refreshed.items, [failed]);
  assert.deepEqual(refreshed.active, []);
  const older = reconcileFeedPage(before, { ...expired, items: [failed] }, filters, [], "older", browserTime);
  assert.deepEqual(older.items, [failed]);
  assert.deepEqual(older.active, []);
});

test("live failures use the clock offset learned from the server snapshot", async () => {
  const { emptyFeed, reconcileFeedPage, updateFeedTick, emptyFeedFilters } = await import("../src/domain/feed/state.ts");
  const filters = emptyFeedFilters();
  const browserTime = Date.parse("2026-11-25T14:00:00Z");
  const snapshot = {
    event_sequence: 1, items: [], active: [], decisions: [], next_cursor: "",
    failed_cutoff: "2026-11-25T11:00:00.000000000Z",
  };
  const state = reconcileFeedPage(emptyFeed(), snapshot, filters, [], "first", browserTime);
  const failed = { id: "live-job", event_sequence: 2, type: "progress", created_at: "2026-11-25T11:50:00Z", updated_at: "2026-11-25T12:01:00Z", progress: { status: "failed", acknowledged: false } };
  const next = updateFeedTick(state, failed, filters, browserTime + 60_000);
  assert.deepEqual(next.active, [failed]);
  assert.deepEqual(next.items, []);
});

test("an active refresh can distinguish new calendar ranges from the current cursor scope", async () => {
  const { emptyFeed, reconcileFeedPage, emptyFeedFilters, feedCalendarChanged } = await import("../src/domain/feed/state.ts");
  const filters = { ...emptyFeedFilters(), from: "2026-11-25", to: "2026-11-25" };
  const page = {
    event_sequence: 1, items: [], active: [], decisions: [], next_cursor: "cursor",
    date_ranges: [{ from: "2026-11-25T00:00:00.000000000Z", until: "2026-11-26T00:00:00.000000000Z" }],
  };
  const current = reconcileFeedPage(emptyFeed(), page, filters, [], "first");
  assert.equal(feedCalendarChanged(current, page), false);
  assert.equal(feedCalendarChanged(current, { ...page, date_ranges: [{ from: "2026-11-25T05:00:00.000000000Z", until: "2026-11-26T05:00:00.000000000Z" }] }), true);
});

test("live topic filters use the same Unicode casing as the server", async () => {
  const { emptyFeed, emptyFeedFilters, reconcileFeedPage, updateFeedTick } = await import("../src/domain/feed/state.ts");
  const filters = { ...emptyFeedFilters(), topics: ["cAfÉ", "ος", "i"] };
  const notification = { id: "new", event_sequence: 1, type: "notification", created_at: "2026-11-25T12:00:00Z" };
  const state = reconcileFeedPage(emptyFeed(), { event_sequence: 0, items: [], active: [], decisions: [], next_cursor: "" }, filters, [], "first");
  for (const topic of ["Café", "İ", "Ος"]) {
    assert.equal(updateFeedTick(state, { ...notification, topics: [topic] }, filters).items.length, 1);
  }
  assert.equal(updateFeedTick(state, { ...notification, topics: ["ΟΣ"] }, filters).items.length, 0);
});

test("a remote History revision fences an older local reload and pagination", async () => {
  const { feedSnapshotDisposition } = await import("../src/domain/feed/state.ts");
  assert.equal(feedSnapshotDisposition("first", 1, 1, 2, 1), "reload");
  assert.equal(feedSnapshotDisposition("first", 1, 2, 2, 1), "apply");
  assert.equal(feedSnapshotDisposition("older", 1, 2, 2, 1), "reload");
  assert.equal(feedSnapshotDisposition("active", 1, 2, 2, 1), "reload");
  assert.equal(feedSnapshotDisposition("older", 2, 2, 2, 2), "apply");
  assert.equal(feedSnapshotDisposition("active", 2, 1, 2, 2), "reload");
});

test("only a fresh first-page request can detect a restored History revision", async () => {
  const { feedSnapshotDisposition } = await import("../src/domain/feed/state.ts");
  assert.equal(feedSnapshotDisposition("first", 3, 0, 3, 2), "reload");
  assert.equal(feedSnapshotDisposition("first", 3, 0, 3, 3), "restore");
  assert.equal(feedSnapshotDisposition("active", 3, 0, 3, 3), "reload");
  assert.equal(feedSnapshotDisposition("first", 3, 0, 4, 3), "reload");
  assert.equal(feedSnapshotDisposition("first", 3, 3, 3, 3), "apply");
});
