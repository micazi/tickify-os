import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

const root = new URL("../", import.meta.url);
const read = (path) => readFileSync(new URL(path, root), "utf8");

test("the dashboard uses Zaidan registry components instead of daisyUI", () => {
  const config = JSON.parse(read("components.json"));
  assert.equal(config.registries["@zaidan"], "https://zaidan.carere.dev/r/{style}/{name}.json");
  assert.doesNotMatch(read("src/presentation/style.css"), /daisyui|--color-base-100/);
  for (const path of ["src/presentation/shell/App.tsx", "src/presentation/tickers/TickerPanel.tsx", "src/presentation/session/SignIn.tsx", "src/presentation/admin/AdminPanel.tsx", "src/presentation/admin/AccountTab.tsx", "src/presentation/admin/PreferencesTab.tsx", "src/presentation/admin/BrandingTab.tsx", "src/presentation/admin/TopicsTab.tsx", "src/presentation/devices/ConnectedDevices.tsx", "src/presentation/devices/DeviceList.tsx", "src/presentation/devices/PairingDialog.tsx", "src/presentation/components/PasswordField.tsx"]) {
    const source = read(path);
    assert.match(source, /components\/ui\//, path);
    const classes = [...source.matchAll(/class="([^"]*)"/g)].map((match) => match[1]).join(" ");
    assert.doesNotMatch(classes, /\b(?:btn|badge|checkbox|input|select|alert)(?:-[\w-]+)?\b/, path);
  }
});
