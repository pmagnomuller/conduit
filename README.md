<p align="center"><img src="docs/logo.svg" width="128" alt="conduit logo"></p>

# conduit

Local loopback HTTP gateway for **Claude Code** and **OpenCode**, fronting
three upstreams:

1. **Anthropic** (Claude Code subscription OAuth) — default
2. **GLM via Z.ai** (`https://api.z.ai/api/anthropic`) — when plan quota is exhausted
3. **DeepSeek** (`https://api.deepseek.com/anthropic`) — optional terminal tier, when GLM itself fails

Both agents speak the Anthropic wire protocol, so either can ride the same
gateway: Claude Code via `ANTHROPIC_BASE_URL` with its OAuth credential, or
OpenCode via a local marker token that routes straight to GLM/DeepSeek.

While the subscription window has capacity, every request goes to Anthropic.
When a real plan-quota signal is observed, the gateway opens a circuit breaker
and transparently replays to GLM. When the open window expires it probes
Anthropic again and switches back automatically. If GLM is unreachable or
returns auth/throttle/5xx errors while the breaker is OPEN, the request is
retried once on DeepSeek — but only when `DEEPSEEK_API_KEY` is set; without
the key the tier is inert.


**Writeup:** [Conduit: keep coding when the Claude plan runs out](https://pedro-muller.com/ai/conduit/) on my blog.

**Docs:** [full documentation](docs/README.md) (tutorial, how-tos, reference,
explanations, troubleshooting) and the [roadmap](docs/ROADMAP.md).

## Control UI

Open `http://127.0.0.1:8787/_gateway/ui` to see live routing and pin a
provider/model manually:

![conduit control UI](docs/ui.png)

Manual routing from inside Claude Code:

```bash
!curl -s -X POST localhost:8787/_gateway/route -d '{"provider":"glm","model":"glm-5.3-flash"}'
!curl -s -X POST localhost:8787/_gateway/route -d '{"clear":true}'   # back to automatic
```

Forced routing persists in `state.json` across restarts. Pinning `anthropic`
suppresses failover (quota errors surface raw); pinning `glm`/`deepseek` pins
every request to that provider with the model you choose.

### Failover order

`[breaker] failover_provider` picks the first tier after Anthropic quota:

| value | OPEN-breaker chain |
|---|---|
| `glm` (default) | GLM → DeepSeek (only if GLM returns 401/403/408/429/5xx or is unreachable) |
| `deepseek` | DeepSeek directly; GLM is never contacted. Needs `DEEPSEEK_API_KEY`, else degrades to `glm` |

**Real limits only.** A 429 fails over only when it carries Anthropic's unified
rate-limit headers (a real plan limit). A bare `rate_limit_error` without them
is a capacity blip and surfaces as-is. The opt-in
`treat_headerless_429_as_quota = true` additionally requires the plan windows
(`quota-axi`, see Spend tab) to show <= 3% remaining; with quota-axi missing or
room left it never fails over.

**One DeepSeek failover model.** Every failover request that reaches the
DeepSeek tier goes to `[deepseek] failover_model` (default `deepseek-v4-flash`)
whatever Claude model was requested - no Pro. With the default
`failover_provider = "glm"`, failover goes to GLM first through
`[glm.model_map]`, and DeepSeek only serves when GLM fails. Change it with `failover_model = "..."` in
`config.toml` or `CONDUIT_FAILOVER_MODEL=...`, then restart
(`./start.sh`). Jev picks and pins use their own model.

**Jev plan-first.** `[jev] plan_first = true` (default): while Claude has
capacity jev offers Claude models only. When Claude is really out (breaker
OPEN) jev is bypassed and the failover tier serves, as in `auto`. `plan_first = false`
restores the all-provider catalog.

Set the order in `config.toml` or with `CLAUDE_GLM_GATEWAY_FAILOVER_PROVIDER=deepseek`,
then restart. It only applies in `auto` (and jev fail-open); **`pinned` mode,
including the `forced_provider: anthropic` pin, suppresses failover** - quota
errors surface raw. Re-enable with `conduitctl route auto`. Every request
served by the failover tier, including those after the breaker is already
OPEN, is logged with `failover: true` in `usage.jsonl` and the request log.

### Spend tab

The **Spend** tab shows what your AI traffic costs, refreshed every 10 s:
paid spend today, DeepSeek requests today (and how many were failovers) with
the remaining DeepSeek credit, Claude extra usage against its cap, the
provider serving right now, the Claude plan windows with their reset
countdowns, requests per hour stacked by provider, a per-day table and the
latest requests. While anything has been paid today, the browser tab title
starts with the amount.

Every successful upstream reply's `usage` (input, output, cache-read and
cache-write tokens; for a stream, from `message_start` and `message_delta`)
is priced and appended to `~/.local/state/conduit/usage.jsonl`:

```json
{"at":"2030-01-02T09:30:00Z","provider":"deepseek","requested_model":"claude-sonnet-5","upstream_model":"deepseek-v4-flash","in":1500,"out":42,"cache_read":1024,"cache_write":0,"usd":0.0001,"billing":"metered","failover":true,"request_id":"msg_…","model_source":"response"}
```

- **billing.** Claude Code's OAuth traffic and a GLM coding plan are
  `subscription`: tokens are recorded, `usd` is 0. DeepSeek — and Anthropic
  when `ANTHROPIC_API_KEY` is set, or GLM with `glm_billing = "metered"` — is
  `metered` and priced. A model missing from the price table is priced at its
  provider's most expensive known rate and marked `"estimated":true`.
- **prices** are list USD per million tokens: built in for the catalog models,
  overridable per model under `[[spend.prices]]` (see `config.example.toml`).
- **nothing private.** A record holds models, token counts, cost and the
  provider's message id. Never the prompt, the reply or a credential, and the
  line is passed through the credential redactor before it is written. The
  file is 0600 and rotates to `usage.jsonl.1` at 32 MiB.
- **alert.** When today's paid spend first goes above $0, and again each time
  it grows by `alert_step_usd` ($0.50), a desktop notification is posted
  (macOS: `osascript`; Linux: `notify-send`). Once per amount per day, also
  across restarts. `[spend] alert = false` or `CONDUIT_SPEND_NOTIFY=0` turns
  it off.

`GET /_gateway/spend` returns all of it as JSON (`?days=N`, default 14;
`?recent=N`, default 40). The DeepSeek credit comes from
`GET https://api.deepseek.com/user/balance` (only with `DEEPSEEK_API_KEY`,
cached 2 min); the Claude plan windows and extra usage from
`quota-axi --provider claude --json --max-age 2m` when `quota-axi` is on
`PATH`. Either one missing leaves its section out.

## Control CLI

`./setup.sh` also installs `~/.local/bin/conduitctl` — a thin client for the
same endpoints, no `jq` and no config file needed:

```bash
conduitctl route                            # mode, pin, who served the last request
conduitctl route auto                       # back to automatic
conduitctl route jev                        # let Jev pick per call
conduitctl route jev balanced               # ...weighing list price (quality|balanced|budget)
conduitctl route pin glm glm-5.3            # → pinned
conduitctl status                           # mode, routing, breaker countdowns, counters
conduitctl status -json                     # the raw /_gateway/status payload
conduitctl decisions -n 5                   # tail ~/.local/state/conduit/decisions.jsonl
conduitctl spend                            # paid today, per provider, credit, plan windows, per day
conduitctl spend -days 30 -json             # the raw /_gateway/spend payload
conduitctl spend line                       # one line for run reports
conduitctl ui                               # open the control page
```

It talks to `http://127.0.0.1:8787` (`CONDUIT_GATEWAY_URL` overrides) and says
`gateway not reachable at … is it running? (./status.sh)` instead of dumping a
Go error when nothing is listening. `./status.sh` uses it when installed and
falls back to `curl` + `jq` when it is not.

## Routing modes

| mode | behaviour |
|---|---|
| `auto` (default) | Anthropic; breaker OPEN → the failover tier (`[breaker] failover_provider`, default `glm`, falls to DeepSeek if GLM fails; `deepseek` goes straight to DeepSeek). |
| `pinned` | Every request to the provider/model you pinned. The pin is `{"provider":"…","model":"…"}` to `POST /_gateway/route` (persisted in `state.json` and shown as `forced_provider`/`forced_model` in `GET /_gateway/route`). Breaker ignored; failover suppressed. |
| `jev` | Per call, ask **Jev** (TypeSafe System One) to pick the best-suited provider+model from the catalog — capability-first. With `plan_first` (default) only Claude models are offered until Claude is really out, then the failover tier serves; `plan_first = false` offers all three providers. Off unless `TYPESAFE_API_KEY` is set. |

Switch in the UI (mode selector) or from Claude Code:

```bash
!curl -s -X POST localhost:8787/_gateway/route -d '{"mode":"jev"}'
!curl -s -X POST localhost:8787/_gateway/route -d '{"mode":"auto"}'
!curl -s -X POST localhost:8787/_gateway/route -d '{"provider":"glm","model":"glm-5.3"}'   # → pinned
!curl -s -X POST localhost:8787/_gateway/route -d '{"clear":true}'                         # → auto
curl -s localhost:8787/_gateway/route | jq '.mode, .jev.recent[:3]'
```

Or with the CLI: `conduitctl route jev [quality|balanced|budget]|auto`, `conduitctl route pin glm glm-5.3`.

`POST /_gateway/route` accepts `Content-Type: application/json` or
`application/x-www-form-urlencoded` (what plain `curl -d` sends) and refuses a
request carrying a foreign `Origin`, so a web page you happen to have open
cannot flip your routing. Other content types get 415, foreign origins 403.

`{"mode":"jev"}` returns 400 when no `TYPESAFE_API_KEY` is configured;
`{"mode":"pinned"}` returns 400 unless a provider was pinned before. The mode
persists in `state.json` across restarts.

**What Jev sees.** A bounded dossier built from the inbound `/v1/messages`
body, never the conversation: text of the last user message (clipped
~1200 chars head+tail), the step type (`user_turn` / `tool_step` / `other`),
tool names plus up to three short result excerpts (errors first), the tail of
the last assistant text on tool steps, the requested model, the thinking
budget, message count, whether images are present, tool count. The system
prompt and tool schemas are **not** sent. Your TypeSafe key never leaves the
machine except to `api.typesafe.ai`; Anthropic/Z.ai/DeepSeek keys are never
sent to Jev.

**Fail-open.** Jev timeout, error, or an answer outside the catalog → that one
call is routed exactly as `auto` would (`source: fail_open`). Jev never blocks
a request.

**Breaker precedence.** While the Anthropic breaker is OPEN (plan quota), the
`anthropic/*` catalog entries are removed from the candidates Jev sees, so it
can only choose GLM/DeepSeek. DeepSeek entries are removed when
`DEEPSEEK_API_KEY` is unset.

**Cost policy.** Jev mode has one sub-setting: how much price weighs against
capability. Set it with `conduitctl route jev <policy>`, the Quality /
Balanced / Budget buttons in the control page, or
`{"mode":"jev","cost_policy":"balanced"}` (`{"cost_policy":"..."}` alone
changes the policy and keeps the mode). It persists in `state.json`.

| policy | what Jev is told | band (classifier on) |
|---|---|---|
| `quality` (default) | strongest model that will do the work well; prices hidden | as classified |
| `balanced` | each candidate's list price; cheapest model that still does the work well | as classified |
| `budget` | each candidate's list price; cheapest model that can plausibly do the step | one lower: heavy → standard → light (a thinking budget never goes below standard) |

The policy never widens the candidate set: the breaker, `plan_first` and
sensitive-turn filtering still decide which models are offered. With
`plan_first` on, a band often holds one Claude model, so `balanced` mostly
matters on heavy calls (fable vs opus) and `budget` through its band shift.
A lease granted under one policy is not reused under another. Each decision
logs its `cost_policy` (`cost=` in `conduitctl decisions`).

**Leases.** Jev also answers how long its pick should stick (`one_call`,
`tool_chain`, `user_turn`); follow-up tool steps in the same conversation
reuse the decision (`source: lease`) instead of asking again.

**Switch cost.** Switching models mid-conversation makes the new model
reprocess the whole context with a cold cache. Jev is told the thread's
current model and context size; on a large context a low-confidence switch
stays put (`source: sticky`), and a near-tie between Jev's top two picks stays
put too (`source: low_confidence`). Tune with `max_switch_context`,
`switch_confidence`, `min_margin` in `[jev]`.

**Sensitive turns stay first-party.** If the recent messages reference secret
material (`.env*`, `~/.ssh`, `*.pem`, `*.tfvars`, kubeconfig, cloud
credentials, …), GLM and DeepSeek are removed from the candidates before Jev
sees them (`policy: restricted`), and a Jev answer naming them falls open.
Configure with `restrict_sensitive`, `restricted_providers`,
`restricted_patterns`. This covers jev mode only — auto mode's breaker
failover still sends traffic to GLM/DeepSeek while Anthropic is OPEN.

**Cost estimate.** Each decision logs `est_input_usd` (this call's input on
the chosen model — cache-read rate only when it stays on a warm model) and
`baseline_input_usd` (the same input on the requested model, as auto would
send it); `conduitctl decisions` totals them. List prices, input only, and
API-equivalent: a Claude plan or the GLM Coding Plan is not billed per token.
Catalog entries take `price_in`, `price_out`, `price_cache_read` (USD/MTok);
unset prices fall back to the built-in table.

**Half-open probes bypass Jev.** When an Anthropic entry's open window has
expired, that one call goes to Anthropic with the model you asked for (so the
breaker can decide whether to close) rather than to Jev's pick — the same probe
auto mode performs. Those calls carry no `X-Conduit-Decision`.

**Request size cap.** `/v1/messages` bodies are capped at 32 MiB; a larger body
is refused with 413 before anything is sent upstream. Only the *decision*
routing pays for parsing your body twice, so the cap applies in every mode.

Every decision (including fail-open) is appended to
`~/.local/state/conduit/decisions.jsonl` and exposed as `jev.recent` on
`GET /_gateway/route`; proxied responses carry `X-Conduit-Decision: jev|lease|sticky|low_confidence|tier|fail_open`.

The log rotates at 4 MiB (one previous file, `decisions.jsonl.1`) and only ever
records clipped fields: the prompt excerpt, tool names and the requested model
are truncated before they reach the ring buffer, the API or the file, so a
one-off giant `model` string cannot blow up the UI's 2 s poll.

```json
{"at":"2026-09-22T10:14:03.512Z","requested_model":"claude-sonnet-5","provider":"glm","model":"glm-5.3-flash","step":"tool_step","lease":"tool_chain","source":"jev","confidence":0.81,"latency_ms":412}
```

**Honesty caveat.** Jev decides from short capability *priors* in the catalog
(`[[jev.catalog]]` profiles), not from measured output quality — it has never
seen the models' answers. The default `quality` policy is capability-first: it
picks the strongest model that will do the work, and steps down only for
genuinely mechanical steps (`balanced` and `budget` weigh list price, see
**Cost policy** above). Each non-leased call adds roughly one
round-trip of latency (~200–800 ms typical, 4 s cap, then fail-open). If that
trade is wrong for you, stay in `auto`.

The idea and the System One question format come from
[jev-codex-router](https://github.com/0xNatoshi/jev-codex-router).

### Routing policy and catalog

Jev is asked one question per call: *which of these models is best suited to
the work that remains?* Under the default `quality` cost policy the instruction is capability-first - use the
strongest model that will do the work well, step down only for a step that is
genuinely mechanical (a known-target edit, a title, a formatting pass, a routine
tool continuation), and never pick a weaker model because it is cheaper
(`balanced` and `budget` replace that last rule with a price-aware one). The
ladder is stated per provider because Jev sees the candidates as an unordered
map:

| provider | ladder (strongest → lightest) |
|---|---|
| anthropic | `claude-fable-5-1` › `claude-opus-5-5` › `claude-opus-5` › `claude-sonnet-5` › `claude-haiku-4-5` |
| glm | `glm-5.3` › `glm-5.3-flash` |
| deepseek | `deepseek-v4-pro` › `deepseek-v4-flash` |

Those eight entries are the built-in catalog. Each carries a one-line
*profile* — the prior Jev reads when choosing — and that text is the tuning
lever. To change the policy, override the catalog in `config.toml`; defining
any entry replaces the whole default list:

```toml
[[jev.catalog]]
provider = "anthropic"
model = "claude-opus-5"
profile = "Frontier reasoning and coding. Ambiguous broad tasks, multi-file design, subtle correctness."

[[jev.catalog]]
provider = "glm"
model = "glm-5.3"
profile = "Capable coding model off the Claude plan: bounded implementation with clear requirements."
```

Only list ids that actually serve themselves. Retired provider ids can answer
`200` while a weaker model does the work — `deepseek-chat` and
`deepseek-reasoner` both return `deepseek-v4-flash` today — so a "reasoner"
entry would promise a tier the request never gets (issue #15).

Watch what it does before trusting it:

```bash
conduitctl decisions -n 20        # requested → chosen, step, lease, source, confidence, latency, est. input cost vs baseline
conduitctl route                  # mode and who served the last request
```

The same feed in the control UI — one session, all three providers, with the
confidence Jev attached to each pick. This capture ran with a six-entry
`[[jev.catalog]]` override (no `sonnet`, no `haiku`), so requests for those ids
were re-homed by capability: `claude-sonnet-5` went to `glm-5.3` or
`deepseek-v4-flash` on lighter turns and *up* to `claude-fable-5-1` when the
work warranted it, while `claude-fable-5-1` and `claude-opus-5` stayed where
they were asked.

![Jev decisions in the control UI](docs/jev-decisions.png)

A healthy session shows `src=lease` on most tool continuations and `src=jev`
on new user turns; a stream of `src=fail_open` means Jev is unreachable and
you are getting plain `auto` routing.

For the full mechanics — the dossier, leases, fail-open, the breaker's
precedence — see [ARCHITECTURE.md](ARCHITECTURE.md#4-jev-routing-internalroute).

## Clients

**Claude Code** (default) — `./setup.sh` points it at the gateway
(`ANTHROPIC_BASE_URL=127.0.0.1:8787`). It keeps its normal OAuth credential and
rides the automatic breaker chain.

**OpenCode** (opt-in) — `CONDUIT_WIRE_OPENCODE=1 ./setup.sh` also adds an
`anthropic` provider entry to `~/.config/opencode/opencode.json` pointing at
the gateway with the local marker token (`conduit-local`). Token-less traffic
is routed straight to GLM (or `CONDUIT_LOCAL_PROVIDER`) since it has no
Anthropic credential to forward. Models appear in OpenCode as
`anthropic/claude-opus-5`, `claude-sonnet-5`, `claude-haiku-4-5`. `./uninstall.sh`
removes the entry again.

## Architecture

The request path in one picture; the full walkthrough — every branch of the
dispatcher, the error classifier, the breaker's states, what Jev sees, what
lives on disk, and how the repo is laid out — is in
[ARCHITECTURE.md](ARCHITECTURE.md).

```mermaid
flowchart TD
    CC["Claude Code / OpenCode<br/>ANTHROPIC_BASE_URL=127.0.0.1:8787"] --> GW["conduit<br/>(loopback only)"]

    GW --> M{mode}
    M -- pinned --> PIN["pinned provider + model<br/>(breaker ignored)"]
    M -- jev --> J["Jev picks provider+model<br/>from catalog"]
    M -- auto --> B{breaker state}

    J -- "anthropic/*<br/>(dropped while OPEN)" --> AN
    J -- "glm/*" --> GLM
    J -- "deepseek/*" --> DS
    J -. "timeout / error<br/>fail-open" .-> B

    B -- "CLOSED / PROBE" --> AN["api.anthropic.com"]
    B -- "OPEN (plan quota)" --> GLM["api.z.ai/api/anthropic"]
    GLM -- "unreachable / 401 / 429 / 5xx" --> DS["api.deepseek.com/anthropic<br/>(needs DEEPSEEK_API_KEY)"]

    AN -. "2xx" .-> OK["reply to client"]
    GLM -. "2xx" .-> OK
    DS -. "2xx" .-> OK

    style AN stroke:#f783ac
    style GLM stroke:#74c0fc
    style DS stroke:#63e6be
    style J stroke:#ffd43b
```

Failover sequence for a single request:

```mermaid
sequenceDiagram
    autonumber
    participant CC as Claude Code
    participant C as conduit
    participant A as Anthropic
    participant G as GLM (Z.ai)
    participant D as DeepSeek

    CC->>C: POST /v1/messages (claude-sonnet-5)
    C->>A: forward as-is
    A-->>C: 429 + unified quota headers
    Note over C: breaker OPEN<br/>retry-after honored
    C->>G: replay, model → glm-5.3
    alt GLM healthy
        G-->>C: 200 (stream)
        C-->>CC: 200 + "[conduit] Switched to GLM …" notice
    else GLM auth/throttle/5xx
        C->>D: replay, model → deepseek-v4-flash
        D-->>C: 200 (stream)
        C-->>CC: 200 + "[conduit] Switched to DeepSeek …" notice
    else GLM unreachable, no key
        C-->>CC: 502 (surface GLM error)
    end
```

## Quick start

You need [Go 1.26+](https://go.dev/dl/) and Claude Code.

```bash
./setup.sh
```

It builds the binary, asks for `ZAI_API_KEY` if missing, optionally asks for a
`TYPESAFE_API_KEY` (Jev routing mode — Enter to skip), points Claude Code at
the gateway, and keeps conduit running (starts at login on macOS, restarts if
it dies). Then **restart Claude Code**.

```bash
./status.sh        # health + breaker + routing mode
./stop.sh          # pause
./start.sh         # resume
./uninstall.sh     # stop service, remove conduitctl, un-point Claude Code
tail -f ~/.local/state/conduit/gateway.log
```

Already-open Claude sessions keep the old base URL until restarted.

Keep normal Claude OAuth. Do **not** put the Z.ai key in Claude's auth — the
gateway injects it only on the GLM path. Same for `DEEPSEEK_API_KEY` on the
DeepSeek path. Keys live in `~/.config/conduit/.env` (never in the repo).

Re-run `./setup.sh` after `git pull` to rebuild and reload.

## Verify it's working

```bash
./status.sh
# or: curl -s http://127.0.0.1:8787/_gateway/health
curl -s http://127.0.0.1:8787/_gateway/status | jq .last_request
```

After a Claude reply you should see `anthropic_requests` rise and log lines
with `"provider":"anthropic"`. On plan-quota failover: a `BREAKER OPEN` line,
then `"provider":"glm"`. Each request logs both the requested model and the
rewritten one:

```json
{"msg":"request","model":"claude-sonnet-5","upstream_model":"glm-5.3","provider":"glm","status":200}
```

### Failover notices

When routing changes, conduit tells you in three ways:

1. **Inside Claude Code (chat)** — the failover reply's first text is prefixed
   with `[conduit] Switched to GLM …` / `… to DeepSeek …`
2. **Inside Claude Code (status line)** — e.g. `conduit: GLM glm-5.3` (via
   your statusline polling `/_gateway/status`)
3. **Desktop notification** — macOS Notification Center (or `notify-send` on
   Linux); DeepSeek toasts are throttled to one per 5 minutes

Disable with `CONDUIT_NOTIFY=0`, or selectively with `CONDUIT_CHAT_NOTICE=0` /
`CONDUIT_DESKTOP_NOTIFY=0`.

## Critical constraint

The Anthropic API does not expose a per-request "this will be billed to API
credits" flag. Billing mode is a property of the credential. This gateway only
reacts to observable HTTP signals (status, `error.type`, rate-limit headers).

Not every `429` is quota. Claude Code distinguishes plan limits
(`anthropic-ratelimit-unified-*` headers) from transient "Server is temporarily
limiting requests (not your usage limit)" throttles. Only the former opens the
breaker. Details: [`FINDINGS.md`](./FINDINGS.md).

## Environment

Common variables below. The complete list is in
[docs/reference/environment.md](docs/reference/environment.md).

| Variable | Required | Purpose |
|---|---|---|
| `ZAI_API_KEY` | **yes** (gateway) | Z.ai API key used when routing to GLM. Stored in `~/.config/conduit/.env` |
| `DEEPSEEK_API_KEY` | no | Enables the terminal DeepSeek tier when set. Stored in `~/.config/conduit/.env` |
| `TYPESAFE_API_KEY` | no | Enables Jev routing mode when set (`./setup.sh` asks once; Enter to skip). Stored in `~/.config/conduit/.env` |
| `CONDUIT_JEV_TIMEOUT_MS` | no | Jev round-trip cap before fail-open (default `4000`) |
| `CONDUIT_SKIP_JEV_PROMPT` | no | Set to `1` to make `./setup.sh` skip the TypeSafe key prompt |
| `ANTHROPIC_BASE_URL` | for Claude Code | Set to `http://127.0.0.1:8787` by `./setup.sh` |
| `CLAUDE_GLM_GATEWAY_CONFIG` | no | Alternate config path |
| `CLAUDE_GLM_GATEWAY_LISTEN` | no | Override `listen` |
| `CLAUDE_GLM_GATEWAY_STATE_PATH` | no | Breaker state file |
| `CLAUDE_GLM_GATEWAY_CAPTURE_PATH` | no | Upstream error JSONL |
| `CLAUDE_GLM_GATEWAY_FAILOVER_PROVIDER` | no | `glm` or `deepseek`: first failover tier on Anthropic quota (overrides `[breaker] failover_provider`) |
| `CONDUIT_FAILOVER_MODEL` | no | DeepSeek model used for every quota failover (default `deepseek-v4-flash`) |
| `CONDUIT_NOTIFY` | no | Set to `0` to disable all failover notices |
| `CONDUIT_CHAT_NOTICE` | no | Set to `0` to disable in-chat notice |
| `CONDUIT_DESKTOP_NOTIFY` | no | Set to `0` to disable desktop toast |
| `CONDUIT_OTHER_GATEWAY_LABEL` | no | launchd label of another gateway to stop during setup |
| `CONDUIT_LOCAL_TOKEN` | no | Marker credential for token-less clients (default `conduit-local`). Used by the OpenCode wiring |
| `CONDUIT_LOCAL_PROVIDER` | no | Provider for local-token traffic: `glm` (default), `deepseek`, or `anthropic` |
| `CONDUIT_GATEWAY_URL` | no | Gateway URL used by `conduitctl` (default `http://127.0.0.1:8787`) |
| `CONDUIT_DECISIONS_PATH` | no | Decision log path for `conduitctl decisions` (default under `~/.local/state/conduit`) |
| `CONDUIT_WIRE_OPENCODE` | no | Set to `1` to have `./setup.sh` wire OpenCode to the gateway |

## Model mapping

On the DeepSeek tier only, a tool named `Artifact` is dropped from the request
before forwarding (its `input_schema` is rejected by DeepSeek's
Anthropic-compatible validator, which would fail the tier outright while
Anthropic and GLM accept it). If that was the only declared tool, the request
goes out without a `tools` key at all. This applies in every routing mode and
is the one place conduit does not forward your tool list untouched.

Also on the DeepSeek tier only, a request that carries tools but has an
assistant turn without an echoed `thinking` block (typical after a failover
mid-session: Anthropic turns that skipped thinking, `redacted_thinking`, or
GLM-served turns) is sent with `thinking` set to `disabled` and its
`thinking`/`redacted_thinking` blocks removed. DeepSeek thinks by default and
otherwise rejects such a request with 400 "The `content[].thinking` in the
thinking mode must be passed back to the API". Histories that already echo
thinking on every assistant turn are forwarded with thinking intact.

Claude Code sends Anthropic model IDs. On the GLM/DeepSeek paths the gateway
rewrites only the JSON `model` field using `[glm.model_map]` /
`[deepseek.model_map]` / `default_model` (see `config.example.toml`).

| Claude Code sends | GLM receives | DeepSeek receives |
|---|---|---|
| opus / sonnet | `glm-5.3` | `deepseek-v4-flash` |
| haiku | `glm-5.3-flash` | `deepseek-v4-flash` |
| anything else | `glm-5.3` | `deepseek-v4-flash` |

A pinned model (via UI or `/_gateway/route`) overrides all of the above, and so
does a Jev pick in `jev` mode — including on the Anthropic path when Jev chooses
a different Claude model than the one requested.

## Tests

```bash
make test
```

## Non-goals

No billing-grade cost accounting (the Spend tab shows estimates), no mid-stream provider splicing, no response caching, no
non-loopback bind, no gateway auth beyond localhost, no LLM-based routing
without explicit opt-in (`jev` mode is off by default and needs a key you
provide).
