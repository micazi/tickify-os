import { defineConfig } from "vite";
import { existsSync, readFileSync } from "node:fs";
import solid from "vite-plugin-solid";
import tailwindcss from "@tailwindcss/vite";
import path from "node:path";
import { liveDevServerPort, localAPIProxyTarget, localDashboardRedirect } from "./dev-origin";

export default defineConfig(({ command, isPreview }) => {
  const envFile = path.resolve(__dirname, "../.env");
  const env = command === "serve" && existsSync(envFile) ? readFileSync(envFile, "utf8") : "";
  const devPort = command === "serve" && !isPreview ? liveDevServerPort(env, {
    ENABLE_LIVE_DEV_SERVER: process.env.ENABLE_LIVE_DEV_SERVER,
    LIVE_DEV_SERVER_PORT: process.env.LIVE_DEV_SERVER_PORT,
  }) : undefined;
  return {
    plugins: [solid(), tailwindcss(), {
      name: "tickify-local-dashboard-origin",
      configureServer(server) {
        server.middlewares.use((request, response, next) => {
          const location = localDashboardRedirect(request, server.config.server.port ?? 5173);
          if (!location) return next();
          response.writeHead(307, { Location: location, "Cache-Control": "no-store" });
          response.end();
        });
      },
    }],
    resolve: { alias: { "@": path.resolve(__dirname, "src") } },
    build: { outDir: "../internal/server/web/dist", emptyOutDir: true },
    server: {
      host: "127.0.0.1",
      port: devPort,
      strictPort: true,
      proxy: {
        "/api": { target: localAPIProxyTarget(env, { HOST: process.env.HOST, PORT: process.env.PORT }), changeOrigin: false },
      },
    },
  };
});
