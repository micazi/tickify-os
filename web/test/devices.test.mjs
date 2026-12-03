import assert from "node:assert/strict";
import { test } from "node:test";
import { buildPairingURI, formatCountdown, isLoopbackHost, isLoopbackURL } from "../src/presentation/devices/pairing-display.ts";
import { localizedError } from "../src/presentation/i18n.ts";
import en from "../src/presentation/locales/en.json" with { type: "json" };

test("isLoopbackURL flags loopback hosts and allows LAN/public URLs", () => {
  assert.equal(isLoopbackURL("https://tickify.example.com"), false);
  assert.equal(isLoopbackURL("http://192.168.1.20:8080"), false);
  assert.equal(isLoopbackURL("http://localhost:8080"), true);
  assert.equal(isLoopbackURL("http://127.0.0.1:8080"), true);
  assert.equal(isLoopbackURL("http://[::1]:8080"), true);
  assert.equal(isLoopbackHost("app.localhost"), true);
  assert.equal(isLoopbackURL(""), false);
});

test("buildPairingURI and formatCountdown format pairing payloads cleanly", () => {
  const uri = buildPairingURI("https://tickify.example.com:8443", "ABCD-EFGH-JKMN-PQRS");
  assert.equal(uri, "tickify://pair?v=1&url=https%3A%2F%2Ftickify.example.com%3A8443&code=ABCD-EFGH-JKMN-PQRS");
  assert.equal(formatCountdown(300), "5:00");
  assert.equal(formatCountdown(65), "1:05");
  assert.equal(formatCountdown(-4), "0:00");
});

test("device and pairing errors localize cleanly", () => {
  assert.equal(localizedError("en", new Error("Device not found")), en["error.device_missing"]);
  assert.equal(localizedError("en", new Error("Pairing not found")), en["error.pairing_missing"]);
  assert.equal(localizedError("en", new Error("device name must be 1 to 100 characters")), en["error.device_name"]);
  assert.equal(
    localizedError("en", new Error("conflicting update or terminal Tick: too many pending device pairings")),
    en["error.too_many_pairings"],
  );
});
