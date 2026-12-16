# HTTP API reference

The conduit gateway serves one HTTP listener on a loopback address (default `127.0.0.1:8787`). Five paths under `/_gateway/` are the control and observability API: `status`, `health`, `route`, `spend` and `ui`. Every other path and method is the proxy: conduit forwards it to Anthropic, GLM (Z.ai) or DeepSeek according to the routing mode and the circuit breaker. This page lists, for each endpoint, the accepted methods, the request shape, every validation error the code returns, the response shape field by field and the headers conduit adds. There is no authentication; the only protection is the loopback bind and, for the one state-changing endpoint, an Origin and Content-Type check.

Some error strings in the code contain the Unicode em dash (U+2014). This page shows that character as `{U+2014}`.

## Conventions

- **Base URL.** Examples use `http://127.0.0.1:8787`. Change it with `listen` in `config.toml` or `CLAUDE_GLM_GATEWAY_LISTEN`; it must start with `127.0.0.1` or `localhost`. See [Configuration reference](configuration.md).
- **Error bodies are JSON text with a `text/plain` type.** Every gateway-generated error goes through Go's `http.Error`, which sets `Content-Type: text/plain; charset=utf-8` and `X-Content-Type-Options: nosniff` and appends a newline. The body text is often JSON (`{"error":"..."}` on `/_gateway/route`, an Anthropic-style error envelope on the proxy), but the `Content-Type` header does not say so. Parse the body, not the header.
- **Unrouted methods.** `/_gateway/health` and `/_gateway/ui` answer any method. `/_gateway/status` and `/_gateway/spend` accept only `GET`. `/_gateway/route` accepts `GET` and `POST`.
- **Mux matching.** Paths are registered on a Go `http.ServeMux` without a trailing slash, so `/_gateway/status` matches exactly. Any other path, including `/_gateway/unknown` and `/_gateway/status/`, falls through to the proxy (verified from `Handler()` registration; the proxy then forwards it upstream).

## Endpoint summary

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/_gateway/health` | Liveness probe. |
| `GET` | `/_gateway/status` | Mode, routing hint, breaker snapshot, counters, upstream URLs, last request. |
| `GET` | `/_gateway/route` | Mode, cost policy, pin, selectable models, Jev catalog and recent decisions. |
| `POST` | `/_gateway/route` | Change mode, cost policy or pin. |
| `GET` | `/_gateway/spend` | Usage and cost rollup from the usage ledger, DeepSeek credit, Claude plan windows. |
| any | `/_gateway/ui` | The control page (single self-contained HTML). |
| any | any other path | Proxied to an upstream (for example `POST /v1/messages`). |

## `GET /_gateway/health`

Returns a fixed body. It does not touch the breaker, the router or the ledger.

**Response:** `200 OK`, `Content-Type: application/json`.

```json
{"ok":true}
```

Any method returns the same response.

```bash
curl -s http://127.0.0.1:8787/_gateway/health
```

## `GET /_gateway/status`

Reports the gateway's routing state and counters. The body is indented JSON.

**Errors:**

| Status | Body | When |
|---|---|---|
| 405 | `method not allowed` | Method is not `GET`. |

**Response:** `200 OK`, `Content-Type: application/json`. Shape is `metrics.StatusResponse`.

| Field | Type | Description |
|---|---|---|
| `listen` | string | The configured listen address. |
| `routing` | string | Coarse routing hint. When a provider is pinned, this is the pinned provider. Otherwise `breaker.RoutingProvider`: the configured failover tier (`glm` or `deepseek`) if any breaker entry is OPEN and inside its window, `probe` if an entry is in PROBE and none is OPEN, else `anthropic`. See the note below. |
| `breaker` | object | Breaker snapshot. See [Breaker snapshot](#breaker-snapshot). |
| `counts` | object | Process-lifetime counters. See [Counters](#counters). |
| `upstream` | object | Upstream base URLs keyed by provider: `anthropic`, `glm`, and `deepseek` only when `DEEPSEEK_API_KEY` is set. |
| `last_request` | object | Most recent proxied model call: `provider`, `upstream_model`, `at` (RFC 3339, UTC, second precision). Omitted until a request with a non-empty `model` field has been served. |
| `forced_provider` | string | Pinned provider. Omitted when empty. |
| `forced_model` | string | Pinned model. Omitted when empty. |
| `failover_provider` | string | Effective failover tier: `deepseek` only when `[breaker] failover_provider = "deepseek"` and a DeepSeek key is set, otherwise `glm`. |
| `mode` | string | `auto`, `pinned` or `jev`. |
| `cost_policy` | string | Jev sub-mode: `quality`, `balanced` or `budget`. Reported in every mode; only `jev` mode acts on it. |
| `jev_enabled` | bool | True when a TypeSafe key is configured, so `jev` mode can be selected. |

> **Note:** `routing` uses the configured `failover_provider` value as given to the breaker at startup, while `failover_provider` in this payload degrades `deepseek` to `glm` when no DeepSeek key is set. With `failover_provider = "deepseek"` and no key, an OPEN entry shows `routing: "deepseek"` although traffic is served by GLM.

### Breaker snapshot

`breaker` is `breaker.Snapshot`. OPEN entries whose window has passed are omitted.

| Field | Type | Description |
|---|---|---|
| `entries` | object | Map from `<upstream>\|<model>` (for example `anthropic\|claude-sonnet-5`; an empty model is `*`) to an entry. |
| `entries.*.state` | string | `OPEN` or `PROBE`. (A CLOSED model has no entry.) |
| `entries.*.until` | string | RFC 3339 time the open window ends. |
| `entries.*.reason` | string | Classifier reason that opened the entry, for example `429_` or `billing_error`; prefixed `proactive_` when opened by the proactive thresholds on a 2xx. |
| `entries.*.opened_at` | string | When the entry first opened (kept across refreshes while OPEN). |
| `entries.*.last_change` | string | Last state change. |
| `last_quota` | object | Last quota event: `at`, `model`, `reason`. Omitted when none. |
| `forced_provider` | string | Same as the top-level field. Omitted when empty. |
| `forced_model` | string | Same as the top-level field. Omitted when empty. |
| `mode` | string | Same as the top-level field. |
| `cost_policy` | string | Same as the top-level field. |

### Counters

`counts` is `metrics.Counters`. All counters reset when the process restarts.

| Field | Type | Description |
|---|---|---|
| `anthropic_requests` | int | Responses written from Anthropic (any status). |
| `glm_requests` | int | Responses written from GLM. |
| `deepseek_requests` | int | Responses written from DeepSeek. |
| `failovers` | int | Requests that hit an Anthropic quota response and were replayed on the failover tier. Requests served by the failover tier because the breaker was already OPEN are not counted. |
| `transient_retries` | int | Anthropic retry attempts after a transient error. |
| `jev_decisions` | int | Calls that entered the Jev gate (one per routed call, including fail-open). |
| `jev_fail_open` | int | Jev-gate calls that fell back to auto routing. |
| `started_at` | string | Process start time, RFC 3339 UTC. |

**Example:**

```bash
curl -s http://127.0.0.1:8787/_gateway/status
```

```json
{
  "listen": "127.0.0.1:8787",
  "routing": "anthropic",
  "breaker": {
    "entries": {},
    "mode": "auto",
    "cost_policy": "quality"
  },
  "counts": {
    "anthropic_requests": 0,
    "glm_requests": 0,
    "deepseek_requests": 0,
    "failovers": 0,
    "transient_retries": 0,
    "jev_decisions": 0,
    "jev_fail_open": 0,
    "started_at": "2026-12-16T11:39:07.913424Z"
  },
  "upstream": {
    "anthropic": "https://api.anthropic.com",
    "glm": "https://api.z.ai/api/anthropic"
  },
  "failover_provider": "glm",
  "mode": "auto",
  "cost_policy": "quality",
  "jev_enabled": true
}
```

## `GET /_gateway/route`

Reports routing configuration and the Jev router's state. The body is indented JSON.

**Response:** `200 OK`, `Content-Type: application/json`.

| Field | Type | Description |
|---|---|---|
| `mode` | string | `auto`, `pinned` or `jev`. |
| `cost_policy` | string | `quality`, `balanced` or `budget`. |
| `forced_provider` | string | Pinned provider, `""` when none. Always present. |
| `forced_model` | string | Pinned model, `""` when none or when the pin keeps the tier's own mapping. Always present. |
| `available` | object | Static list of selectable models per provider, for the UI: `anthropic` (`claude-fable-5-1`, `claude-opus-5-5`, `claude-opus-5`, `claude-sonnet-5`, `claude-haiku-4-5`), `glm` (`glm-5.3`, `glm-5.3-flash`, `glm-5.2`, `glm-4.5-air`), `deepseek` (`deepseek-v4-pro`, `deepseek-v4-flash`). Not filtered by configured keys. |
| `jev` | object | Router snapshot. See below. |
| `last_request` | object or null | Same object as in `/_gateway/status`. `null` until the first model call. |

`jev` fields:

| Field | Type | Description |
|---|---|---|
| `enabled` | bool | True when a TypeSafe key is configured. |
| `catalog` | array | The configured Jev catalog (`[[jev.catalog]]` or the built-in default), returned even when Jev is disabled. Each entry: `provider`, `model`, `profile`, and when non-zero `price_in`, `price_out`, `price_cache_read`, `price_cache_write` (USD per million tokens), `tier` (`light`, `standard` or `heavy`). |
| `recent` | array | Up to 50 most recent routing decisions, newest first, from an in-memory ring of 200. Each element has the same shape as a `decisions.jsonl` line; see [Logs and files reference](logs-and-files.md#decisionsjsonl). Empty after a restart. |

```bash
curl -s http://127.0.0.1:8787/_gateway/route
```

Abbreviated response (catalog shortened):

```json
{
  "available": {
    "anthropic": ["claude-fable-5-1", "claude-opus-5-5", "claude-opus-5", "claude-sonnet-5", "claude-haiku-4-5"],
    "deepseek": ["deepseek-v4-pro", "deepseek-v4-flash"],
    "glm": ["glm-5.3", "glm-5.3-flash", "glm-5.2", "glm-4.5-air"]
  },
  "cost_policy": "balanced",
  "forced_model": "",
  "forced_provider": "",
  "jev": {
    "enabled": true,
    "catalog": [
      {
        "provider": "anthropic",
        "model": "claude-sonnet-5",
        "profile": "Strong general implementation: cross-file refactors, feature work with clear requirements, robust tests.",
        "price_in": 2,
        "price_out": 10,
        "price_cache_read": 0.2,
        "price_cache_write": 2.5,
        "tier": "standard"
      }
    ],
    "recent": [
      {
        "at": "2026-12-16T12:39:58.101066+01:00",
        "requested_model": "claude-sonnet-5",
        "provider": "anthropic",
        "model": "claude-haiku-4-5",
        "step": "user_turn",
        "lease": "one_call",
        "source": "tier",
        "reason": "jev: no model answer",
        "tier": "light",
        "tier_evidence": 2,
        "cost_policy": "balanced",
        "est_input_usd": 0.000028,
        "baseline_input_usd": 0.000056,
        "latency_ms": 6
      }
    ]
  },
  "last_request": {
    "at": "2026-12-16T11:39:58Z",
    "provider": "anthropic",
    "upstream_model": "claude-haiku-4-5"
  },
  "mode": "jev"
}
```

## `POST /_gateway/route`

Changes the routing mode, the Jev cost policy or the provider pin. Every accepted change is persisted to `state.json` immediately and survives restarts.

### Request checks (CSRF guard)

`routePostAllowed` runs before the body is read, in this order:

1. **Origin.** If the request has an `Origin` header, its scheme must be `http` (or `https` on a TLS connection) and its host must equal the request's `Host` header, compared case-insensitively. Otherwise the request fails with 403. A request without `Origin` (curl, `conduitctl`, the control page's same-origin `fetch`) passes. `http://localhost:8787` and `http://127.0.0.1:8787` are different origins: the Origin must match the host the client actually used.
2. **Content-Type.** The media type (parameters such as `charset` are ignored) must be `application/json` or `application/x-www-form-urlencoded`. A missing or any other type, including `text/plain`, fails with 415. `application/x-www-form-urlencoded` is accepted because a bare `curl -d '{...}'` sends it; the body is parsed as JSON either way.

### Request body

A JSON object, read from the first 4 KiB of the body. Unknown fields are ignored.

| Field | Type | Description |
|---|---|---|
| `clear` | bool | `true` removes any pin and sets mode `auto`. |
| `provider` | string | Pins this provider: `anthropic`, `glm` or `deepseek`. Sets mode `pinned`. `""` is the same as omitting it. |
| `model` | string | Model sent to the pinned provider. Optional; empty keeps the provider's own model mapping. Used only with `provider`. |
| `mode` | string | `auto`, `pinned` or `jev`. `""` is the same as omitting it. |
| `cost_policy` | string | Jev sub-mode: `quality`, `balanced` or `budget`. Valid with `mode: "jev"` or on its own. `""` is the same as omitting it. |

### Evaluation order

After the checks above, the handler validates in this order and stops at the first error:

1. Body is not valid JSON: 400.
2. `mode` is set and is not `auto`, `pinned` or `jev`: 400.
3. `cost_policy` is set and is not `quality`, `balanced` or `budget`: 400.
4. `cost_policy` is set together with `clear: true`, a non-empty `provider`, or a `mode` other than `jev`: 400.

Then the first matching rule applies:

| Rule | Condition | Effect |
|---|---|---|
| 1 | `cost_policy` set, `mode` absent | Sets the cost policy. Mode and pin are unchanged (the policy is stored even outside `jev` mode). |
| 2 | `clear: true` | Removes the pin, sets mode `auto`. Any `mode` in the same body is ignored. |
| 3 | `provider` non-empty | `mode` must be absent or `pinned`, else 400. `deepseek` requires a DeepSeek key, else 400. Any other unknown provider: 400. On success pins `provider` with `model` and sets mode `pinned`. |
| 4 | `mode: "jev"` | Requires a TypeSafe key, else 400. Applies `cost_policy` if given, then sets mode `jev` and removes any pin. Without `cost_policy` the stored policy is kept. |
| 5 | `mode: "pinned"` | Requires an existing pin (a `forced_provider` from an earlier pin), else 400. Sets mode `pinned`. |
| 6 | anything else (`{}`, `{"mode":"auto"}`, `{"provider":""}`) | Removes the pin, sets mode `auto`. |

### Errors

| Status | Body (exact) | Cause |
|---|---|---|
| 403 | `{"error":"cross-origin request rejected"}` | `Origin` present and not this gateway. |
| 415 | `{"error":"Content-Type must be application/json"}` | Content type is neither `application/json` nor `application/x-www-form-urlencoded`. The message names only JSON, although form-encoded is also accepted. |
| 400 | `{"error":"bad json"}` | Body is empty, not JSON, or truncated by the 4 KiB read limit. |
| 400 | `{"error":"mode must be auto\|pinned\|jev"}` | Unknown `mode`. |
| 400 | `{"error":"cost_policy must be quality\|balanced\|budget"}` | Unknown `cost_policy`. |
| 400 | `{"error":"cost_policy applies to jev mode only"}` | `cost_policy` with `clear`, `provider`, or a non-`jev` `mode`. |
| 400 | `{"error":"provider implies pinned mode; drop mode or use pinned"}` | `provider` with `mode` `auto` or `jev`. |
| 400 | `{"error":"deepseek tier disabled (no DEEPSEEK_API_KEY)"}` | Pinning `deepseek` without a DeepSeek key. |
| 400 | `{"error":"provider must be anthropic\|glm\|deepseek or use clear"}` | Unknown `provider`. |
| 400 | `{"error":"jev disabled (no TYPESAFE_API_KEY)"}` | `mode: "jev"` without a TypeSafe key. |
| 400 | `{"error":"pinned mode needs provider"}` | `mode: "pinned"` with no existing pin. |
| 405 | `method not allowed` | Method is neither `GET` nor `POST`. |

The `\|` in the table is a literal `|` in the body.

### Response

`200 OK`, `Content-Type: application/json`, one line (not indented). All five keys are always present.

| Field | Type | Description |
|---|---|---|
| `status` | string | Always `ok`. |
| `mode` | string | Mode after the change. |
| `cost_policy` | string | Cost policy after the change. |
| `provider` | string | Pinned provider after the change, `""` when none. |
| `model` | string | Pinned model after the change, `""` when none. |

### Examples

Switch to Jev with the balanced cost policy:

```bash
curl -s -H 'Content-Type: application/json' \
  -d '{"mode":"jev","cost_policy":"balanced"}' \
  http://127.0.0.1:8787/_gateway/route
```

```json
{"cost_policy":"balanced","mode":"jev","model":"","provider":"","status":"ok"}
```

Change only the cost policy (mode is kept):

```bash
curl -s -d '{"cost_policy":"budget"}' http://127.0.0.1:8787/_gateway/route
```

Pin GLM with a specific model:

```bash
curl -s -d '{"provider":"glm","model":"glm-5.3"}' http://127.0.0.1:8787/_gateway/route
```

```json
{"cost_policy":"budget","mode":"pinned","model":"glm-5.3","provider":"glm","status":"ok"}
```

Back to automatic routing:

```bash
curl -s -d '{"clear":true}' http://127.0.0.1:8787/_gateway/route
```

A foreign origin is refused:

```bash
curl -si -H 'Origin: http://evil.example' -d '{}' http://127.0.0.1:8787/_gateway/route
```

```
HTTP/1.1 403 Forbidden
Content-Type: text/plain; charset=utf-8
X-Content-Type-Options: nosniff

{"error":"cross-origin request rejected"}
```

## `GET /_gateway/spend`

Returns the usage and cost rollup read from the usage ledger (`usage.jsonl`), plus the DeepSeek credit balance and the Claude plan windows when those sources are available. The body is indented JSON.

**Query parameters:**

| Parameter | Default | Range | Description |
|---|---|---|---|
| `days` | 14 | 1 to 366 | Days of per-day history, including today. A non-integer value uses the default; an out-of-range value is clamped. |
| `recent` | 40 | 0 to 200 | Number of newest ledger records in `recent`. Same parsing rules. |

**Errors:**

| Status | Body | When |
|---|---|---|
| 405 | `method not allowed` | Method is not `GET`. |

The external reads never fail the request; their errors appear as fields in the payload.

**Response headers:** `Content-Type: application/json`, `Cache-Control: no-store`.

**Response body** (`usage.Spend`):

| Field | Type | Description |
|---|---|---|
| `now` | string | Server time, RFC 3339 UTC. |
| `day` | string | Today's local calendar day, `YYYY-MM-DD`, in the gateway's local time zone. |
| `today` | object | Totals for today. See [Totals](#totals). |
| `today_paid_usd` | number | Same as `today.paid_usd`. |
| `providers` | object | Today's totals per provider (`anthropic`, `glm`, `deepseek`). Only providers with records today appear. |
| `hours` | array | 24 objects, index = local hour of day. Each maps provider to today's request count in that hour. |
| `days` | array | Per-day rollups, oldest first, for days in the window that have at least one record. Each: `day`, `totals` ([Totals](#totals)), `providers` (map of Totals), `hours` (24 maps, as above). |
| `recent` | array | Newest ledger records first, at most `recent`. Same shape as a `usage.jsonl` line; see [Logs and files reference](logs-and-files.md#usagejsonl). |
| `since` | string | Timestamp of the oldest record read. Omitted when the ledger is empty. |
| `truncated` | bool | True when the ledger file exceeded 32 MiB and only its newest 32 MiB was read. Omitted when false. |
| `deepseek_requests` | int | Today's DeepSeek requests. |
| `deepseek_failovers` | int | Today's DeepSeek requests flagged as failover. |
| `deepseek_balance` | object | DeepSeek credit: `usd` (USD total balance), `at` (read time, UTC). Omitted when no DeepSeek key or no `balance_url`, or when no read has ever succeeded. A failed refresh keeps the last good value. Cached for `balance_cache_seconds` (default 120). |
| `deepseek_balance_error` | string | Last balance read error, for example `deepseek balance: HTTP 401`. Other values: `deepseek balance: request failed`, `deepseek balance: read failed`, `deepseek balance: unexpected payload`, `deepseek balance: unexpected total`, `deepseek balance: no USD balance`. Omitted when none. |
| `claude` | object | Claude plan quota from `quota-axi`. Omitted when `[spend] claude_quota = false`, when `quota-axi` is not on `PATH`, or when it reports Claude as not set up. See below. |
| `claude_error` | string | `quota-axi failed` or `quota-axi: unexpected output`. Omitted when none. |
| `serving` | object | Last model call: `provider`, `upstream_model` (omitted when empty), `at` (UTC). Omitted until a model call has been served. |

`claude` fields:

| Field | Type | Description |
|---|---|---|
| `plan` | string | Plan name from `quota-axi`. Omitted when empty. |
| `status` | string | Provider status from `quota-axi`. Omitted when empty. |
| `windows` | array | Rate windows: `id` (for example `five_hour`, `seven_day`), `label`, `kind`, `percent_remaining`, `resets_at`. Optional fields are omitted when unknown. |
| `extra_usage` | object | Pay-as-you-go usage beyond the plan: `spent_usd`, `limit_usd`. Omitted when `quota-axi` reports no such window. |

`quota-axi` runs as `quota-axi --provider claude --json --max-age 2m --no-credential-refresh` with a 20 s timeout, and its result is cached for 2 minutes.

### Totals

| Field | Type | Description |
|---|---|---|
| `requests` | int | Ledger records. |
| `input` | int | Input tokens (excluding cache reads and writes). |
| `output` | int | Output tokens. |
| `cache_read` | int | Cache-read input tokens. |
| `cache_write` | int | Cache-creation input tokens. |
| `tokens` | int | Sum of the four token counts. |
| `usd` | number | Sum of `usd` over all records. |
| `paid_usd` | number | Sum of `usd` over records whose `billing` is not `subscription`. |
| `failovers` | int | Records with `failover: true`. |
| `subscription_requests` | int | Records with `billing: "subscription"`. |

```bash
curl -s 'http://127.0.0.1:8787/_gateway/spend?days=1&recent=1'
```

Abbreviated response (`hours` arrays shortened):

```json
{
  "now": "2026-12-16T11:39:42Z",
  "day": "2026-12-16",
  "today": {
    "requests": 2, "input": 24, "output": 6, "cache_read": 0, "cache_write": 0,
    "tokens": 30, "usd": 0, "paid_usd": 0, "failovers": 0, "subscription_requests": 2
  },
  "today_paid_usd": 0,
  "providers": {
    "anthropic": {"requests": 1, "input": 12, "output": 3, "cache_read": 0, "cache_write": 0, "tokens": 15, "usd": 0, "paid_usd": 0, "failovers": 0, "subscription_requests": 1}
  },
  "hours": [{}, {}, {"anthropic": 1}],
  "days": [
    {"day": "2026-12-16", "totals": {"requests": 2}, "providers": {}, "hours": []}
  ],
  "recent": [
    {
      "at": "2026-12-16T11:39:37.666776Z",
      "provider": "glm",
      "requested_model": "claude-sonnet-5",
      "upstream_model": "glm-5.3",
      "in": 12, "out": 3, "cache_read": 0, "cache_write": 0,
      "usd": 0,
      "billing": "subscription",
      "failover": false,
      "request_id": "msg_example",
      "model_source": "response"
    }
  ],
  "since": "2026-12-16T11:39:37.641821Z",
  "deepseek_requests": 0,
  "deepseek_failovers": 0,
  "deepseek_balance_error": "deepseek balance: HTTP 401",
  "serving": {"provider": "glm", "upstream_model": "glm-5.3", "at": "2026-12-16T11:39:37.666828Z"}
}
```

## `/_gateway/ui`

Serves the embedded control page (`uiHTML`) with `200 OK` and `Content-Type: text/html; charset=utf-8` for any method. The page calls `GET /_gateway/status`, `GET /_gateway/route`, `POST /_gateway/route` (with `content-type: application/json`) and `GET /_gateway/spend` from the same origin.

```bash
open http://127.0.0.1:8787/_gateway/ui
```

## Proxy (all other paths)

Any request whose path is not one of the five above is handled by `handleProxy` and forwarded upstream. In practice this is `POST /v1/messages` from Claude Code or OpenCode, but any path and method is forwarded (for example a browser's `GET /favicon.ico`).

### Request

- **Body.** Read whole, up to 32 MiB (`maxProxyBodyBytes`). The JSON field `model` is extracted; a body that is not a JSON object yields an empty model.
- **Body changes.** On the Anthropic path the body is forwarded byte-identical, except that in `jev` mode a pick of a different Claude model rewrites `model`. On GLM and DeepSeek the `model` value is rewritten (model map, pin, Jev pick or failover model). DeepSeek also gets the `Artifact` tool removed, deferred `tool_definition` blocks inlined as `tool_reference`, and thinking disabled when a tool-bearing history has an assistant turn without an echoed thinking block (`prepareDeepSeekBody`).
- **Path.** Appended to the upstream base URL's path (for example `/v1/messages` becomes `https://api.z.ai/api/anthropic/v1/messages`). The query string is kept.
- **Request headers.** Copied, minus `Connection`, `Keep-Alive`, `Proxy-Authenticate`, `Proxy-Authorization`, `TE`, `Trailers`, `Transfer-Encoding`, `Upgrade`, `Content-Length` and `Host`. On the GLM and DeepSeek paths, inbound `Authorization`, `X-Api-Key` and `Anthropic-Beta` are removed, `Authorization: Bearer <provider key>` and `X-Api-Key: <provider key>` are set, and `Anthropic-Version: 2023-06-01` is added if absent. On the Anthropic path the inbound credential is forwarded unchanged.
- **Local marker token.** A request whose `Authorization` is `Bearer <token>` or whose `X-Api-Key` is `<token>`, where `<token>` is `CONDUIT_LOCAL_TOKEN` (default `conduit-local`), is routed straight to `CONDUIT_LOCAL_PROVIDER` (default `glm`), unless a pin is active. If that provider is `deepseek` and no DeepSeek key is set, the request falls through to the breaker path.

### Routing order

`handleProxy` takes the first branch that applies:

1. A pin (`forced_provider`): serve that provider. Pinning `anthropic` also suppresses quota failover.
2. The local marker token: serve `CONDUIT_LOCAL_PROVIDER`.
3. `jev` gate: mode is `jev`, the requested model's breaker state is not PROBE, not (`[jev] plan_first` and the state is OPEN), Jev is enabled, the body has a `model`, and the method is `POST`. Jev picks a candidate, or the call fails open to step 4.
4. Breaker state for `anthropic|<model>`: CLOSED serves Anthropic, PROBE serves Anthropic as the probe, OPEN serves the failover tier.

### Gateway-generated errors

These responses are produced by conduit itself (not passed through from an upstream). All use `Content-Type: text/plain; charset=utf-8`.

| Status | Body (exact) | Cause |
|---|---|---|
| 413 | `{"type":"error","error":{"type":"gateway_error","message":"request body exceeds the 32 MiB gateway limit"}}` | Body larger than 32 MiB. Nothing is sent upstream and no request log line is written. |
| 400 | `failed to read body` | Any other error reading the inbound body. Not logged. |
| 502 | `{"type":"error","error":{"type":"gateway_error","message":"route forced to deepseek but DEEPSEEK_API_KEY is unset"}}` | Pinned to `deepseek` (from persisted state) and no DeepSeek key. |
| 502 | `{"type":"error","error":{"type":"gateway_error","message":"no GLM model mapping for \"<model>\" and default_model unset"}}` | GLM path, no Jev or pin override, no `[glm.model_map]` match and no `default_model`. `<model>` is Go `%q`-quoted. |
| 502 | `{"type":"error","error":{"type":"gateway_error","message":"no DeepSeek model mapping for \"<model>\" and default_model unset"}}` | Same for DeepSeek, when not a quota failover. |
| 502 | Redacted Go transport error, for example `Post "http://127.0.0.1:1/v1/messages": dial tcp 127.0.0.1:1: connect: connection refused` | Anthropic unreachable on every attempt; or GLM unreachable and no DeepSeek tier; or DeepSeek unreachable. |
| 502 | `upstream anthropic unreachable` | Anthropic failed with no response and no recorded error (fallback text). |

### Upstream errors

A non-2xx upstream response is buffered (up to 8 MiB) and classified before anything is written to the client:

- **Anthropic quota** (for example a 429 with `anthropic-ratelimit-unified-*` headers, or a 403 billing error): the breaker opens for the model actually sent, and the request is replayed on the failover tier unless pinned to `anthropic`.
- **Anthropic transient** (5xx, 529, throttles without unified headers): retried up to `max_transient_retries` times (default 2) with jittered backoff; if all attempts fail, the last upstream response is passed through.
- **Anthropic auth, client error, other**: passed through unchanged.
- **GLM** 401, 403, 408, 429 or 5xx, or unreachable: retried on DeepSeek when a DeepSeek key is set; otherwise passed through.
- **DeepSeek** errors: passed through.

Passed-through responses keep the upstream status, headers (minus `Connection`, `Keep-Alive`, `Transfer-Encoding`, `Proxy-Connection`) and body, and carry the conduit headers below.

### Response headers conduit adds

| Header | Value | When |
|---|---|---|
| `X-Conduit-Provider` | `anthropic`, `glm` or `deepseek` | Every response written from an upstream, success or error. Not on gateway-generated errors. |
| `X-Conduit-Decision` | `jev`, `lease`, `sticky`, `low_confidence`, `tier` or `fail_open` | Calls that entered the `jev` gate. Set before the upstream call, so it is also present on an upstream or gateway error for that call. Absent in `auto` and `pinned` modes, on a due half-open probe, while `plan_first` is on and the requested model is OPEN, and for model-less or non-`POST` requests. |
| `X-Conduit-Notice` | `glm-failover` or `deepseek-failover` | The 2xx reply of the request that tripped the failover, when the chat notice is enabled (`CONDUIT_NOTIFY` and `CONDUIT_CHAT_NOTICE` not `0`). The reply's first assistant text is prefixed with the notice and `Content-Length` is dropped. Requests served by the failover tier because the breaker was already OPEN do not get it. |
| `X-Accel-Buffering` | `no` | Upstream response is `text/event-stream`. |
| `Cache-Control` | `no-cache` | Upstream response is `text/event-stream` (overrides the upstream value). |

The chat notice text is `[conduit] Switched to GLM (Z.ai) {U+2014} Anthropic plan quota is open. This reply is served by GLM.` or `[conduit] Switched to DeepSeek {U+2014} Anthropic quota is open and GLM failed. This reply is served by DeepSeek.`, each followed by two newlines.

### Side effects

- A successful reply's `usage` is parsed as it streams and appended to `usage.jsonl` (see [Logs and files reference](logs-and-files.md#usagejsonl)).
- Every proxied request that reaches a serve function writes one `request` line to the gateway log.
- Non-2xx upstream responses are appended to `upstream-errors.jsonl` when capture is on.
- In `jev` mode, every routed call appends one line to `decisions.jsonl`.

### Example

```bash
curl -si http://127.0.0.1:8787/v1/messages \
  -H 'Content-Type: application/json' \
  -H 'x-api-key: <your-key>' \
  -H 'anthropic-version: 2023-06-01' \
  -d '{"model":"claude-sonnet-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}'
```

In `jev` mode the response headers include, for example:

```
HTTP/1.1 200 OK
X-Conduit-Decision: tier
X-Conduit-Provider: anthropic
```

## Sources

- `internal/proxy/proxy.go`: `Handler`, `handleRoute`, `routePostAllowed`, `sameOrigin`, `availableModels`, `jevSnapshot`, `lastRequestSnapshot`, `handleUI`, `handleStatus`, `handleProxy`, `jevCandidates`, `serveAnthropic`, `serveGLM`, `serveDeepSeek`, `serveFailover`, `tryDeepSeek`, `shouldFallToDeepSeek`, `usesLocalToken`, `failoverProvider`, `roundTrip`, `writeUpstream`, `spendRecorder`, `logRequest`, `copyHeaders`, `extractModel`, `prepareDeepSeekBody`, `maxProxyBodyBytes`
- `internal/proxy/spend.go`: `handleSpend`, `queryInt`
- `internal/proxy/ui.go`: `uiHTML` (fetch calls)
- `internal/metrics/metrics.go`: `Counters`, `StatusResponse`
- `internal/breaker/breaker.go`: `Entry`, `LastQuotaEvent`, `Snapshot`, `Key`, `Snapshot` method, `RoutingProvider`, `SetFailoverProvider`
- `internal/route/router.go`: `Decision`, `Recent`, source constants
- `internal/route/mode.go`: `ParseMode`; `internal/route/cost.go`: `ParseCostPolicy`
- `internal/config/config.go`: `Candidate`, `Default`, `Load`
- `internal/usage/spend.go`: `Spend`, `Serving`, `BuildSpend`; `internal/usage/rollup.go`: `Totals`, `Day`, `Read`; `internal/usage/sources.go`: `Balance`, `BalanceClient.Get`, `BalanceClient.fetch`, `parseBalance`, `ClaudeQuota`, `QuotaWindow`, `ExtraUsage`, `QuotaClient.Claude`, `runQuotaAXI`, `parseClaudeQuota`
- `internal/announce/announce.go`: `DefaultNotice`, `DeepSeekNotice`
- `cmd/gateway/main.go`: `main`
- Verified against a locally built gateway with placeholder keys and a stub upstream (responses and headers shown above).
