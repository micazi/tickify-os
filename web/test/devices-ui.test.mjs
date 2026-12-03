import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { buildPairingURI, countdownTone, normalizeServerURL, pairingCodeGroups } from "../src/presentation/devices/pairing-display.ts";

const ui = ["ConnectedDevices.tsx", "DeviceList.tsx", "PairingDialog.tsx", "device-controller.ts"]
  .map((path) => readFileSync(new URL(`../src/presentation/devices/${path}`, import.meta.url), "utf8"))
  .join("\n");
const admin = readFileSync(new URL("../src/presentation/admin/AccountTab.tsx", import.meta.url), "utf8");

test("pairing codes split into their four groups so they only wrap between groups", () => {
  assert.deepEqual(pairingCodeGroups("CGC4-SXK4-1FY8-KDNX"), ["CGC4", "SXK4", "1FY8", "KDNX"]);
  assert.deepEqual(pairingCodeGroups(" abcd-efgh "), ["ABCD", "EFGH"]);
  assert.deepEqual(pairingCodeGroups(""), []);
});

test("server URLs must be http(s) and are reduced to their origin", () => {
  assert.equal(normalizeServerURL("http://192.168.1.20:8099/"), "http://192.168.1.20:8099");
  assert.equal(normalizeServerURL("  https://tickify.example.com/admin?x=1 "), "https://tickify.example.com");
  assert.equal(normalizeServerURL("tickify.example.com"), null);
  assert.equal(normalizeServerURL("ftp://tickify.example.com"), null);
  assert.equal(normalizeServerURL(""), null);
});

test("the countdown turns to a warning in the last minute", () => {
  assert.equal(countdownTone(300), "normal");
  assert.equal(countdownTone(60), "normal");
  assert.equal(countdownTone(59), "warning");
  assert.equal(countdownTone(0), "warning");
});

test("devices UI follows the shared destructive and list patterns", () => {
  assert.equal([...ui.matchAll(/class="tickify-danger"/g)].length, 2, "both disconnect confirms are solid");
  assert.doesNotMatch(ui, /devices\.refresh/);
  assert.doesNotMatch(ui, /notify\.error\(msg, \{ id: "devices-error" \}\)/, "load errors are shown once, inline");
  assert.match(ui, /devices\.empty_help/);
  assert.match(ui, /relativeTime\(/);
  assert.match(ui, /tickify-pair-code-group/);
  assert.doesNotMatch(ui, /showCloseButton=\{false\}/);
  assert.doesNotMatch(ui, /<Input[^>]*id="pair-server-url"/s, "the server address is shown as a value, not an editable field");
  assert.doesNotMatch(ui, /setServerURLDraft/);
  assert.match(ui, /devices\.app_version/);
  assert.match(ui, /platform_version/);
});

test("buildPairingURI includes encoded title only when non-empty", () => {
  assert.equal(
    buildPairingURI("https://tickify.example.com", "ABCD-EFGH-JKLM-NPQR"),
    "tickify://pair?v=1&url=https%3A%2F%2Ftickify.example.com&code=ABCD-EFGH-JKLM-NPQR",
  );
  assert.equal(
    buildPairingURI("https://tickify.example.com", "ABCD-EFGH-JKLM-NPQR", "  Home Lab  "),
    "tickify://pair?v=1&url=https%3A%2F%2Ftickify.example.com&code=ABCD-EFGH-JKLM-NPQR&title=Home%20Lab",
  );
});

test("the Account tab mentions paired devices once, with a link to the Devices tab", () => {
  assert.equal([...admin.matchAll(/admin\.devices_stay_signed_in/g)].length, 1);
  assert.match(admin, /admin\.manage_devices/);
});
