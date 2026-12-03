import assert from "node:assert/strict";
import { test } from "node:test";
import { DashboardFailure } from "../src/domain/failure.ts";
import { createHistoryControls } from "../src/presentation/feed/history-controls.ts";

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((success, failure) => { resolve = success; reject = failure; });
  return { promise, resolve, reject };
}

function fixture(repository) {
  let generation = 1;
  const events = [];
  const history = createHistoryControls(repository, {
    historyReady: () => true,
    sessionGeneration: () => generation,
    invalidate: () => { generation++; events.push("invalidate"); },
    loadFeed: async (kind) => { events.push(kind); },
    observeHistoryRevision: (revision) => events.push(revision),
    notifySuccess: (message) => events.push(message),
    t: (key) => key,
  });
  return {
    history,
    events,
    signOut: () => { generation++; history.reset(); },
  };
}

test("an old delete completion cannot update the Feed or notify a new session", async () => {
  for (const reject of [false, true]) {
    const pending = deferred();
    const { history, events, signOut } = fixture({ deleteHistory: () => pending.promise });
    const request = history.deleteHistory({ selector: { ids: ["tick"] }, count: 1, confirmation: "signed" });
    signOut();
    if (reject) pending.reject(new DashboardFailure("unauthorized", "stale 401"));
    else pending.resolve({ count: 1, history_revision: 3 });
    await request;
    assert.deepEqual(events, []);
    assert.equal(history.historyDeleting(), false);
  }
});

test("sign-out aborts a pending preview and discards its eventual confirmation", async () => {
  const pending = deferred();
  let signal;
  const { history, events, signOut } = fixture({
    previewHistory: (_selector, requestSignal) => { signal = requestSignal; return pending.promise; },
  });
  const request = history.previewHistory({ ids: ["tick"] }, true);
  signOut();
  assert.equal(signal.aborted, true);
  pending.resolve({ count: 1, confirmation: "stale" });
  await request;
  assert.equal(history.confirmHistory(), undefined);
  assert.deepEqual(events, []);
});

test("History reloads on conflicts and invalidates on an unauthorized response", async () => {
  const prepared = { selector: { ids: ["tick"] }, count: 1, confirmation: "signed" };
  for (const kind of ["unauthorized", "conflict"]) {
    for (const operation of ["preview", "delete"]) {
      const { history, events } = fixture({
        previewHistory: async () => { throw new DashboardFailure(kind, "preview"); },
        deleteHistory: async () => { throw new DashboardFailure(kind, "delete"); },
      });
      if (operation === "preview") await history.previewHistory(prepared.selector, true);
      else await history.deleteHistory(prepared);
      assert.deepEqual(events, [kind === "conflict" ? "first" : "invalidate"]);
      assert.equal(history.historyError(), kind === "conflict" ? "history.changed" : "");
    }
  }
});
