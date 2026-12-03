import assert from "node:assert/strict";
import { test } from "node:test";
import { contentColor, curlExample, formatSavedTimeZoneNow, qrDataURL, sessionDevice } from "../src/presentation/admin/display.ts";

test("curl examples use the configured public URL and quote the one-time key", () => {
  const command = curlExample("notification", "https://tickify.example.com", "tk_live_abc'quoted");
  assert.match(command, /https:\/\/tickify\.example\.com\/api\/v1\/notify/);
  assert.match(command, /Authorization: Bearer tk_live_abc/);
  assert.match(command, /'\\''quoted/);
  assert.match(curlExample("progress", "http://localhost:8080", "key"), /percentage/);
  assert.match(curlExample("progress", "http://localhost:8080", "key"), /sequence/);
  assert.match(curlExample("decision", "https://tickify.example.com", "tk_live_abc"), /default_option/);
});

test("restricted Ticker examples include a canonical allowed topic", () => {
  for (const type of ["notification", "progress", "decision"]) {
    const command = curlExample(type, "https://tickify.example.com", "key", ["Café, build", "Other"]);
    assert.match(command, /"topics":\["Café, build"\]/);
    assert.doesNotMatch(curlExample(type, "https://tickify.example.com", "key"), /"topics"/);
  }
});

test("authenticator URI becomes a local PNG QR image", async () => {
  const image = await qrDataURL("otpauth://totp/Tickify:admin?secret=JBSWY3DPEHPK3PXP&issuer=Tickify");
  assert.match(image, /^data:image\/png;base64,/);
  assert.ok(image.length > 1000);
});

test("appearance preview picks readable text for saved and unsaved colors", () => {
  assert.equal(contentColor("#FFFFFF"), "#062319");
  assert.equal(contentColor("#00345F"), "#FFFFFF");
});

test("session device labels distinguish browsers sharing the same engine", () => {
  assert.deepEqual(sessionDevice("Mozilla/5.0 (Windows NT 10.0) AppleWebKit/537.36 Chrome/130.0 Safari/537.36 Edg/130.0"), { browser: "Edge", platform: "Windows" });
  assert.deepEqual(sessionDevice("Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/605.1.15 Version/17.0 Safari/605.1.15"), { browser: "Safari", platform: "macOS" });
  assert.deepEqual(sessionDevice("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 CriOS/130.0 Mobile Safari/604.1"), { browser: "Chrome", platform: "iOS" });
  assert.deepEqual(sessionDevice("Mozilla/5.0 (Linux; Android 14) Firefox/130.0"), { browser: "Firefox", platform: "Android" });
  assert.deepEqual(sessionDevice(""), { browser: undefined, platform: undefined });
});

test("formatSavedTimeZoneNow formats valid time zones and falls back to UTC on invalid values", () => {
  const sample = new Date("2026-12-01T12:00:00Z");
  const valid = formatSavedTimeZoneNow("Africa/Cairo", "en", sample);
  assert.equal(valid.fallbackToUTC, false);
  assert.match(valid.time, /2:00|14:00/);

  const invalid = formatSavedTimeZoneNow("Mars/Olympus", "en", sample);
  assert.equal(invalid.fallbackToUTC, true);
  assert.match(invalid.time, /12:00/);

  const empty = formatSavedTimeZoneNow("   ", "en", sample);
  assert.equal(empty.fallbackToUTC, true);
  assert.match(empty.time, /12:00/);
});
