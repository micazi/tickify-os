import assert from "node:assert/strict";
import { test } from "node:test";
import { DashboardFailure } from "../src/domain/failure.ts";
import { createSessionController } from "../src/presentation/shell/session.ts";

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

test("late catalog and system responses cannot write into a new authenticated session", async () => {
  const oldTopics = deferred();
  const oldTickers = deferred();
  const oldSystem = deferred();
  let revision = 0;
  const session = createSessionController({
    account: {
      account: async () => ({ username: revision ? "new" : "old", language: "en" }),
      system: () => revision ? Promise.resolve({ public_url: "http://new.example" }) : oldSystem.promise,
    },
    appearance: { appearance: async () => ({}) },
    catalog: {
      topics: () => revision ? Promise.resolve([{ name: "new" }]) : oldTopics.promise,
      tickers: () => revision ? Promise.resolve([{ name: "new" }]) : oldTickers.promise,
    },
  }, { start: () => () => {}, refreshIfIdle() {} }, () => {});
  const old = session.reloadSession();
  await Promise.resolve();
  assert.equal(session.authenticated(), true);
  const epoch = session.sessionGeneration();
  session.invalidate();
  revision++;
  await session.reloadSession();
  oldTopics.resolve([{ name: "old" }]);
  oldTickers.resolve([{ name: "old" }]);
  oldSystem.resolve({ public_url: "http://old.example" });
  await old;
  assert.equal(session.currentSession(epoch), false);
  assert.equal(session.account().username, "new");
  assert.deepEqual(session.topics(), [{ name: "new" }]);
  assert.deepEqual(session.tickers(), [{ name: "new" }]);
  assert.equal(session.system().public_url, "http://new.example");
});

test("guest appearance still loads when account bootstrap returns unauthorized first", async () => {
  const appearance = deferred();
  const session = createSessionController({
    account: { account: async () => { throw new DashboardFailure("unauthorized", "guest"); } },
    appearance: { appearance: () => appearance.promise },
    catalog: {},
  }, { start: () => () => {}, refreshIfIdle() {} }, () => {});
  await session.reloadSession();
  assert.equal(session.authenticated(), false);
  appearance.resolve({ version: 2 });
  await Promise.resolve();
  assert.deepEqual(session.appearance(), { version: 2 });
});
