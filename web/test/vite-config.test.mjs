import assert from "node:assert/strict";
import { copyFile, mkdir, mkdtemp, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { loadConfigFromFile } from "vite";

test("the Vite configuration gates live development and leaves builds and preview available", async (t) => {
  const root = await mkdtemp(path.join(tmpdir(), "tickify-vite-config-"));
  t.after(() => rm(root, { recursive: true, force: true }));
  const web = path.join(root, "web");
  await mkdir(web);
  await Promise.all([
    copyFile(new URL("../vite.config.ts", import.meta.url), path.join(web, "vite.config.ts")),
    copyFile(new URL("../dev-origin.ts", import.meta.url), path.join(web, "dev-origin.ts")),
    symlink(fileURLToPath(new URL("../node_modules", import.meta.url)), path.join(web, "node_modules"), "junction"),
  ]);
  const envFile = path.join(root, ".env");
  const load = (env) => loadConfigFromFile(env, path.join(web, "vite.config.ts"), web, "silent");

  await writeFile(envFile, "ENABLE_LIVE_DEV_SERVER=false\nLIVE_DEV_SERVER_PORT=invalid");
  assert.ok(await load({ command: "build", mode: "production" }));
  assert.ok(await load({ command: "serve", mode: "production", isPreview: true }));
  await assert.rejects(load({ command: "serve", mode: "development" }), /ENABLE_LIVE_DEV_SERVER=true/);

  await writeFile(envFile, "ENABLE_LIVE_DEV_SERVER=true\nLIVE_DEV_SERVER_PORT=5291\nHOST=127.0.0.1\nPORT=9191");
  const { config } = await load({ command: "serve", mode: "development" });
  assert.equal(config.server.host, "127.0.0.1");
  assert.equal(config.server.port, 5291);
  assert.equal(config.server.strictPort, true);
  assert.deepEqual(config.server.proxy["/api"], { target: "http://127.0.0.1:9191", changeOrigin: false });
});
