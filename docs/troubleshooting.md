# Troubleshooting

Each entry gives the symptom, how to confirm the cause, and the fix. Start
with these three commands; they answer most questions:

```bash
./status.sh                                   # is it up, which mode, breaker state, counters
conduitctl route                              # who served the last request
tail -n 50 ~/.local/state/conduit/gateway.log # one JSON line per request, plus BREAKER lines
```

## The gateway is not running

**Symptom:** `conduitctl` prints `gateway not reachable at http://127.0.0.1:8787 ... is it running? (./status.sh)`,
or Claude Code fails every request with a connection error.

**Confirm:** `./status.sh` prints `health: down`. On macOS it also prints
`service: not loaded (com.pedro.conduit)` if the LaunchAgent is gone.

**Fix:**

1. `./start.sh`. It reloads the LaunchAgent (macOS) or starts the process
   under `nohup`, then waits for `/_gateway/health`.
2. If it prints `Started but health check failed`, read the end of
   `~/.local/state/conduit/gateway.log`. The usual causes are below.

### `ZAI_API_KEY is unset`

The gateway refuses to start without a Z.ai key. Put `ZAI_API_KEY=...` in
`~/.config/conduit/.env` (or re-run `./setup.sh`, which asks for it) and run
`./start.sh`.

### Port 8787 is already in use

Another process (often a second gateway) holds the port. Find it with
`lsof -nP -iTCP:8787 -sTCP:LISTEN`. If it is an older gateway under another
launchd label, set `CONDUIT_OTHER_GATEWAY_LABEL` to that label and re-run
`./setup.sh`; setup stops it. Otherwise change `listen` in
`~/.config/conduit/config.toml`, and point Claude Code at the new address.

### A config error

A bad value stops the gateway with a message naming the key, for example
`spend.glm_billing must be subscription or metered` or
`jev.restricted_patterns: "<pattern>": <regexp error>`. Fix the key in
`config.toml` and start again. See [Configuration](reference/configuration.md).

## Claude Code is not using conduit

**Symptom:** `conduitctl status` counters do not move while you work.

**Confirm:** `grep ANTHROPIC_BASE_URL ~/.claude/settings.json` should show
`http://127.0.0.1:8787`.

**Fix:** if it is missing, re-run `./setup.sh`. If it is present, restart
every Claude Code session: sessions that were open before setup keep the old
base URL.

## I hit my Claude limit but conduit did not fail over

**Symptom:** Claude Code shows a 429 or "usage limit" error; the breaker stays
`(none)`.

**Confirm:**

- `conduitctl route` shows `mode: pinned`. Pinned mode suppresses failover by
  design, including a pin to `anthropic`.
- Or the 429 carried no `anthropic-ratelimit-unified-*` headers. conduit
  treats those as transient capacity throttles ("not your usage limit") and
  passes them through. The request log shows the 429 with
  `provider: anthropic`; upstream errors are also captured in
  `~/.local/state/conduit/upstream-errors.jsonl`.

**Fix:**

- Pinned: `conduitctl route auto`.
- Headerless 429s on an account whose real plan limits never carry unified
  headers: set `treat_headerless_429_as_quota = true` under `[breaker]`. It
  only fails over when `quota-axi` also shows 3% or less of the plan window
  left. Read [FINDINGS.md](../FINDINGS.md) first.

## conduit failed over and stays on GLM

**Symptom:** `conduitctl status` shows `breaker: anthropic|<model> OPEN until <time>`
and `routing: glm` long after you expected Claude back.

**Why:** the breaker stays open until the reset time Anthropic sent with the
quota 429 (the `anthropic-ratelimit-unified-*-reset` or `retry-after`
headers). Without one, it uses `fallback_open_seconds` (default 300). When the
window expires, the next request probes Anthropic; success closes the breaker,
a new quota error re-opens it.

**Fix:** usually nothing; it is working. To go back to Anthropic now, pin it
(`conduitctl route pin anthropic`) and accept that quota errors will surface
raw, then `conduitctl route auto` later.

## GLM fails too

**Symptom:** requests fail during failover with a GLM error.

**Why:** with the breaker open, GLM errors 401, 403, 408, 429, 5xx or an
unreachable GLM move the request on to DeepSeek, but only when
`DEEPSEEK_API_KEY` is set. Without it, the GLM error reaches the client
(502 when GLM is unreachable).

**Fix:** add `DEEPSEEK_API_KEY` to `~/.config/conduit/.env` and restart, or
set `failover_provider = "deepseek"` under `[breaker]` to skip GLM.

## Jev mode

### `jev disabled (no TYPESAFE_API_KEY)`

Add `TYPESAFE_API_KEY` to `~/.config/conduit/.env`, remove any
`CONDUIT_SKIP_JEV_PROMPT=1` line if you want setup to manage it, and restart
with `./start.sh`.

### Every decision is `src=fail_open`

`conduitctl decisions` shows `fail_open` with a `reason=`. Common reasons: a
timeout (Jev did not answer within `timeout_ms`, default 4000), an HTTP error
from `api.typesafe.ai`, or an answer naming a model that is not a candidate.
Each such call is routed exactly as `auto` would route it, so nothing breaks,
but you are not getting Jev routing. Check the key and network, or raise
`CONDUIT_JEV_TIMEOUT_MS`.

### Jev never picks GLM or DeepSeek

Expected with `plan_first = true` (the default): while Claude has capacity
only Claude models are offered. Turns that mention secrets also drop GLM and
DeepSeek (`policy=restricted` in the decision). Set `plan_first = false` under
`[jev]` to offer all providers.

### `balanced` makes no difference

With `plan_first = true`, the standard and light tiers each contain one
Claude model, so there is nothing cheaper to pick. See
[Use Jev mode](how-to/use-jev-mode.md#know-what-limits-the-choice).

### The thread keeps its model even though Jev picked another

`src=sticky` or `src=low_confidence`: conduit refused a switch that would
force a cold-cache rebuild of a large context without enough confidence.
Tune `max_switch_context`, `switch_confidence` and `min_margin` under `[jev]`,
or set them negative to disable the guards.

## Control API errors

| Error | Cause | Fix |
|---|---|---|
| 403 on `POST /_gateway/route` | The request carried an `Origin` other than the gateway itself. | Send it from curl or `conduitctl`, not from another web page. |
| 415 on `POST /_gateway/route` | Content type is not JSON or form-encoded. | Use `-H 'content-type: application/json'` or plain `curl -d`. |
| 400 `pinned mode needs provider` | `{"mode":"pinned"}` with no earlier pin. | Pin with `{"provider":"glm",...}`. |
| 400 `cost_policy applies to jev mode only` | A cost policy combined with `auto`, a pin or `clear`. | Send it alone or with `"mode":"jev"`. |
| 413 on `/v1/messages` | Request body over 32 MiB. | Split the request. |

## DeepSeek rejects a request

conduit already rewrites two known incompatibilities on the DeepSeek path: it
drops a tool named `Artifact`, and it disables thinking when an assistant turn
lacks an echoed thinking block. If DeepSeek still returns 400, the response is
captured in `~/.local/state/conduit/upstream-errors.jsonl`; open an issue with
that line (it is redacted, but check it before sharing).

## Still stuck

Collect `conduitctl status -json`, `conduitctl route`, and the last 50 lines
of `gateway.log`, and check them for keys before sharing. conduit redacts
credentials in its logs, but a second look costs nothing.
