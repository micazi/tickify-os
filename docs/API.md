# Ticker API

Use the Ticker API to send Notifications, update Progress, and ask for Decisions from a script or service. A running Tickify instance serves interactive documentation at `/docs` and the OpenAPI document at `/openapi.json`.

## Set up a Ticker

In the dashboard, open **Tickers** and create a Ticker with the Tick types it needs. A Ticker Key is shown once. Store it as a secret and send it with `Authorization: Bearer <Ticker Key>`. A key can act only on behalf of its own Ticker.

The examples use a POSIX shell, curl 7.76 or newer, and `jq`. Use one shell session for the walkthrough. Allow all three Tick types and leave topic restrictions off for these examples. Set the base URL to your instance, with no trailing slash.

~~~sh
TICKIFY_URL=http://127.0.0.1:8080
: "${TICKIFY_KEY:?Set TICKIFY_KEY to your Ticker Key first}"

api() {
  curl --silent --show-error --fail-with-body \
    --header "Authorization: Bearer $TICKIFY_KEY" "$@"
}

run_id="$(date -u +%Y%m%dT%H%M%S)-$$"
~~~

| Method | Path | Successful response |
| --- | --- | --- |
| POST | `/api/v1/notify` | 201. Created Notification. |
| PUT | `/api/v1/progress/{external_id}` | 201 on create, 200 on update or an identical retry. |
| GET | `/api/v1/progress/{external_id}` | 200. Progress and its children, if any. |
| POST | `/api/v1/decide` | 201 on create, 200 on an identical retry. |
| GET | `/api/v1/decisions/{id}` | 200. Current Decision and audit trail. |
| DELETE | `/api/v1/decisions/{id}` | 200. Explicitly cancelled Decision. |

Create and manage Tickers and Topics in the dashboard. Dashboard and device endpoints are outside the public integration contract.

## Notifications

Send an immutable one-time Tick. The response includes its server-generated `id`. Notifications have no status or update operation.

~~~sh
api --request POST "$TICKIFY_URL/api/v1/notify" \
  --header 'Content-Type: application/json' \
  --data '{"title":"Backup finished","priority":"high","url":"https://example.com/backups/42"}'
~~~

## Progress

Use a new external ID for each execution, with 1–64 ASCII letters, digits, underscores or hyphens. Each Tick has its own increasing positive integer `sequence`. Retrying the latest identical request returns the same state, including after completion. An older sequence or different content at the same sequence returns 409. Keep this client sequence separate from the server's `event_sequence`.

### Raw progress with children

Raw mode uses integer units. Create a 1,500-unit parent with two children, update each child through `parent.child`, then complete and read the parent.

~~~sh
raw="$TICKIFY_URL/api/v1/progress/backup-$run_id"

api --request PUT "$raw" --header 'Content-Type: application/json' \
  --data '{"title":"Nightly backup","sequence":1,"progress_type":"raw","raw_total":1500,"children":[{"id":"files","title":"Files","raw_total":500},{"id":"archive","title":"Archive","raw_total":1000}]}'

api --request PUT "$raw.files" --header 'Content-Type: application/json' \
  --data '{"sequence":1,"raw_current":250}'

api --request PUT "$raw.files" --header 'Content-Type: application/json' \
  --data '{"sequence":2,"status":"completed"}'

api --request PUT "$raw.archive" --header 'Content-Type: application/json' \
  --data '{"sequence":1,"status":"completed"}'

api --request PUT "$raw" --header 'Content-Type: application/json' \
  --data '{"sequence":2,"status":"completed"}'

api "$raw"
~~~

### Percentage progress with a child

In percentage mode, each child measures its own completion from 0 to 100 and has an `allocation` in its parent's 100-point budget. Here 50% of a 30-point allocation contributes 15 points to the root.

~~~sh
percent="$TICKIFY_URL/api/v1/progress/deploy-$run_id"

api --request PUT "$percent" --header 'Content-Type: application/json' \
  --data '{"title":"Deploy release","sequence":1,"progress_type":"percentage","children":[{"id":"build","title":"Build package","allocation":30}]}'

api --request PUT "$percent.build" --header 'Content-Type: application/json' \
  --data '{"sequence":1,"percentage":50}'

api "$percent"
~~~

- A standalone root takes `raw_current` or `percentage` for its mode, defaulting to zero. Raw values are bounded integers up to 9007199254740991 and cannot exceed the immutable `raw_total`. Percentages can be fractional. Responses include calculated `progress.percentage` for both modes.
- Child definitions can be bundled at creation or added through `parent.child` while the parent is ongoing and has capacity. The first child can be added only while direct parent progress is zero. There is one child level and a maximum of 50 children. Totals and allocations are immutable.
- A parent with children computes progress from them. It can complete only when its full capacity is allocated and every child has completed. A child failure leaves the parent ongoing until it is explicitly failed or times out.
- Creation starts `ongoing`. Reaching 100% keeps a Tick ongoing. Send `status: "completed"` to finish. Completing a leaf fills it to its total. Send `status: "failed"` to preserve the last value and end the run. Use a new external ID to start again.
- `inactivity_timeout_seconds` defaults to 600 and accepts up to 31,536,000 seconds. Zero disables it. Child updates refresh the parent's activity. Children inherit their parent's topics. Root topics are fixed at creation and may be omitted or repeated unchanged on updates.

## Decisions

A Decision requires a caller-generated `request_id` (1–128 characters), a title, and 2–10 options. Give each option a unique ID of up to 64 characters and a label of up to 120 characters. If supplied, `default_option` must match an option ID. Use the returned server-generated `id` to retrieve or cancel it. Reuse a `request_id` only for an identical retry. Tickify returns the original Decision without extending the deadline. Changed content returns 409.

### Poll or cancel

Supply a future UTC RFC 3339 `deadline_at`. This example uses `jq` to calculate a deadline five minutes from now on both macOS and Linux.

~~~sh
deadline=$(jq -nr 'now + 300 | todateiso8601')
decision_payload=$(jq -cn --arg id "approval-$run_id" --arg deadline "$deadline" '{
  request_id: $id,
  title: "Deploy this release?",
  deadline_at: $deadline,
  options: [{id: "deploy", label: "Deploy"}, {id: "abort", label: "Abort"}],
  default_option: "abort"
}')

decision=$(api --request POST "$TICKIFY_URL/api/v1/decide" \
  --header 'Content-Type: application/json' --data "$decision_payload")
decision_id=$(printf '%s' "$decision" | jq -er '.id')

api "$TICKIFY_URL/api/v1/decisions/$decision_id"

api --request DELETE "$TICKIFY_URL/api/v1/decisions/$decision_id"
~~~

To wait for a human result, repeat the GET until `decision.status` leaves `awaiting_decision`. Use DELETE only while it is pending. Explicit cancellation selects no fallback, even if the request supplied one.

### Hold the connection open

Set `await=true` and send `timeout_seconds` (1–86400) instead of `deadline_at`. This example times out after five seconds unless an administrator answers in the dashboard. When going through a proxy, give the request enough time to receive the result.

~~~sh
await_payload=$(jq -cn --arg id "await-$run_id" '{
  request_id: $id,
  title: "Continue the deployment?",
  timeout_seconds: 5,
  options: [{id: "deploy", label: "Deploy"}, {id: "abort", label: "Abort"}],
  default_option: "abort"
}')

api --max-time 20 --request POST "$TICKIFY_URL/api/v1/decide?await=true" \
  --header 'Content-Type: application/json' --data "$await_payload"
~~~

| Status | Meaning |
| --- | --- |
| `awaiting_decision` | The Decision is pending. |
| `chosen` | A person chose an option. Read `decision.selected_option`. |
| `timed_out` | The deadline passed. `selected_option` records the optional default. |
| `cancelled` | The caller cancelled the Decision or Tickify detected an await disconnection. A detected disconnection can record the default and has reason `client_disconnected`. |

Final states are permanent. A late answer cannot replace a timed-out Decision. A lost connection can take time to detect. Tickify persists the result and audit trail. The caller decides what to execute from the result. Tickify OS sends no Decision webhooks.

If Tickify shuts down gracefully while an await request is open, it returns HTTP 503 and leaves the Decision persisted with its original deadline. After restart, retrieve it with GET if you know its server ID. If you did not receive the ID, retry the same POST with `?await=true`, the original `request_id`, and the original body. The retry returns the same Decision and waits if it is still pending.

## Common fields and Topics

Each Tick has a server ID, type, Ticker identity, title, timestamps, and `event_sequence`. Progress and Decision details are nested in `progress` and `decision`.

- Creation titles are 1–200 characters after trimming. Optional messages are up to 4,000 characters. Priority is `normal` (default), `high` or `urgent`.
- `image_url` is a displayed image. `url` is a related destination. Both are optional on root Ticks. URLs use HTTP or HTTPS and are at most 2,048 characters. Tickify does not fetch them on the server.
- A root can specify up to 20 managed `topics`. Create them first in **Admin → Topics**. Tickify matches names case-insensitively and stores the canonical spelling. A restricted Ticker must include at least one allowlisted topic at creation. Deleting a Topic preserves historical values and removes the Topic from Ticker allowlists.
- On Progress updates, omitting optional fields preserves them. An empty message or image URL clears it.

## Errors

Public operation errors use `application/problem+json`. Use the response status and detail to decide whether to retry.

| Status | Common cause |
| --- | --- |
| 400 | A domain rule failed, such as an unknown Topic on an unrestricted Ticker. |
| 401 | The Ticker Key is missing, invalid, or revoked. |
| 403 | The Ticker lacks permission for that Tick type or Topic. |
| 404 | The resource is missing or belongs to another Ticker. |
| 409 | A conflicting retry, sequence, or lifecycle transition. |
| 422 | The body or parameter fails schema validation. |
| 500 | The server could not complete the request. Check server logs before retrying. |
| 503 | A graceful server shutdown ended a waiting Decision request. Retry with the original request after restart. |

If a browser sends an incompatible `Origin`, Tickify can reject the request with 403 and a plain-text `origin not allowed` body before checking the key. See [deployment configuration](DEPLOYMENT.md#external-dashboard) for permitted dashboard origins.

## Push relay

The push relay delivers alerts to paired phones while the app is closed. It is opt-in: Tickify OS makes no outbound calls until an administrator saves a relay key in **Admin → Push**. Without one, the app keeps its live connection instead. The relay never sees Tick content.

### How it works

1. **Pairing.** The app makes an X25519 key pair and sends the public half as `enc_public_key` in `POST /api/v1/devices/pair`. The response includes the server's Ed25519 public key (`server.sign_public_key`), which the app pins.
2. **Sealing.** For each alert and each device, the server makes an ephemeral X25519 key and derives a key with HKDF-SHA256 (info `tickify-sealed-v1`). It encrypts a small JSON payload of at most 2,048 bytes with ChaCha20-Poly1305, bound to the device ID, and signs the envelope with Ed25519. The result is one base64url string (`sealed`, sealed-v1).
3. **Forwarding.** Tickify OS sends the sealed strings with each device's push token to the relay. The relay checks the envelope format and forwards only the ciphertext to FCM (Android) or APNs (iOS).
4. **Opening.** The phone verifies the signature, decrypts with its private key, and shows the alert. It drops a push that fails either check or is older than 24 hours.

### Relay endpoints

Every call needs `Authorization: Bearer <relay key>` and `Tickify-Instance: <instance id>`. A key binds to the first instance that uses it.

| Method | Path | Accepts | Returns |
| --- | --- | --- | --- |
| GET | `/v1/ping` | No body. | The key's name, the deliverable platforms (`android`, `ios`), and the `plan` block: `name`, `monthly_cap` (null when unlimited), `used_this_month`, `resets_at`. |
| POST | `/v1/push` | `targets`: 1–20 items, each with `platform` (`android` or `ios`), `env` (`fcm`, `apns-sandbox` or `apns-production`), `token`, and `sealed` (at most 3,000 characters). Optional: `urgent`, `collapse_key` (at most 64 characters), `ttl_seconds` (0–86400, default 3600). The body is at most 64 KB. | `results` in request order, each with a `status` and an optional `error` and `retry_after`, plus the `plan` block after the batch. |

Per-target statuses:

- `sent`: delivered to FCM or APNs. Only sent pushes count toward the monthly usage.
- `invalid_token`: the token is dead, so Tickify OS deletes it.
- `retry`: try again later, after `retry_after` seconds when it is set.
- `unsupported`: the relay cannot deliver to that platform yet. Tickify OS keeps the token and skips the relay for it.

Errors use `{"error": "...", "message": "..."}`. A missing, revoked, or wrongly bound key returns 401 (`unauthorized`). The burst limit returns 429 (`rate_limited`) with `Retry-After`. An overloaded or briefly unavailable relay returns 503 (`overloaded` or `unavailable`) with `Retry-After`, and nothing is sent or counted. `GET /healthz` needs no key.

### Tickify OS side

- `PUSH_RELAY_URL` overrides the relay origin (default `https://relay.tickify.dev`). See [Operations](OPERATIONS.md).
- `PUT /api/v1/devices/me/push` (device token) registers the device's push token as `{"env": "fcm" | "apns-sandbox" | "apns-production", "token": "..."}`. `DELETE` on the same path removes it. `GET /api/v1/devices/me` reports `push_relay` status and this month's usage.
- Admin endpoints (dashboard session):
  - `GET /api/v1/admin/push-relay` returns the relay status and key prefix.
  - `PUT /api/v1/admin/push-relay` saves `{"key": "..."}`.
  - `DELETE /api/v1/admin/push-relay` removes the key.
  - `POST /api/v1/admin/push-relay/test` checks the connection.
  - `POST /api/v1/admin/devices/{id}/test-push` sends a test alert to one device.
