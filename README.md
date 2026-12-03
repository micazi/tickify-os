<picture>
  <source media="(prefers-color-scheme: dark)" srcset="web/public/logo-dark.webp">
  <img src="web/public/logo.webp" alt="Tickify" width="180">
</picture>

# Tickify OS

A self-hosted notification server for scripts, cron jobs, and services. Send a **Notification** when a job finishes, stream **Progress** while it runs, or ask someone for a **Decision** before it continues. The live dashboard and SQLite storage ship in one Go binary.

[![Go 1.26.10+](docs/badges/go.svg)](go.mod)
[![Docker Compose](docs/badges/compose.svg)](#quickstart)
[![OpenAPI reference](docs/badges/openapi.svg)](docs/API.md)

## Why I built Tickify

I manage about a dozen servers, so I tried several self-hosted notification tools. None of their interfaces felt quite right to me, and getting the updates I wanted felt clunky. To see how a long-running job was doing, I had to SSH back in or have the script bombard my phone with notifications. And when a script needed a simple yes or no, I had to jump back into SSH just to answer it.

I wanted one place to get quick updates, watch jobs make progress, and answer questions so scripts could carry on. That's why I built Tickify.

**Coming soon** · [Tickify Cloud](https://tickify.dev) · [Try Tickify in a cloud sandbox](https://tryit.tickify.dev)

## Quickstart

Create the host data directory (`tickify-data` for the prebuilt image or `data` for a source build) and make it writable by container UID/GID `10001:10001`. See the [deployment guide](docs/DEPLOYMENT.md#docker-compose) for setup and port details.

### Use a prebuilt image

Save [docker-compose.prod.yaml](docker-compose.prod.yaml) as `docker-compose.yml` and [.env.example](.env.example) as `.env` in the same directory. The Compose file pulls `ghcr.io/micazi/tickify-os:latest`.

In `.env`, set `ADMIN_USER`, choose a strong `ADMIN_PASSWORD`, and generate a stable `SECRET_KEY` with `openssl rand -hex 32`. Set `HOST=0.0.0.0` and `DATA_DIR=/data` for Docker (and optionally `SERVER_TITLE` for a friendly mobile pairing name), then run:

```sh
docker compose up -d
```

### For the builders out there

```sh
git clone https://github.com/micazi/tickify-os.git
cd tickify-os
cp .env.example .env
cp docker-compose.dev.yaml docker-compose.yml
```

In `.env`, set `ADMIN_USER`, choose a strong `ADMIN_PASSWORD`, and set `SECRET_KEY` to a stable secret of at least 32 characters. You can generate one with `openssl rand -hex 32`. Set `HOST=0.0.0.0` and `DATA_DIR=/data`.

```sh
docker compose up -d --build
```

Open [the dashboard](http://127.0.0.1:8080) and sign in with the credentials from `.env`. See the [deployment guide](docs/DEPLOYMENT.md) for other install options and HTTPS.

### Send your first Tick

With curl 7.76 or newer installed, open **Tickers** in the dashboard. Create a Ticker with **Notification** allowed and leave its topics unrestricted for this example. Copy the key when it appears. Set `TICKIFY_KEY` to that value in your shell, then send a Tick:

```sh
curl --fail-with-body --silent --show-error \
  --request POST 'http://127.0.0.1:8080/api/v1/notify' \
  --header "Authorization: Bearer ${TICKIFY_KEY:?Set your Ticker Key first}" \
  --header 'Content-Type: application/json' \
  --data '{"title":"Backup finished","message":"Your first Tick is live."}'
```

The API returns HTTP 201 and the Tick appears in the live feed. The [Ticker API guide](docs/API.md) walks through Progress and Decisions. A running instance also serves interactive documentation at `/docs` and the machine-readable contract at `/openapi.json`.

## Guides

| I want to…                                                    | Read                                  |
| ------------------------------------------------------------- | ------------------------------------- |
| Run from source or behind HTTPS                               | [Deploy Tickify](docs/DEPLOYMENT.md)  |
| Change configuration, back up SQLite, or recover admin access | [Operate Tickify](docs/OPERATIONS.md) |
| Integrate a script or service                                 | [Ticker API](docs/API.md)             |
| Work on the Go server or SolidJS dashboard                    | [Development](docs/DEVELOPMENT.md)    |

## License

Tickify OS is licensed under the **GNU Affero General Public License v3.0 or later (`AGPL-3.0-or-later`)**. See the [LICENSE](./LICENSE) file for the full text.

Copyright © 2026 [Michael Aziz (Micazi)](https://micazi.dev).

### Commercial Licensing

If your organization cannot comply with the terms of the AGPL-3.0 and requires a commercial license for closed-source or internal enterprise use, please reach out via [tickify.dev](https://tickify.dev) or [micazi.dev](https://micazi.dev).
