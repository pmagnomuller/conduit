# Logs and files reference

This page lists every file the conduit gateway reads or writes, and the files its setup scripts manage around it: the config and `.env` it reads at startup, the persisted routing state (`state.json`), the three JSONL logs it appends to (`decisions.jsonl`, `usage.jsonl`, `upstream-errors.jsonl`), the paid-spend alert state, the status-line route file (`route.json`), the process log (`gateway.log`) and the launchd agent. For each file you get its default path and how to change it, the permissions conduit creates it with, how it is written (append, atomic replace), its rotation, and its record schema field by field. Paths assume the defaults; `~` is the user's home directory.

Some strings in the code contain the Unicode em dash (U+2014). This page shows that character as `{U+2014}`.

## File summary

| File | Default path | Access | Mode | Written how | Rotation |
|---|---|---|---|---|---|
| Config | `~/.config/conduit/config.toml` | read at startup | (created by `setup.sh` via `cp`) | not written by the gateway | none |
| `.env` | `~/.config/conduit/.env` | read at startup | 0600 (set by `setup.sh`) | not written by the gateway | none |
| State | `~/.local/state/conduit/state.json` | read at startup, written on every change | 0600 | temp file `state.json.tmp` + rename | none (small) |
| Decision log | `~/.local/state/conduit/decisions.jsonl` | append | 0600, directory 0700 | `O_APPEND` per line | at 4 MiB to `decisions.jsonl.1` |
| Usage ledger | `~/.local/state/conduit/usage.jsonl` | append; read for `/_gateway/spend` | 0600, directory 0700 | `O_APPEND`, one write per line | at 32 MiB to `usage.jsonl.1` |
| Spend alert state | `~/.local/state/conduit/usage.jsonl.alert` | read and written | 0600 | temp file `.alert.tmp` + rename | none (small) |
| Upstream error capture | `~/.local/state/conduit/upstream-errors.jsonl` | append | 0600, directory 0755 | `O_APPEND` per record | none |
| Route file | `~/.local/state/conduit/route.json` | written | 0644, directory 0755 | temp file `route.json.tmp` + rename | none (small) |
| Gateway log | `~/.local/state/conduit/gateway.log` | stdout and stderr of the process | set by launchd or the shell | redirection, not opened by conduit | none by conduit |
| PID file | `~/.local/state/conduit/gateway.pid` | written by `scripts/lib.sh` | shell default | `start_nohup` only (non-macOS) | none |
| LaunchAgent | `~/Library/LaunchAgents/com.pedro.conduit.plist` | written by `setup.sh` | shell default | `sed` from `contrib/macos/com.pedro.conduit.plist` | none |

Directory modes are the `MkdirAll` argument, so the first writer to create `~/.local/state/conduit` decides its mode, subject to the umask. In practice `setup.sh` creates it first with `mkdir -p`.

> **Note:** `state.json` and `route.json` honor `XDG_STATE_HOME` for their defaults, and the config path honors `XDG_CONFIG_HOME`. The defaults for `decisions.jsonl`, `usage.jsonl` and `upstream-errors.jsonl` are the literal `~/.local/state/conduit/...` strings and ignore `XDG_STATE_HOME`.

## Config file (`config.toml`)

The gateway reads one TOML file at startup and never writes it. Path resolution: the `-config` flag; else `CLAUDE_GLM_GATEWAY_CONFIG`; else `$XDG_CONFIG_HOME/conduit/config.toml`; else `~/.config/conduit/config.toml`. A missing file is not an error. `setup.sh` copies `config.example.toml` there when it does not exist. For every key, see [Configuration reference](configuration.md).

## `.env`

The gateway reads `.env` from the directory that holds the config file (default `~/.config/conduit/.env`) at startup, before environment overrides are applied.

- Format: one `KEY=VALUE` per line. Blank lines and lines starting with `#` are skipped. Keys and values are trimmed; surrounding `"` and `'` characters are stripped from the value.
- A key that is already set (non-empty) in the process environment is not overridden.
- A missing file is ignored.

Keys the gateway reads from the environment this way include `ZAI_API_KEY` (required; the gateway exits if it is empty), `DEEPSEEK_API_KEY` and `TYPESAFE_API_KEY` (optional). The names are configurable with `api_key_env` in `[glm]`, `[deepseek]` and `[jev]`.

`setup.sh` creates the file from the repository's `.env` or `.env.example`, upserts keys without dropping other lines, and runs `chmod 600` on it. The gateway does not write it.

```
ZAI_API_KEY=<your-zai-key>
DEEPSEEK_API_KEY=
TYPESAFE_API_KEY=
```

## `state.json`

The persisted breaker and routing state. Loaded once at startup and rewritten in full on every change: a breaker entry opening, moving to PROBE, closing; a pin; a mode change; a cost-policy change.

**Path:** `[paths] state_path`, overridden by `CLAUDE_GLM_GATEWAY_STATE_PATH`; when both are empty, `$XDG_STATE_HOME/conduit/state.json`, else `~/.local/state/conduit/state.json`.

**Write:** marshaled with two-space indentation to `<path>.tmp` with mode 0600, then renamed over `<path>`. The parent directory is created with mode 0755. Write errors are ignored.

**Load:** a missing file starts with empty state, mode `auto`, cost policy `quality`. A file that does not parse is ignored (defaults are used). An unknown `mode` loads as `auto`. A file with no `mode` but a `forced_provider` (written before modes existed) loads as `pinned`. An unknown or empty `cost_policy` loads as `quality`.

**Schema** (`breaker.Snapshot`):

| Field | Type | Description |
|---|---|---|
| `entries` | object | Map from `<upstream>\|<model>` (for example `anthropic\|claude-sonnet-5`; an empty model is stored as `*`) to an entry. Unlike `/_gateway/status`, expired OPEN entries are kept on disk until that model is next requested. |
| `entries.*.state` | string | `OPEN` or `PROBE`. |
| `entries.*.until` | string | RFC 3339 end of the open window. Derived from `Retry-After` or reset headers; when absent or not in the future, now plus `fallback_open_seconds` (default 300). |
| `entries.*.reason` | string | Classifier reason, for example `429_`, `403_billingish`, `billing_error`, `429_no_unified_headers_as_quota`; prefixed `proactive_` for a proactive-threshold open. |
| `entries.*.opened_at` | string | First time the entry opened; kept while it stays OPEN. |
| `entries.*.last_change` | string | Last transition time. |
| `last_quota` | object | Last quota event: `at`, `model`, `reason`. Omitted when there has been none. |
| `forced_provider` | string | Pinned provider (`anthropic`, `glm`, `deepseek`). Omitted when empty. |
| `forced_model` | string | Pinned model. Omitted when empty. |
| `mode` | string | `auto`, `pinned` or `jev`. |
| `cost_policy` | string | Jev sub-mode: `quality`, `balanced` or `budget`. Kept across mode changes, so returning to `jev` restores the last choice. |

**Example:**

```json
{
  "entries": {
    "anthropic|claude-sonnet-5": {
      "state": "OPEN",
      "until": "2026-12-16T15:00:00Z",
      "reason": "429_",
      "opened_at": "2026-12-16T12:00:00Z",
      "last_change": "2026-12-16T12:00:00Z"
    }
  },
  "last_quota": {"at": "2026-12-16T12:00:00Z", "model": "claude-sonnet-5", "reason": "429_"},
  "mode": "jev",
  "cost_policy": "balanced"
}
```

## `decisions.jsonl`

One JSON line per Jev routing decision, including fail-open. Written only while Jev is enabled (a TypeSafe key is set) and a call enters the `jev` gate. The same records, newest first, are served as `jev.recent` on `GET /_gateway/route` (up to 50 from an in-memory ring of 200).

**Path:** `[jev] decisions_path`, default `~/.local/state/conduit/decisions.jsonl`. An empty value disables the file. `conduitctl decisions` reads `CONDUIT_DECISIONS_PATH` or `$HOME/.local/state/conduit/decisions.jsonl`; it does not read `config.toml`.

**Write:** the directory is created with mode 0700, the file opened with `O_APPEND|O_CREATE|O_WRONLY` and mode 0600, one line per decision, on the request goroutine. Errors are logged at WARN (`decisions log mkdir failed`, `decisions log rotate failed`, `decisions log open failed`, `decisions log write failed`, each with `path` and `err`) and never fail the request.

**Rotation:** before a write that would take the file past 4 MiB (`decisionsMaxBytes`), the file is renamed to `decisions.jsonl.1`, replacing any older one. At most two files exist.

**Clipping:** client-derived strings are clipped before they reach this file: `requested_model` to 128 characters (rune-safe). `reason` is passed through the credential redactor; on a `tier` decision it is also clipped to 300 characters.

**Schema** (`route.Decision`):

| Field | Type | Present | Description |
|---|---|---|---|
| `at` | string | always | Decision start time, RFC 3339 with nanoseconds, in the gateway's local time zone (with offset, not `Z`). |
| `requested_model` | string | always | The `model` the client sent, clipped to 128 characters. |
| `provider` | string | always (`""` on fail-open) | Chosen provider: `anthropic`, `glm` or `deepseek`. |
| `model` | string | always (`""` on fail-open) | Chosen model id. |
| `step` | string | always | From the final message only: `tool_step` when it is a user message whose last content block is `tool_result`, `user_turn` when that block is `text`, otherwise `other`. |
| `lease` | string | always (`""` on fail-open) | How long the pick is reused: `one_call`, `tool_chain` or `user_turn`. Overrides (`sticky`, `low_confidence`) and `tier` decisions are always `one_call`. |
| `source` | string | always | `jev` (Jev's answer), `lease` (reused lease), `sticky` (stayed on the current model: large context, low confidence), `low_confidence` (stayed: Jev's top two too close), `tier` (Jev failed; top of the classified band), `fail_open` (routed as `auto`). |
| `reason` | string | when non-empty | Redacted error text on `fail_open` and `tier` (for example `jev: no model answer`, `no candidates`, `sensitive content and no trusted candidate`, `no candidate in tier <tier>`); on other sources, a band-widening note such as `tier heavy empty; widened to standard`. |
| `confidence` | number | when non-zero | Jev's confidence in its model choice. |
| `margin` | number | when non-zero | Jev's p(top) minus p(second), when Jev gave probabilities. |
| `pick` | string | when non-empty | Jev's own choice (`provider/model`) when the router overrode it (`sticky`, `low_confidence`). |
| `policy` | string | when non-empty | `restricted` when sensitive content removed restricted providers from the candidates. |
| `tier` | string | when non-empty | Complexity tier from the local classifier (`light`, `standard`, `heavy`), after the cost-policy shift. Empty when `[jev] classifier = false`. |
| `tier_evidence` | int | when non-zero | Number of classifier signals that fired. |
| `cost_policy` | string | when non-empty | Cost policy in force for this call: `quality`, `balanced` or `budget`. Set on every decision, including fail-open, while Jev is enabled. A lease is reused only under the same policy. |
| `est_input_usd` | number | when non-zero | List-price estimate of this call's input on the chosen model: estimated context tokens (body bytes / 4) times the input rate, or the cache-read rate when the thread stays on its current model and the cache is warm (served within 5 minutes). Not set on `fail_open`. |
| `baseline_input_usd` | number | when non-zero | The same input priced on `anthropic/<requested_model>`, at the cache-read rate when the thread was served within 5 minutes on any model. 0 when the requested id has no price. Not set on `fail_open`. |
| `latency_ms` | int | always | Time spent deciding, in milliseconds. |

**Example:**

```json
{"at":"2026-12-16T12:39:58.101066+01:00","requested_model":"claude-sonnet-5","provider":"anthropic","model":"claude-haiku-4-5","step":"user_turn","lease":"one_call","source":"tier","reason":"jev: no model answer","tier":"light","tier_evidence":2,"cost_policy":"balanced","est_input_usd":0.000028,"baseline_input_usd":0.000056,"latency_ms":6}
```

## `usage.jsonl`

The usage and cost ledger: one line per successful upstream reply that carried token usage. It backs `GET /_gateway/spend`, the Spend tab and `conduitctl spend`.

**Path:** `[spend] usage_path`, default `~/.local/state/conduit/usage.jsonl`. An empty value disables recording; the spend endpoint then reports an empty ledger.

**What is recorded:** written after a 2xx reply has been copied to the client (also when the client disconnected mid-stream). The usage is parsed from the raw upstream bytes: the JSON body, or the SSE `message_start` and `message_delta` events. A reply with no token counts (all four zero) is not recorded. The record never holds prompt text, reply text or credentials; the encoded line is also passed through the credential redactor before it is written.

**Write:** directory mode 0700, file mode 0600, `O_CREATE|O_WRONLY|O_APPEND`, one `write` per line. The handle is kept open and reopened if the path no longer names the open file (moved or deleted by hand). Append errors are logged at WARN as `usage ledger append failed`.

**Rotation:** when the current size plus the new line would exceed 32 MiB (`maxLedgerBytes`), the file is renamed to `usage.jsonl.1` (replacing an older one) and a new file is started.

**Reading:** `/_gateway/spend` reads the whole file when it is at most 32 MiB; a larger file (grown some other way) is read from its last 32 MiB and the payload says `truncated: true`. Blank and unparseable lines, and lines without `at`, are skipped. `usage.jsonl.1` is not read. Days are bucketed in the gateway's local time zone.

**Schema** (`usage.Record`):

| Field | Type | Present | Description |
|---|---|---|---|
| `at` | string | always | When the record was written, RFC 3339 UTC. |
| `provider` | string | always | Tier that answered: `anthropic`, `glm` or `deepseek`. |
| `requested_model` | string | always | The `model` the client sent. |
| `upstream_model` | string | always | The model the provider says it served (`model` in the response); when the response named none, the model conduit sent. |
| `in` | int | always | `input_tokens` (excludes cache reads and writes). |
| `out` | int | always | `output_tokens`. |
| `cache_read` | int | always | `cache_read_input_tokens`. |
| `cache_write` | int | always | `cache_creation_input_tokens`. |
| `usd` | number | always | Cost in USD, rounded to 4 decimals. 0 for `subscription` billing. |
| `billing` | string | always | `subscription` or `metered`. Anthropic is `subscription` unless `ANTHROPIC_API_KEY` is set; GLM is `subscription` unless `[spend] glm_billing = "metered"`; DeepSeek and any other provider are `metered`. |
| `failover` | bool | always | True when the reply came from the failover tier: either this request hit the quota error and was replayed, or the breaker was already OPEN. |
| `request_id` | string | when non-empty | The provider's message id (for example `msg_...`). When the reply had none, a 16-hex-character SHA-256 prefix of the first system text and first user text (each clipped to 2000 bytes), so turns of one conversation share an id. |
| `model_source` | string | when non-empty | `response` (the provider named the model) or `sent` (it did not; `upstream_model` is the id conduit sent). |
| `estimated` | bool | when true | The price table had no entry for the model; the call was priced at the provider's most expensive known rate. |

**Pricing:** USD per million tokens from the Jev catalog prices, overlaid with `[[spend.prices]]`. `usd = (in * price_in + cache_read * price_cache_read + cache_write * price_cache_write + out * price_out) / 1e6`; a missing cache rate falls back to the input rate. If `upstream_model` has no exact price, the sent model is tried before falling back to the estimate.

**Example:**

```json
{"at":"2026-12-16T11:39:37.666776Z","provider":"glm","requested_model":"claude-sonnet-5","upstream_model":"glm-5.3","in":12,"out":3,"cache_read":0,"cache_write":0,"usd":0,"billing":"subscription","failover":false,"request_id":"msg_example","model_source":"response"}
```

## `usage.jsonl.alert`

State for the paid-spend desktop notification, so a restart does not repeat an alert.

**Path:** `<usage_path>.alert`. Used only when `[spend] alert` is true (default) and `usage_path` is set. `CONDUIT_SPEND_NOTIFY=0` or `false` turns the alert off.

**Write:** JSON to `<path>.tmp` with mode 0600, then rename. Save failures are logged at WARN as `spend alert state save failed`.

**Schema** (`usage.AlertState`):

| Field | Type | Description |
|---|---|---|
| `day` | string | Local day (`YYYY-MM-DD`) the state applies to. |
| `cents` | int | Highest paid-spend amount, in cents, already announced that day. |

An alert fires when today's paid spend first exceeds $0, and again each time it has grown by at least `alert_step_usd` (default 0.50) since the last announced amount. The notification title is `conduit: paid AI spend` and the message `Paid AI spend today: $<amount>`, via `osascript` on macOS or `notify-send` on Linux.

```json
{"day":"2026-12-16","cents":50}
```

## `upstream-errors.jsonl`

A capture of non-2xx upstream responses, for later classification work.

**Path:** `[log] capture_path`, overridden by `CLAUDE_GLM_GATEWAY_CAPTURE_PATH`; default `~/.local/state/conduit/upstream-errors.jsonl`. Capture is on by default; `[log] capture_upstream_errors = false` or an empty path turns it off.

**What is captured:** every non-2xx Anthropic response (including each transient attempt that is retried), and every GLM or DeepSeek response with status 400 or above. Unreachable upstreams (no response) are not captured.

**Write:** directory mode 0755, file mode 0600, `O_APPEND|O_CREATE|O_WRONLY`, one JSON object per line. The file is opened and closed per record. Write errors are ignored.

**Rotation:** none. The file grows without bound.

**Redaction:** header values for sensitive header names are replaced with `[REDACTED]`; other header values and the body are passed through the credential redactor (`Bearer` tokens, `x-api-key` values, `sk-...` keys).

**Schema** (`capture.Record`):

| Field | Type | Present | Description |
|---|---|---|---|
| `ts` | string | always | Capture time, RFC 3339 UTC. |
| `provider` | string | always | `anthropic`, `glm` or `deepseek`. |
| `method` | string | always | Inbound HTTP method. |
| `path` | string | always | Inbound URL path (for example `/v1/messages`). |
| `model` | string | when non-empty | Model sent upstream. |
| `status` | int | always | Upstream HTTP status. |
| `headers` | object | always | Upstream response headers, one string per name (multiple values joined with `, `), redacted. |
| `body` | string | always | Upstream response body (read up to 8 MiB), redacted. |
| `note` | string | when non-empty | For Anthropic, the classifier reason (for example `429_`, `capacity_throttle`, `401`, `400`, `billing_error`, `permission_error`). For GLM, `glm_error`. For DeepSeek, `deepseek_error`. |

```json
{"ts":"2026-12-16T12:00:00Z","provider":"anthropic","method":"POST","path":"/v1/messages","model":"claude-sonnet-5","status":429,"headers":{"Retry-After":"3600"},"body":"{\"type\":\"error\",\"error\":{\"type\":\"rate_limit_error\",\"message\":\"...\"}}","note":"429_"}
```

The example is illustrative; its header set and body depend on the upstream.

## `route.json`

The current provider for status-line integrations. Overwritten, not appended.

**Path:** `CONDUIT_ROUTE_PATH`; else `$XDG_STATE_HOME/conduit/route.json`; else `~/.local/state/conduit/route.json`.

**When written:** on a failover to GLM (breaker newly OPEN, including a proactive open), on every DeepSeek-served request except a deliberate Jev pick (including pinned `deepseek` and local-token traffic), and when a half-open probe succeeds and Anthropic is back. It is not written for ordinary Anthropic or pinned GLM traffic, so it can describe a past state.

**Write:** two-space-indented JSON to `<path>.tmp` with mode 0644, then rename; the directory is created with mode 0755. Errors are ignored.

**Schema** (`notify.Route`):

| Field | Type | Present | Description |
|---|---|---|---|
| `provider` | string | always | `anthropic`, `glm` or `deepseek`. |
| `model` | string | when non-empty | Requested (or, for a breaker open, the Anthropic model sent) model id. |
| `upstream_model` | string | when non-empty | Model sent to the provider. Equals `model` for `anthropic`. |
| `reason` | string | when non-empty | Why: a classifier reason, `proactive_<reason>`, `quota`, `glm_<status>`, `glm_unreachable`, `forced` or `local_token`. |
| `at` | string | always | Write time, RFC 3339 UTC. |
| `notice` | string | when non-empty | Short status-line text: `GLM · <reason>`, `DeepSeek · <reason>` (reason cut to 40 bytes, `quota` when empty), or `Anthropic`. |

```json
{
  "provider": "glm",
  "model": "claude-sonnet-5",
  "upstream_model": "glm-5.3",
  "reason": "429_",
  "at": "2026-12-16T12:00:00Z",
  "notice": "GLM · 429_"
}
```

## `gateway.log`

The gateway writes structured JSON logs (Go `log/slog` `JSONHandler`) to **stdout**. It does not open a log file itself: the file exists because the process's stdout and stderr are redirected to it.

- **macOS (launchd):** the plist sets `StandardOutPath` and `StandardErrorPath` to `~/.local/state/conduit/gateway.log`. Whether launchd appends or truncates on restart is not set by conduit (unverified; launchd's default behavior applies).
- **Other platforms (`start_nohup` in `scripts/lib.sh`):** `nohup ~/.local/bin/conduit -config <config> >~/.local/state/conduit/gateway.log 2>&1 &`. The `>` truncates the file on every start.
- **Rotation:** none by conduit or the scripts.
- **Level:** `[log] level` or `CLAUDE_GLM_GATEWAY_LOG_LEVEL`: `debug`, `info` (default), `warn`/`warning`, `error`.

Every line has `time` (local time with offset, nanosecond precision), `level` and `msg`.

### `request` line

One INFO line per proxied request that reaches a serve function, success or failure. Not written for `/_gateway/*` calls, for a 413 (body too large) or for a body read error.

| Field | Type | Present | Description |
|---|---|---|---|
| `msg` | string | always | `request`. |
| `method` | string | always | Inbound HTTP method. |
| `path` | string | always | Inbound URL path. |
| `model` | string | always | Requested model (`""` when the body had none). |
| `upstream_model` | string | always | Model sent upstream; equals `model` when no rewrite applied. |
| `provider` | string | always | Provider that served or failed: `anthropic`, `glm` or `deepseek`. |
| `status` | int | always | Status returned to the client (502 for a gateway-generated upstream failure). |
| `duration_ms` | int | always | Time since the request arrived, in milliseconds. |
| `failover` | bool | always | True when served by the failover tier, either because this request tripped the quota or because the breaker was already OPEN. |
| `mode` | string | always | Routing mode at log time: `auto`, `pinned` or `jev`. |
| `decision_source` | string | when the `jev` gate ran | Same values as `X-Conduit-Decision`: `jev`, `lease`, `sticky`, `low_confidence`, `tier` or `fail_open`. |

```json
{"time":"2026-12-16T12:39:58.108787+01:00","level":"INFO","msg":"request","method":"POST","path":"/v1/messages","model":"claude-sonnet-5","upstream_model":"claude-haiku-4-5","provider":"anthropic","status":200,"duration_ms":7,"failover":false,"mode":"jev","decision_source":"tier"}
```

### Other log messages

| Level | `msg` | Extra fields | When |
|---|---|---|---|
| INFO | `gateway listening` | `listen`, `anthropic`, `glm`, `deepseek_enabled`, `jev_enabled`, `mode`, `state`, `usage_ledger`, `spend_alert` | Startup. |
| INFO | `shutting down` | | SIGINT or SIGTERM. |
| ERROR | `server error` | `err` | The HTTP server stopped unexpectedly (the process exits). |
| INFO | `retrying anthropic after transient error` | `attempt`, `backoff`, `model` | Before each Anthropic retry. |
| WARN | `jev returned unknown provider; falling back to auto` | `provider` | A Jev decision named a provider the proxy does not serve. |
| WARN | `BREAKER OPEN <model> -> <failover_provider> (<reason>, retry-after=<duration>)` | | Breaker entry opened or refreshed. |
| WARN | `BREAKER PROBE <model> (open window expired at <RFC 3339>)` | | OPEN window expired; next call is the probe. |
| WARN | `BREAKER CLOSED <model> (probe succeeded)` | | Probe returned 2xx. |
| WARN | `BREAKER CLOSED <model> (open window expired, probe disabled)` | | Window expired with `probe_on_expiry = false`. |
| WARN | `ROUTE FORCED <provider> <model>` | | Pin set, or cleared (`ROUTE FORCED  ` with empty values). |
| WARN | `ROUTE MODE <mode>` | | Mode set to `jev` or `pinned`. |
| WARN | `ROUTE COST POLICY <policy>` | | Cost policy changed. |
| WARN | `usage ledger append failed` | `err` | Ledger write failed. |
| WARN | `usage ledger read failed` | `err` | Ledger read for `/_gateway/spend` failed. |
| WARN | `spend alert state save failed` | `err` | Alert state write failed. |
| WARN | `decisions log mkdir failed` / `rotate failed` / `open failed` / `write failed` | `path`, `err` | Decision log errors (full message prefix `decisions log`). |
| WARN | `jev restricted pattern invalid; skipped` | `pattern`, `err` | A restricted pattern did not compile (config load already rejects invalid patterns). |
| DEBUG | `jev complexity tier` | `tier`, `evidence`, `reasons` | Each classified Jev call. |

The breaker and route messages are formatted strings logged at WARN level by the breaker's logger callback in `cmd/gateway/main.go`. Errors that the Go HTTP server reports itself are logged at ERROR through `srv.ErrorLog`.

Startup failures before the logger exists are written to stderr as plain text, for example `conduit: listen <addr>: <error>`, `conduit: refusing non-loopback bind <addr>`, or a config error such as `conduit: ZAI_API_KEY is unset {U+2014} put it in <dir>/.env or export it before starting the gateway`. The process exits with status 1.

## LaunchAgent plist (macOS)

**Source:** `contrib/macos/com.pedro.conduit.plist`. **Installed to:** `~/Library/LaunchAgents/com.pedro.conduit.plist` by `install_macos_service` in `scripts/lib.sh`, which replaces `@HOME@` with `$HOME`, then runs `launchctl bootstrap`, `enable` and `kickstart -k` in the `gui/<uid>` domain.

| Key | Value |
|---|---|
| `Label` | `com.pedro.conduit` |
| `ProgramArguments` | `~/.local/bin/conduit -config ~/.config/conduit/config.toml` |
| `RunAtLoad` | true |
| `KeepAlive` | true |
| `ThrottleInterval` | 10 |
| `ProcessType` | `Background` |
| `WorkingDirectory` | `~/.local/state/conduit` |
| `StandardOutPath` | `~/.local/state/conduit/gateway.log` |
| `StandardErrorPath` | `~/.local/state/conduit/gateway.log` |

## Files managed by the setup scripts

The gateway does not touch these; `setup.sh` and `uninstall.sh` (through `scripts/lib.sh`) do.

| File | What the scripts do |
|---|---|
| `~/.local/bin/conduit` | Gateway binary (`cmd/gateway`). |
| `~/.local/bin/conduitctl` | CLI binary (`cmd/conduit`). |
| `~/.claude/settings.json` | Sets `ANTHROPIC_BASE_URL` to `http://127.0.0.1:8787` (patched with an embedded Python script). |
| `$XDG_CONFIG_HOME/opencode/opencode.json` (default `~/.config/opencode/opencode.json`) | Adds a provider entry with the local marker token, only with `CONDUIT_WIRE_OPENCODE=1`. |
| `~/.local/state/conduit/gateway.pid` | PID of the `nohup` gateway (non-macOS). |

## Sources

- `internal/config/config.go`: `Default`, `DefaultPath`, `Load`, `DefaultStatePath`, `ExpandHome`, `loadDotEnvFile`, `applyEnv`, `LogConfig`, `PathsConfig`, `JevConfig`, `SpendConfig`
- `internal/breaker/breaker.go`: `Entry`, `LastQuotaEvent`, `Snapshot`, `Key`, `New`, `load`, `persistLocked`, `Decide`, `Open`, `Close`, `SetForce`, `SetMode`, `SetCostPolicy`
- `internal/route/router.go`: `Decision`, source constants, `decisionsMaxBytes`, `Decide`, `failOpen`, `priceDecision`, `record`, `appendJSONL`, `Recent`
- `internal/route/dossier.go`: step constants, clip constants (`modelClip`), `Extract`
- `internal/route/client.go`: lease constants, `maxErrBody`
- `internal/usage/record.go`: `Usage`, `Record`, `ConversationID`, billing constants
- `internal/usage/ledger.go`: `Writer.Append`, `Writer.rotate`, `Writer.open`, `maxLedgerBytes`
- `internal/usage/spend.go`: `Service.Record`, `addPaid`, `alertIfDue`, `DesktopNotify`
- `internal/usage/rollup.go`: `Read`, `scan`, `AlertState`, `Decide`, `LoadAlertState`, `SaveAlertState`
- `internal/usage/price.go`: `BillingFor`, `Prices.USD`
- `internal/capture/capture.go`: `Record`, `Writer.Write`, `FromResponse`
- `internal/redact/redact.go`: `HeadersMap`, `IsSensitiveHeader`, redaction patterns
- `internal/notify/notify.go`: `RouteFile`, `Route`, `FailoverToGLM`, `FailoverToDeepSeek`, `BackToAnthropic`, `shortReason`, `writeRouteFile`, `SetEnabledFromEnv`
- `internal/proxy/proxy.go`: `logRequest`, `serveAnthropic`, `serveGLM`, `serveDeepSeek`, `roundTrip`, `handleProxy`
- `cmd/gateway/main.go`: `main`, `newLogger`
- `contrib/macos/com.pedro.conduit.plist`
- `scripts/lib.sh`: path variables, `ensure_config`, `upsert_env`, `ensure_env`, `install_macos_service`, `start_nohup`, `stop_nohup`
- `.env.example`
- Permissions and example lines verified against a locally built gateway run with placeholder keys.
