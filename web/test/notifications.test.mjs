import assert from "node:assert/strict";
import { test } from "node:test";
import { createNotifications } from "../src/presentation/notification-actions.ts";

function capture() {
  const events = [];
  return { events, sink: Object.fromEntries(["success", "warning", "error"].map((kind) => [kind, (message, options) => events.push({ kind, message, options })])) };
}

test("copy feedback waits for a successful clipboard write", async () => {
  const { events, sink } = capture();
  let complete;
  const pending = new Promise((resolve) => { complete = resolve; });
  let written;
  const notifications = createNotifications(sink, (text) => { written = text; return pending; });
  const result = notifications.copy("a private key", { success: "Copied", error: "Copy failed" });
  assert.equal(written, "a private key");
  assert.equal(events.length, 0);
  complete();
  assert.equal(await result, true);
  assert.equal(events[0].kind, "success");
  assert.equal(events[0].message, "Copied");
  assert.ok(!JSON.stringify(events).includes("a private key"));
});

test("clipboard failures are handled without a false success or an unhandled rejection", async () => {
  for (const write of [() => Promise.reject(new Error("denied")), () => { throw new Error("clipboard unavailable"); }]) {
    const { events, sink } = capture();
    const notifications = createNotifications(sink, write);
    assert.equal(await notifications.copy("value", { success: "Copied", error: "Copy failed" }), false);
    assert.deepEqual(events.map(({ kind, message }) => ({ kind, message })), [{ kind: "error", message: "Copy failed" }]);
  }
});
