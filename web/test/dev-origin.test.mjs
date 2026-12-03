import assert from "node:assert/strict";
import { test } from "node:test";
import { liveDevServerPort, localAPIProxyTarget, localDashboardRedirect } from "../dev-origin.ts";

test("localhost dashboard navigation moves to the configured loopback origin", () => {
  const headers = { host: "localhost:5173", accept: "text/html" };
  assert.equal(localDashboardRedirect({ method: "GET", url: "/?preview=1", headers }, 5173),
    "http://127.0.0.1:5173/?preview=1");
  for (const request of [
    { method: "PUT", url: "/", headers },
    { method: "GET", url: "/api/v1/admin/account", headers },
    { method: "GET", url: "/", headers: { ...headers, host: "127.0.0.1:5173" } },
    { method: "GET", url: "/", headers: { ...headers, host: "localhost.example:5173" } },
    { method: "GET", url: "/@vite/client", headers: { ...headers, accept: "*/*" } },
  ]) assert.equal(localDashboardRedirect(request, 5173), undefined);
});

test("the Vite API proxy uses the project environment ahead of inherited values", () => {
  assert.equal(localAPIProxyTarget(""), "http://127.0.0.1:8080");
  assert.equal(localAPIProxyTarget("HOST=127.0.0.2\nPORT=9191\n", { HOST: "0.0.0.0", PORT: "8181" }), "http://127.0.0.2:9191");
  assert.equal(localAPIProxyTarget("HOST=0.0.0.0\n", { PORT: "9191" }), "http://127.0.0.1:9191");
  assert.equal(localAPIProxyTarget("HOST='::'\nPORT=9191\n"), "http://[::1]:9191");
});

test("live development requires an explicit opt-in", () => {
  for (const source of ["", "ENABLE_LIVE_DEV_SERVER=false"]) {
    assert.throws(() => liveDevServerPort(source), /set ENABLE_LIVE_DEV_SERVER=true in `.env`/);
  }
  assert.throws(() => liveDevServerPort("ENABLE_LIVE_DEV_SERVER=yes"), /ENABLE_LIVE_DEV_SERVER must be true or false/);
});

test("live development defaults to port 5173 and accepts a custom port", () => {
  assert.equal(liveDevServerPort("ENABLE_LIVE_DEV_SERVER=true"), 5173);
  const port = liveDevServerPort("ENABLE_LIVE_DEV_SERVER=true\nLIVE_DEV_SERVER_PORT=5291", {
    ENABLE_LIVE_DEV_SERVER: "false",
    LIVE_DEV_SERVER_PORT: "5191",
  });
  assert.equal(port, 5291);
  assert.equal(liveDevServerPort("ENABLE_LIVE_DEV_SERVER=true", { LIVE_DEV_SERVER_PORT: "5191" }), 5191);
  const headers = { host: "localhost:5291", accept: "text/html" };
  assert.equal(localDashboardRedirect({ method: "GET", url: "/", headers }, port), "http://127.0.0.1:5291/");
});

test("live development rejects invalid ports before opening a listener", () => {
  for (const port of ["", "0", "-1", "1.5", "1e3", "65536", "abc"]) {
    assert.throws(
      () => liveDevServerPort(`ENABLE_LIVE_DEV_SERVER=true\nLIVE_DEV_SERVER_PORT=${port}`),
      /LIVE_DEV_SERVER_PORT must be an integer from 1 to 65535/,
    );
  }
});
