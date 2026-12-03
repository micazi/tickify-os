import type { IncomingMessage } from "node:http";
import { parseEnv } from "node:util";

export function localDashboardRedirect(
  { method, url, headers }: Pick<IncomingMessage, "method" | "url" | "headers">,
  port: number,
): string | undefined {
  if (
    (method === "GET" || method === "HEAD") &&
    headers.host === `localhost:${port}` &&
    headers.accept?.includes("text/html") &&
    url?.startsWith("/") &&
    !/^\/api(?:[/?]|$)/.test(url)
  ) {
    return `http://127.0.0.1:${port}${url}`;
  }
}

export function localAPIProxyTarget(source: string, inherited: { HOST?: string; PORT?: string } = {}): string {
  const env = parseEnv(source);
  const host = env.HOST ?? inherited.HOST ?? "";
  const port = env.PORT ?? inherited.PORT ?? "";
  let address = host.trim().replace(/^\[(.*)\]$/, "$1");
  if (!address || address === "0.0.0.0") address = "127.0.0.1";
  if (address === "::") address = "::1";
  if (address.includes(":")) address = `[${address}]`;
  return `http://${address}:${port || "8080"}`;
}

export function liveDevServerPort(
  source: string,
  inherited: { ENABLE_LIVE_DEV_SERVER?: string; LIVE_DEV_SERVER_PORT?: string } = {},
): number {
  const env = parseEnv(source);
  const enabled = env.ENABLE_LIVE_DEV_SERVER ?? inherited.ENABLE_LIVE_DEV_SERVER ?? "false";
  if (enabled === "false") {
    throw new Error("Live development is disabled. To enable it, set ENABLE_LIVE_DEV_SERVER=true in `.env`.");
  }
  if (enabled !== "true") {
    throw new Error("ENABLE_LIVE_DEV_SERVER must be true or false.");
  }

  const value = env.LIVE_DEV_SERVER_PORT ?? inherited.LIVE_DEV_SERVER_PORT ?? "5173";
  const port = Number(value);
  if (!/^[0-9]+$/.test(value) || port < 1 || port > 65535) {
    throw new Error("LIVE_DEV_SERVER_PORT must be an integer from 1 to 65535.");
  }
  return port;
}
