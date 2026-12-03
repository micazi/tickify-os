# Deploy Tickify OS

Tickify serves the dashboard and Ticker API from one process. Run one instance per SQLite database, on a host with persistent local storage.

## Docker Compose

Follow the [README quickstart](../README.md#quickstart). Run Compose commands from the directory containing `docker-compose.yml` and `.env`. The [example service](../docker-compose.dev.yaml) builds the [Dockerfile](../Dockerfile), listens on all interfaces inside the container, and publishes host port 8080. Set `PORT` in `.env` to change the container port. Edit the host side of the Compose port mapping to change the port used in browser URLs and health checks.

~~~sh
docker compose config --quiet
docker compose ps
docker compose logs --tail=50 tickify
~~~

The production template bind-mounts `./tickify-data` at `/data`. The development template uses `./data` for the host directory. Set `HOST=0.0.0.0` and `DATA_DIR=/data` in the copied `.env`. Create the host directory before starting and make it writable by UID/GID `10001:10001` inside the container. For example, on a Linux host with standard Docker UID mapping (use `data` for the development template):

~~~sh
mkdir -p tickify-data
sudo chown 10001:10001 tickify-data
~~~

Keep the same host directory when recreating the container.

## Run from source or build a binary

On macOS or Linux, install the Go version in [go.mod](../go.mod) or newer. The checkout includes the compiled dashboard, so a dashboard rebuild is only needed after frontend changes.

~~~sh
umask 077
test -e .env || cp .env.example .env
~~~

For a local source run, keep `HOST=127.0.0.1` and `DATA_DIR=./.local/data` from `.env.example`. Set `ADMIN_USER`, choose a strong `ADMIN_PASSWORD`, and generate a stable `SECRET_KEY` with `openssl rand -hex 32`. Optionally set `SERVER_TITLE` to present a friendly server name to paired mobile apps instead of the raw host/URL. Then run:

~~~sh
./scripts/run-local.sh --no-vite
~~~

The runner reads `.env` without evaluating it as shell code. Existing environment variables take precedence. It builds and starts the server, which stays in the foreground and shuts down on Ctrl+C. Open [the dashboard](http://127.0.0.1:8080) and sign in.

To build a portable executable for the current platform:

~~~sh
CGO_ENABLED=0 go build -trimpath -o tickify ./cmd/tickify
~~~

Run that executable with the [runtime variables](OPERATIONS.md#configuration) set in the process environment. The binary itself does not load `.env`. For a long-running install, configure your service manager to supply those variables, start the executable, and keep the same writable `DATA_DIR` across restarts.

## HTTPS reverse proxy

For browser access beyond loopback, terminate HTTPS at a trusted reverse proxy. Keep Tickify reachable only from that proxy. For a host-native proxy, change the port mapping to `127.0.0.1:8080:${PORT:-8080}` and use that loopback port. For a containerized proxy, join the proxy and Tickify to an internal Docker network, remove public port publishing, and use `tickify:8080` as the upstream.

Set `IS_REVERSE_PROXIED=true` for an HTTPS-only deployment. Forward the public host and scheme. The trusted edge must replace any client-supplied `X-Forwarded-Host` and `X-Forwarded-Proto` with single values it controls, or strip `X-Forwarded-Host` and preserve the public `Host`. Tickify uses the resulting origin to validate browser writes and generate URLs in the dashboard and pairing dialog. Forwarded HTTPS also automatically marks session cookies Secure in proxy mode.

The live feed uses server-sent events (SSE) at `/api/v1/stream`. Let the initial frame and 15-second keepalives flush immediately. Exclude the stream from buffering, caching and compression. Set the proxy's idle/read timeout above the keepalive interval. A connected Decision is a separate HTTP request at `/api/v1/decide?await=true`, so also allow the longest Decision wait you configure or use the [polling flow](API.md#decisions).

### Nginx

Inside the HTTPS virtual host for `tickify.example.com`, use the following location. Adjust the upstream for your topology and the read timeout for your longest Decision wait.

~~~nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
    proxy_cache off;
    proxy_read_timeout 3600s;
    gzip off;
}
~~~

Configure TLS and reject unexpected hostnames at the edge. [Nginx proxy directives](https://nginx.org/en/docs/http/ngx_http_proxy_module.html)

### Caddy

For a Caddy instance on the same host:

~~~caddyfile
tickify.example.com {
    reverse_proxy 127.0.0.1:8080
}
~~~

Caddy streams `text/event-stream` responses and sets the forwarded host and scheme by default. Keep the default response flushing so a disconnected Decision client can cancel its upstream request. If another proxy sits in front of Caddy, configure trusted proxy ranges and ensure the final scheme remains HTTPS. [Caddy reverse proxy documentation](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy)

### Traefik

Route the public HTTPS hostname to the internal Tickify service. Preserve the public host and scheme, and trust forwarded headers only from configured upstream proxies. If you use the Compress middleware, exclude `text/event-stream` using `excludedContentTypes`. Review entry point and upstream timeouts for SSE and connected Decisions. [Traefik compression documentation](https://doc.traefik.io/traefik/reference/routing-configuration/http/middlewares/compress/)

### Verify the public URL

From a browser, open the HTTPS URL, sign in, and check **Admin → Branding → App URL**. It should show the public origin, including any non-default port. In the browser's network panel, check that the session cookie has the Secure flag and `/api/v1/stream` stays open with an initial frame and periodic keepalives. Send a [test Tick](../README.md#send-your-first-tick) using your HTTPS base URL and check that it appears without reloading.

## External dashboard

The bundled dashboard on the same HTTPS origin is the simplest deployment. For a separate dashboard, set `ENABLE_EMBEDDED_DASHBOARD=false` and set `EXTERNAL_DASHBOARD_URL` to the browser origin, for example `https://dashboard.example.com`. Include a non-default port if needed. A custom client uses `credentials: "include"` for credentialed cross-origin fetches and `withCredentials: true` for EventSource. Prefer same-site HTTPS origins because browser cookie policies may block cross-site sessions. A separately hosted build of this repository's dashboard uses relative `/api` paths, so its host needs a proxy for those paths.
