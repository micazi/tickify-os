# Operate Tickify OS

## Configuration

The binary reads its process environment. [The local runner](../scripts/run.sh) loads the private `.env` file. [Docker Compose](../docker-compose.dev.yaml) interpolates the current shell and `.env`, then passes the variables listed in the service's `environment` block. Shell values can override the file in both setups.

| Variable | Behavior |
| --- | --- |
| `HOST` | Required. Use `127.0.0.1` for a local binary. Set `0.0.0.0` in the Compose `.env`. |
| `PORT` | Required by the binary, integer 1–65535. The examples use `8080`. |
| `DATA_DIR` | Required. Directory containing `tickify.db`. Set `/data` in the Compose `.env` to use the bind mount. |
| `ADMIN_USER` | Required. Username used to bootstrap the administrator. |
| `ADMIN_PASSWORD` | Required. Password on first start and when restoring access with `admin reset`. Set a strong value before startup. |
| `SECRET_KEY` | Required. Use a random, stable value of at least 32 characters. It protects session signatures and the stored authenticator secret. Back it up privately. |
| `SERVER_TITLE` | Optional. Friendly server title (up to 100 characters) presented to the Tickify mobile app during pairing and in the app UI instead of the raw URL/host. |
| `ENABLE_EMBEDDED_DASHBOARD` | Defaults to `true`. Set to `false` to use an external dashboard. |
| `EXTERNAL_DASHBOARD_URL` | Required in external-dashboard mode. Use a canonical HTTP(S) origin with no path beyond an optional trailing slash, and omit credentials, query strings, and fragments. Use ASCII/Punycode for internationalized domains. |
| `IS_REVERSE_PROXIED` | Defaults to `false`. Enable only behind a trusted proxy that controls forwarded headers; `X-Forwarded-Proto: https` automatically marks session cookies `Secure`. See [HTTPS reverse proxy](DEPLOYMENT.md#https-reverse-proxy). |
| `RATE_LIMIT_ADMIN_LOGIN` | Defaults to `true`. Blocks admin login for 5 minutes after 5 consecutive failed attempts. Set to `false` to disable built-in admin login rate limiting (for example, when another layer protects login or during isolated testing). Mobile device pairing rate limiting remains enabled. |
| `PUSH_RELAY_URL` | Optional. Overrides the push relay origin (default `https://relay.tickify.dev`). Use `https`; `http` is accepted only for `localhost` testing. The relay is off until a relay key is saved in Admin > Push, and it only ever receives end-to-end encrypted payloads (see [Push relay](API.md#push-relay)). |
| `LOG_LEVEL` | `debug`, `info`, `warn`, or `error`. Default `info`. |
| `LOG_FORMAT` | `json` or `text`. Default `json`; the sample `.env` selects `text`. |

Use lowercase `true` or `false` for Boolean settings. The [sample environment](../.env.example) also lists development-only Vite flags.

## Logging and troubleshooting

Tickify writes structured logs to stderr. In Compose, view them with:

~~~sh
docker compose logs --tail=100 tickify
~~~

Use the `category` field to find startup and shutdown events (`lifecycle`), HTTP and streams (`http`), login and origin rejections (`security`), timeout processing (`watchdog`), and migration or storage events (`persistence`). Use `GET /healthz` to check HTTP reachability.

On `SIGTERM` or an interrupt, Tickify closes live streams, finishes requests in progress and the push being sent, then exits. This takes at most about 9 seconds, within Docker's default 10-second stop timeout. Unsent pushes are kept and sent after the next start; a push cut off at the limit may arrive twice.

| Symptom | What to check |
| --- | --- |
| Server exits at startup | Required variables, port conflicts, writable storage and migration messages. |
| Login fails after changing `.env` | An existing account uses its saved password. Use [account recovery](#admin-account-and-recovery) for a lockout. |
| Login shows `Too many attempts` | Five consecutive failed logins trigger a 5-minute in-memory lockout. Wait 5 minutes, restart the server, or set `RATE_LIMIT_ADMIN_LOGIN=false` if another layer protects login or during isolated testing. |
| Login succeeds but the browser loses the session | Use HTTPS if cookies are Secure. Check the public hostname and forwarded scheme, and check browser cookie restrictions for external dashboards. |
| Browser writes return `origin not allowed` | Check the URL and forwarding rules against the [proxy guide](DEPLOYMENT.md#https-reverse-proxy) or check `EXTERNAL_DASHBOARD_URL`. |
| Feed updates arrive late | Check SSE buffering, compression, and timeouts at every proxy hop. |
| Feed or account looks empty after redeploy | Check that the service still uses the original `DATA_DIR` or Compose bind mount. |

## Backup and restore

Back up the SQLite state and retain the associated `SECRET_KEY` in a separate secure location. A simple consistent backup is to stop Tickify, verify it has exited, then archive the whole data directory. Keep any SQLite WAL sidecar that remains with the database. For a live backup, use SQLite's Online Backup API or the SQLite CLI's `.backup` command against the database rather than copying a live file. [SQLite backup documentation](https://sqlite.org/backup.html) · [SQLite WAL documentation](https://www.sqlite.org/wal.html)

For a binary install, stop the server or its service first. The following example uses the default local data path. Substitute your actual path and store the archive outside the data directory with private permissions.

~~~sh
umask 077
backup="tickify-data-$(date -u +%Y%m%dT%H%M%SZ).tar.gz"
tar -czf "$backup" -C .local/data .
tar -tzf "$backup"
~~~

For the example Compose deployment, use the directory containing `docker-compose.yml` and the original data bind mount:

~~~sh
umask 077
backup="tickify-data-$(date -u +%Y%m%dT%H%M%SZ).tar.gz"
docker compose stop tickify
docker compose run --rm --no-deps -T \
  --entrypoint tar tickify -czf - -C /data . > "$backup"
tar -tzf "$backup"
docker compose up -d
~~~

For a restore, leave the original data intact. Stop Tickify and extract a verified archive into a **fresh** data directory or volume, then point the deployment at it. Ensure the runtime user can read and write the restored files. For Compose, use a fresh named volume or a fresh bind mount owned by `10001:10001`. Restore the matching `SECRET_KEY`, start the service, and verify health, administrator access, and a known historical Tick. Use a temporary port and loopback-only access for a restore rehearsal. For a local restore, create a private destination and extract into it before setting `DATA_DIR` to the printed path.

~~~sh
umask 077
restored_data=$(mktemp -d)
tar -xzf "$backup" -C "$restored_data"
printf '%s\n' "$restored_data"
~~~

## Upgrade or roll back

1. Stop the current instance and take a verified [backup](#backup-and-restore).
2. Deploy the newer binary or rebuild the image while preserving the data mount and `SECRET_KEY`.
3. On startup, Tickify applies forward-only migrations. The current database schema is v5. Compatible versioned databases upgrade in place. An incompatible unversioned development database or a database newer than the running binary is rejected. Preserve a copy if startup reports schema incompatibility.
4. Check startup logs, health, login, and a known historical Tick before resuming integrations.

To roll back after a migration, restore the pre-upgrade backup into a fresh directory or volume and start the previous binary or image against that restore. Traffic received after the backup is outside that snapshot.

## Admin account and recovery

Use **Admin → Account** to change the stored password, set up TOTP two-factor authentication, manage browser sessions, and save the single-use recovery codes. Sessions expire after 12 hours. Treat credentials and the secret key as private.

If locked out, set `ADMIN_PASSWORD` to a strong recovery password and stop the running server before resetting. The command restores that password for the existing administrator, clears two-factor authentication, revokes browser sessions, and removes connected-device authorizations and pending pairings.

For a local runner:

~~~sh
./scripts/run.sh admin reset
~~~

For a standalone binary, supply the same runtime environment and data directory as the server, then run `./tickify admin reset`.

For Compose:

~~~sh
docker compose stop tickify
docker compose run --rm --no-deps -T tickify admin reset
docker compose up -d
~~~

Sign in with the recovery password, enable two-factor authentication again, and reconnect any devices you still use.
