import assert from "node:assert/strict";
import test from "node:test";
import { createFeedSubscription } from "../src/data/feed/stream.ts";
import { startFeedConnection } from "../src/presentation/feed/connection.ts";

function fixture() {
  let resolveInitial;
  const initial = new Promise((resolve) => { resolveInitial = resolve; });
  const calls = [];
  const listeners = new Map();
  const stream = {
    onopen: null,
    onerror: null,
    onmessage: null,
    addEventListener: (name, callback) => listeners.set(name, callback),
    close: () => calls.push("close"),
  };
  const stop = startFeedConnection(createFeedSubscription(() => stream), {
    loadInitial: () => { calls.push("first"); return initial; },
    setConnected: (connected) => calls.push(connected ? "connected" : "disconnected"),
    reconcile: (firstConnection) => calls.push(firstConnection ? "catch-up" : "refresh"),
    receive: (tick) => calls.push(tick.id),
  });
  return { calls, stream, listeners, resolveInitial, stop };
}

test("a stalled EventSource does not hold the initial feed request", async () => {
  const { calls, resolveInitial } = fixture();
  assert.deepEqual(calls, ["first"]);
  resolveInitial();
  await Promise.resolve();
  assert.deepEqual(calls, ["first"]);
});

test("the first stream connection lets the initial page finish before catching up", async () => {
  const { calls, stream, resolveInitial } = fixture();
  stream.onopen();
  stream.onmessage({ data: '{"id":"tick"}' });
  assert.deepEqual(calls, ["first", "connected", "tick"]);
  resolveInitial();
  await Promise.resolve();
  assert.deepEqual(calls, ["first", "connected", "tick", "catch-up"]);
});

test("reconnect and refresh are coalesced behind the pending first page", async () => {
  const { calls, stream, listeners, resolveInitial } = fixture();
  stream.onopen();
  stream.onerror();
  stream.onopen();
  listeners.get("refresh")();
  assert.deepEqual(calls, ["first", "connected", "disconnected", "connected"]);
  resolveInitial();
  await Promise.resolve();
  assert.deepEqual(calls, ["first", "connected", "disconnected", "connected", "refresh"]);
  listeners.get("refresh")();
  assert.equal(calls.at(-1), "refresh");
  assert.equal(calls.filter((call) => call === "refresh").length, 2);
});

test("closing the stream cancels a deferred catch-up", async () => {
  const { calls, stream, resolveInitial, stop } = fixture();
  stream.onopen();
  stop();
  resolveInitial();
  await Promise.resolve();
  assert.deepEqual(calls, ["first", "connected", "close"]);
});

test("History refreshes report their revision immediately, even while the initial page loads", async () => {
  const revisions = [];
  const listeners = new Map();
  let finish;
  const stream = { addEventListener: (name, fn) => listeners.set(name, fn), close() {} };
  startFeedConnection(createFeedSubscription(() => stream), {
    loadInitial: () => new Promise((resolve) => { finish = resolve; }),
    setConnected() {},
    reconcile: (first, revision) => revisions.push([first, revision]),
    receive() {},
  });
  listeners.get("refresh")({ data: '{"history_revision":3}' });
  listeners.get("refresh")({ data: '{"history_revision":2}' });
  assert.deepEqual(revisions, [[false, 3], [false, 2]]);
  listeners.get("refresh")({ data: '{}' });
  finish();
  await Promise.resolve();
  assert.deepEqual(revisions, [[false, 3], [false, 2], [false, undefined]]);
});

test("invalid revision refresh coalesces and closed streams ignore late callbacks", async () => {
  const { calls, stream, listeners, resolveInitial, stop } = fixture();
  stream.onopen();
  listeners.get("refresh")({ data: '{"history_revision":0}' });
  listeners.get("refresh")({ data: '{"history_revision":"3"}' });
  listeners.get("refresh")({ data: '{' });
  resolveInitial();
  await Promise.resolve();
  assert.deepEqual(calls, ["first", "connected", "refresh"]);
  stop();
  stream.onmessage({ data: '{"id":"stale"}' });
  listeners.get("refresh")({ data: '{"history_revision":5}' });
  assert.deepEqual(calls, ["first", "connected", "refresh", "close"]);
});
