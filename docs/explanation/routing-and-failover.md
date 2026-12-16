# Routing and failover

This page explains how conduit decides which upstream answers a request, from
the moment the agent's `POST /v1/messages` arrives until a reply streams back.
It covers the three routing modes (auto, pinned, jev), the local marker token
path, the per-model circuit breaker that detects an exhausted Claude plan, the
failover chain to GLM and DeepSeek, the request rewrites the DeepSeek tier
needs, model mapping, and the three ways conduit tells you that routing
changed. Jev mode is summarized here and explained in depth in
[jev-routing.md](jev-routing.md). Every statement is taken from the code listed
under [Sources](#sources).

## The request path at a glance

Every proxied request runs through one handler (`Gateway.handleProxy` in
`internal/proxy/proxy.go`). The branches run in a fixed order, and the first
branch that matches wins.

```mermaid
flowchart TD
    IN["Request on any path except /_gateway/*"] --> CAP{"Body larger than 32 MiB?"}
    CAP -- yes --> E413["413, nothing sent upstream"]
    CAP -- no --> MODEL["Read the model field (extractModel)"]
    MODEL --> PIN{"Pinned provider set? (forced_provider)"}
    PIN -- glm --> SG["serveGLM"]
    PIN -- deepseek --> SDP["serveDeepSeek, or 502 if no DEEPSEEK_API_KEY"]
    PIN -- anthropic --> SAP["serveAnthropic, quota failover suppressed"]
    PIN -- none --> LT{"Credential is the local marker token?"}
    LT -- yes --> LP["CONDUIT_LOCAL_PROVIDER: glm (default), deepseek or anthropic"]
    LT -- no --> BD["breaker.Decide(anthropic, model): CLOSED, OPEN or PROBE"]
    BD --> JG{"Jev gate passes?"}
    JG -- yes --> JEV["route.Router.Decide"]
    JEV -- "decision ok" --> JS["Serve Jev's provider and model"]
    JEV -- "fail-open" --> ST
    JG -- no --> ST{"Breaker state for the requested model"}
    ST -- CLOSED --> SA["serveAnthropic"]
    ST -- PROBE --> SAPR["serveAnthropic as the half-open probe"]
    ST -- OPEN --> FO["serveFailover"]
    SA -- "quota error, nothing written yet" --> FO
    FO -- "failover_provider = glm (default)" --> G["serveGLM"]
    FO -- "failover_provider = deepseek and key set" --> D["serveDeepSeek with failover_model"]
    G -- "unreachable, 401, 403, 408, 429 or 5xx, and key set" --> D2["serveDeepSeek with failover_model"]
```

The Jev gate passes only when all of these are true:

- The mode is `jev`.
- The requested model's breaker state is not PROBE.
- It is not the case that `plan_first` is on and the requested model's breaker
  is OPEN.
- Jev is enabled (a `TYPESAFE_API_KEY` is configured).
- The body has a `model` field and the method is `POST`.

## Routing modes

conduit stores the mode, the pin and the jev cost policy in the breaker's
persisted state (`state.json`), so they survive restarts. Change them with the
control page, `conduitctl route`, or `POST /_gateway/route`.

| Mode | What happens | How to select it |
|---|---|---|
| Auto (`auto`, the default) | Anthropic while the breaker for the requested model is CLOSED. OPEN sends the request to the failover tier. PROBE sends one request to Anthropic to test recovery. | `{"mode":"auto"}`, `{"clear":true}`, `conduitctl route auto` |
| Pinned (`pinned`) | Every request goes to the pinned provider, optionally with a pinned model. The breaker state is ignored. | `{"provider":"glm","model":"glm-5.3"}`, `conduitctl route pin glm glm-5.3` |
| Jev (`jev`) | Per call, Jev picks a provider and model from the catalog. Any router failure falls back to auto for that call. | `{"mode":"jev"}`, optionally with `"cost_policy"`, `conduitctl route jev [quality\|balanced\|budget]` |

Mode invariants (`Breaker.SetForce`, `Breaker.SetMode`):

- Setting a pin sets the mode to `pinned`. Clearing the pin sets `auto`.
- Selecting `auto` or `jev` clears any pin.
- `{"mode":"pinned"}` returns 400 unless a provider was pinned before.
- `{"mode":"jev"}` returns 400 when no `TYPESAFE_API_KEY` is configured.
- `cost_policy` is accepted with `{"mode":"jev"}` or on its own. On its own it
  changes only the policy and keeps the current mode. Combined with `clear`, a
  provider, or a non-jev mode, it returns 400.
- Pinning `deepseek` returns 400 when `DEEPSEEK_API_KEY` is unset.

### Pinned mode details

- **Pinned to Anthropic.** The request is forwarded with the inbound credential.
  A quota error still opens the breaker for that model, but the request is not
  replayed on the failover tier: the client receives the raw error. The check is
  `g.breaker.ForcedProvider() != "anthropic"` in `serveAnthropic`.
- **Pinned to GLM.** `serveGLM` uses the pinned model if one is set, otherwise
  the GLM model map. If GLM fails with a fallback-worthy status (see
  [GLM to DeepSeek](#glm-to-deepseek)), the request still falls to DeepSeek when
  a DeepSeek key exists. Pinning suppresses only the Anthropic quota failover,
  not the GLM to DeepSeek fallback.
- **Pinned to DeepSeek.** `serveDeepSeek` uses the pinned model if one is set.
  Without a DeepSeek key the gateway answers 502 with
  `route forced to deepseek but DEEPSEEK_API_KEY is unset`.

### Local marker token path

Clients without a Claude credential, such as OpenCode, authenticate to the
gateway with a marker string (`conduit-local` by default, override with
`CONDUIT_LOCAL_TOKEN`). `usesLocalToken` matches it in either
`Authorization: Bearer <token>` or `X-Api-Key: <token>`. Such requests skip the
breaker and jev entirely and go to `CONDUIT_LOCAL_PROVIDER`:

| `CONDUIT_LOCAL_PROVIDER` | Served by |
|---|---|
| `glm` (default, also when unset) | `serveGLM` |
| `deepseek` | `serveDeepSeek` when `DEEPSEEK_API_KEY` is set |
| `anthropic` | `serveAnthropic` |

Any other value makes `config.Load` fail at startup.

### Jev mode in one paragraph

In jev mode the gateway builds the candidate list (`jevCandidates`), then asks
the router. With `plan_first = true` (the default) only `anthropic/*` entries
are candidates. Anthropic entries are dropped when the requested model's
breaker is OPEN (all of them, not just the requested one) or when that
candidate's own model is OPEN. DeepSeek entries are dropped when no DeepSeek
key is set. A successful decision is served on the chosen provider with the
`model` field rewritten to the pick, and the response carries
`X-Conduit-Decision` with the decision source. A failed decision sets
`X-Conduit-Decision: fail_open` and continues down the auto path. See
[jev-routing.md](jev-routing.md) for the dossier, classifier, cost policies,
leases and switch-cost guards.

## The circuit breaker

The breaker (`internal/breaker`) keeps one entry per upstream and model, keyed
`anthropic|<model>`. An exhausted `claude-opus-5-5` does not affect requests
for `claude-sonnet-5`: each model trips and recovers on its own. No entry means
CLOSED.

```mermaid
stateDiagram-v2
    [*] --> CLOSED
    CLOSED --> OPEN: quota error (429 with unified headers, 403 billing)\nor proactive threshold on a 2xx
    OPEN --> OPEN: another quota signal\n(until and reason refreshed, opened_at kept)
    OPEN --> PROBE: until elapsed and probe_on_expiry = true\n(next Decide for this model)
    OPEN --> CLOSED: until elapsed and probe_on_expiry = false
    PROBE --> CLOSED: probe answered 2xx
    PROBE --> OPEN: probe answered with a quota error
    PROBE --> PROBE: probe answered auth, client or transient error
```

### States

- **CLOSED.** Requests for the model go to Anthropic.
- **OPEN.** The plan is treated as exhausted for this model until `until`.
  Requests go to the failover tier (in auto mode, and in jev mode either through
  the plan-first bypass or through fail-open).
- **PROBE.** The open window has expired. Requests go to Anthropic with the
  requested model so the entry can resolve. A 2xx closes the entry
  (`Breaker.Close`), and a quota error reopens it (`Breaker.ReOpenFromProbe`,
  which calls `Open`). Any other outcome leaves the entry in PROBE, so the next
  request for that model is a probe too.

Two accessors read the state:

- `Breaker.Decide` is the request-path accessor. It may move an expired OPEN
  entry to PROBE (or delete it when `probe_on_expiry = false`), persist, and log
  `BREAKER PROBE` or `BREAKER CLOSED`.
- `Breaker.State` is read-only. Jev candidate filtering uses it so that looking
  at a model this call may never use does not change that model's entry.

All breaker state (entries, last quota event, mode, pin, cost policy) is
written atomically to `state.json` (temporary file plus rename, mode 0600) on
every change and reloaded at startup.

### How an Anthropic error is classified

`serveAnthropic` hands every non-2xx response to
`classify.ClassifyAnthropic(status, headers, body, treat_headerless_429_as_quota)`,
which returns one of `OK`, `Quota`, `Transient`, `Auth`, `ClientError` or
`Other`. The body's `error.type` and lowercased `error.message` feed the rules.

| Status | Condition | Class | Reason string |
|---|---|---|---|
| 2xx | | OK | `2xx` |
| 401 | | Auth | `401` |
| 400 | | ClientError | `400` |
| 403 | `error.type = billing_error` | Quota | `billing_error` |
| 403 | `error.type = permission_error` | Auth | `permission_error` |
| 403 | other type, message contains `credit` or `billing` | Quota | `403_billingish` |
| 403 | anything else | Auth | `403_<type>` |
| 429 | message contains `not your usage limit` or `temporarily limiting` | Transient | `capacity_throttle` |
| 429 | any `anthropic-ratelimit-unified-*` header present | Quota | `unified_<status>` or `rate_limit_error` |
| 429 | no unified header, type `rate_limit_error` or empty, opt-in on | Quota (then re-checked, see below) | `429_no_unified_headers_as_quota` |
| 429 | no unified header, type `rate_limit_error` or empty | Transient | `429_no_unified_headers` |
| 429 | no unified header, other type | Transient | `429_<type>` |
| 500, 502, 503, 529 | | Transient | the error type, or the status |
| other 5xx | | Transient | the status |
| other | | Other | `<status>_<type>` |

The capacity-throttle message check runs first, so a 429 that says "not your
usage limit" is Transient even if it also carries unified headers.

#### Unified rate-limit headers

A 429 is a plan-quota signal when it carries any header whose name starts with
`anthropic-ratelimit-unified-` (`hasUnifiedQuotaHeaders`). The reason string
comes from `unifiedStatus`: the value of `anthropic-ratelimit-unified-status`
if present, otherwise the first per-window `...-status` header whose value is
`exceeded`, `rejected` or `rate_limited`. Example reason: `unified_rejected`.

#### The headerless 429 opt-in

`treat_headerless_429_as_quota` (default `false`, env
`CLAUDE_GLM_GATEWAY_TREAT_HEADERLESS_429_AS_QUOTA`) lets a bare
`rate_limit_error` 429 count as quota, for accounts whose real plan-limit 429s
never carry unified headers. The proxy then double-checks with the plan
windows: `usage.Service.PlanExhausted` reads quota-axi and reports exhausted
when any window shows 3% or less remaining (`exhaustedPercent = 3.0`). If
quota-axi is missing, fails, or shows room left, the proxy demotes the result
to Transient with reason `429_no_unified_headers_plan_not_exhausted`, so the
request is retried on Anthropic and never fails over.

#### What each class does

| Class | Action in `serveAnthropic` |
|---|---|
| OK | Run the proactive check (below). If this call is a probe, close the entry. Stream the reply. |
| Quota | Open the breaker for the model actually sent upstream. If nothing has reached the client and the route is not pinned to Anthropic, replay the request on the failover tier (`serveFailover`). |
| Transient | Retry Anthropic. Network errors are retried the same way. |
| Auth, ClientError, Other | Surface the response to the client unchanged. No breaker change, no failover. |

Retries: `serveAnthropic` makes up to `1 + max_transient_retries` attempts
(default `max_transient_retries = 2`, so 3 attempts). Before attempt `n` it
sleeps a jittered backoff: base `2^n x 200 ms` capped at 5 s, then a random
value between half the base and the full base. Attempt 1 waits 200 to 400 ms,
attempt 2 waits 400 to 800 ms. When attempts run out, the last upstream
response is surfaced. If Anthropic was never reachable, the client gets 502.

Errors are classified only before any byte is written to the client.
`roundTrip` buffers non-2xx bodies (up to 8 MiB) and returns 2xx bodies live,
so a successful stream is never held back and providers are never spliced
mid-stream.

### How `until` is computed

`classify.untilFromHeaders` picks the first usable value, in this order:

1. `Retry-After` as whole seconds greater than 0, or as an HTTP date in the
   future.
2. `anthropic-ratelimit-unified-5h-reset`, then
   `anthropic-ratelimit-unified-7d-reset`, then
   `anthropic-ratelimit-unified-reset`, each as Unix epoch seconds in the
   future.
3. Any header named `anthropic-ratelimit-*-reset` or `x-ratelimit-*-reset`
   whose value is Unix epoch seconds greater than 1,000,000,000 in the future,
   or an RFC 3339 time in the future.
4. Nothing: `until` stays zero.

`Breaker.Open` then replaces a zero `until`, or one not after now, with
now plus `fallback_open_seconds` (default 300, env
`CLAUDE_GLM_GATEWAY_FALLBACK_OPEN_SECONDS`; values of 0 or less become 300).

### Proactive thresholds

On a 2xx from Anthropic, `classify.ProactiveQuota` can open the breaker before
any 429 arrives. Both thresholds are off (0) by default.

- `proactive_utilization` (float): opens when any
  `anthropic-ratelimit-unified-*-utilization` header is at or above the value.
  The `...-overage-utilization` header is skipped, because it reports the
  organization-wide overage pool, not a plan window.
- `proactive_threshold` (int, env `CLAUDE_GLM_GATEWAY_PROACTIVE_THRESHOLD`):
  opens when any `anthropic-ratelimit-*-remaining` or `x-ratelimit-*-remaining`
  header is below the value.

The proactive check deliberately ignores `anthropic-ratelimit-unified-status`
on a 2xx, because an `exceeded` or `rejected` value has been observed on healthy
200 responses. The successful reply that triggered the check is still delivered
from Anthropic. The breaker opens with reason `proactive_<header>=<value>`, and
the next request for that model goes to the failover tier.

### Probe on expiry

With `probe_on_expiry = true` (default), the first `Breaker.Decide` call after
`until` moves the entry to PROBE and that request goes to Anthropic. With
`probe_on_expiry = false`, the entry is deleted and the request goes to
Anthropic as an ordinary CLOSED request.

In jev mode, a PROBE on the requested model bypasses Jev, so the probe uses the
requested model and carries no `X-Conduit-Decision` header. If Jev picks a
different Claude model whose own window has expired, `probeDue` turns that call
into the probe for the picked model.

## The failover chain

### Choosing the first failover tier

`[breaker] failover_provider` (env `CLAUDE_GLM_GATEWAY_FAILOVER_PROVIDER`)
selects the tier `serveFailover` uses:

| Value | Effective tier (`Gateway.failoverProvider`) |
|---|---|
| `glm` (default) | GLM, with DeepSeek behind it when a DeepSeek key is set |
| `deepseek` with `DEEPSEEK_API_KEY` set | DeepSeek directly. GLM is not contacted. |
| `deepseek` without a key | Degrades to GLM, so a failover never fails on a missing key |

Any other value makes `config.Load` fail.

### Which model the failover tier receives

The model depends on the tier:

- **GLM tier.** `serveGLM` maps the requested Claude model through the GLM
  model map (see [Model mapping](#model-mapping)). In jev mode, when the model
  sent to Anthropic differed from the requested one, the quota failover uses the
  GLM mapping of the model that was actually sent.
- **DeepSeek tier.** Every quota failover (reason `quota`) and every GLM to
  DeepSeek fallback (reason `glm_*`) uses the single
  `[deepseek] failover_model` (default `deepseek-v4-flash`, env
  `CONDUIT_FAILOVER_MODEL`). `FailoverModelDeepSeek` falls back to
  `default_model`, then `deepseek-v4-flash`, if it is empty. A pinned DeepSeek
  model still overrides it.

### GLM to DeepSeek

`serveGLM` hands the request to DeepSeek (`tryDeepSeek`) when GLM:

- is unreachable (transport error), reason `glm_unreachable`, or
- answers 401, 403, 408 or 429, or any status of 500 or above, reason
  `glm_<status>` (`shouldFallToDeepSeek`).

This happens only when `DEEPSEEK_API_KEY` is set. Without it, the GLM error is
surfaced (502 with the redacted transport error when unreachable). Other 4xx
answers, such as 400, are surfaced, because DeepSeek would fail them the same
way. The fallback applies on every path into `serveGLM`: auto failover, pinned
GLM, the local token, and a Jev GLM pick.

## DeepSeek request rewrites

`prepareDeepSeekBody` is the one place conduit changes more than the `model`
field. It runs on every path into the DeepSeek tier: failover, pin, local token
and a Jev pick.

1. **Model rewrite.** The `model` field is set to the DeepSeek model.
2. **Deferred tool definitions inlined** (`inlineToolDefinitions`). Claude Code
   with tool search adds tools mid-conversation as content blocks of type
   `tool_addition` holding a `tool_definition`. DeepSeek rejects that type
   (422). Each definition is appended to the top-level `tools` list (unless a
   tool with that name is already there) and the block is replaced by a
   `tool_reference` by name. An `Artifact` addition is dropped outright, and a
   message left with no blocks is dropped.
3. **Artifact tool dropped** (`dropArtifactTool`). A tool named `Artifact` is
   removed from `tools`, because DeepSeek's validator rejects its
   `input_schema`. If it was the only tool, the `tools` key is omitted rather
   than sent as an empty list.
4. **Thinking disabled when not echoed** (`disableUnechoedThinking`). DeepSeek
   thinks by default and rejects a tool-bearing request with 400 unless every
   earlier assistant turn echoes a non-empty `thinking` block. When the request
   has tools, the client did not already set `thinking.type = disabled`, and at
   least one assistant turn lacks such a block, conduit sets
   `"thinking": {"type":"disabled"}` and removes `thinking` and
   `redacted_thinking` blocks from every message. A turn that would be left
   empty is kept as it was.

For both GLM and DeepSeek, `roundTrip` replaces the inbound credential with the
provider key (`Authorization: Bearer <key>` and `X-Api-Key: <key>`), deletes
`Anthropic-Beta`, and sets `Anthropic-Version: 2023-06-01` when the client did
not send one. On the Anthropic path the inbound headers and credential are
forwarded unchanged.

## Model mapping

On the Anthropic path the body is forwarded byte-identical, which keeps the
prompt cache valid. The only exception is jev mode when Jev picks a different
Claude model: `rewriteModel` then re-encodes the body with the new `model`.

On the GLM and DeepSeek paths, `config.mapModel` resolves the provider model in
this order:

1. An exact key in `[glm.model_map]` or `[deepseek.model_map]`.
2. The longest map key that is a prefix of the requested model id.
3. `default_model` (`glm-5.3` for GLM, `deepseek-v4-flash` for DeepSeek).

An override always beats the map: a Jev pick, a pinned model, or (DeepSeek
only) the failover model.

| Requested model | GLM receives (default map) | DeepSeek receives |
|---|---|---|
| `claude-opus-5-5`, `claude-opus-5`, `claude-sonnet-5`, `claude-opus-4-6`, `claude-sonnet-4-6` | `glm-5.3` | `failover_model` on failover; `deepseek-v4-flash` from the map on a pin or local token |
| `claude-haiku-4-5`, `claude-haiku-4-5-20251001` | `glm-5.3-flash` | same as above |
| `claude-fable-5-1` | `glm-5.3` (not in the GLM map, so `default_model`) | same as above |
| anything else | longest prefix match, else `glm-5.3` | same as above |

## Notices

When a failover serves a reply, conduit reports it in three places
(`internal/notify`, `internal/announce`).

| Channel | When | Content | Disable |
|---|---|---|---|
| Chat notice | Only on the request that hit the quota error and failed over (`failover = true`), only on a 2xx, only when chat notices are on | `[conduit] Switched to GLM (Z.ai)...` or `[conduit] Switched to DeepSeek...` prepended to the first assistant text, plus the `X-Conduit-Notice: <provider>-failover` header | `CONDUIT_CHAT_NOTICE=0` or `CONDUIT_NOTIFY=0` |
| Status line | `route.json` is written on every GLM failover notification, every DeepSeek serve except a Jev pick, and when a probe closes the breaker. `GET /_gateway/status` reports `routing` (the failover provider while any entry is OPEN, `probe` while one is in PROBE, else `anthropic`, or the pinned provider). | For example `GLM · unified_rejected`, `DeepSeek · glm_503`, `Anthropic` | Not configurable |
| Desktop toast | GLM: when the breaker newly opens (or a proactive open). DeepSeek: on each DeepSeek serve except a Jev pick, throttled to one toast per 5 minutes. | macOS Notification Center via `osascript`, Linux via `notify-send` | `CONDUIT_DESKTOP_NOTIFY=0` or `CONDUIT_NOTIFY=0` |

The chat notice is injected into the JSON body (`announce.InjectJSON`) or into
the first text delta of an SSE stream (`announce.NewSSEInjector`). Requests
that reach the failover tier because the breaker was already OPEN get no chat
notice, but the usage ledger and request log still mark them `failover: true`.

## Worked examples

All examples use the defaults unless a step says otherwise: auto mode,
`failover_provider = "glm"`, `fallback_open_seconds = 300`,
`max_transient_retries = 2`, `probe_on_expiry = true`, `DEEPSEEK_API_KEY` set.

### Example 1: plan limit, then recovery

1. 10:00:00. Claude Code sends `claude-sonnet-5`. Breaker has no entry
   (CLOSED). Anthropic answers 429 with
   `anthropic-ratelimit-unified-status: rejected` and `Retry-After: 900`.
2. Class Quota, reason `unified_rejected`, `until` = 10:15:00. The breaker
   opens `anthropic|claude-sonnet-5`. The log shows
   `BREAKER OPEN claude-sonnet-5 -> glm (unified_rejected, retry-after=15m0s)`,
   a desktop toast appears, and `route.json` reads `GLM · unified_rejected`.
3. Nothing was written to the client, so the same request is replayed on GLM
   with `model: glm-5.3`. GLM answers 200. The reply starts with
   `[conduit] Switched to GLM (Z.ai)...`, with headers
   `X-Conduit-Provider: glm` and `X-Conduit-Notice: glm-failover`.
4. 10:05:00. Next request for `claude-sonnet-5`: OPEN, served by GLM, no chat
   notice, logged with `failover: true`.
5. 10:05:10. A request for `claude-haiku-4-5`: that model has no entry, so it
   goes to Anthropic.
6. 10:15:30. Next request for `claude-sonnet-5`: `Decide` sees the window
   expired and moves the entry to PROBE. The request goes to Anthropic and gets
   200. The entry is deleted (`BREAKER CLOSED claude-sonnet-5 (probe succeeded)`)
   and `route.json` reads `Anthropic`.

### Example 2: capacity throttle, no failover

1. Anthropic answers 429 with message
   `Server is temporarily limiting requests (not your usage limit)`.
2. Class Transient, reason `capacity_throttle`. Retry after 200 to 400 ms.
3. Second 429 of the same kind. Retry after 400 to 800 ms.
4. Third attempt answers 200. The reply comes from Anthropic. The breaker is
   untouched. If the third attempt had also been a 429, that 429 would be
   returned to the client.

### Example 3: GLM down while the plan is out

1. The breaker for `claude-opus-5-5` is OPEN. A request arrives and goes to
   `serveFailover`, then `serveGLM` with `glm-5.3`.
2. GLM answers 503. `shouldFallToDeepSeek(503)` is true and a DeepSeek key is
   set, so `serveDeepSeek` runs with reason `glm_503` and the failover model
   `deepseek-v4-flash`.
3. The body is rewritten: `model` set and `Artifact` removed from `tools`.
   The request carries tools and an earlier assistant turn served by GLM has no
   `thinking` block, so `thinking` is set to `disabled`.
4. DeepSeek answers 200 with `X-Conduit-Provider: deepseek`. `route.json` reads
   `DeepSeek · glm_503`. A desktop toast appears unless one was shown in the
   last 5 minutes. No chat notice, because this request did not itself hit the
   quota error.

### Example 4: headerless 429 with the opt-in

1. `treat_headerless_429_as_quota = true`. Anthropic answers 429
   `rate_limit_error` without unified headers.
2. `ClassifyAnthropic` returns Quota with reason
   `429_no_unified_headers_as_quota`.
3. The proxy asks `PlanExhausted`. quota-axi reports the 5-hour window at 41%
   remaining. The result is demoted to Transient
   (`429_no_unified_headers_plan_not_exhausted`) and Anthropic is retried.
4. Had quota-axi reported 2% remaining, the breaker would open with
   `until` = now + 300 s (no reset header) and the request would fail over.

## Sources

- `internal/proxy/proxy.go`: `Gateway.handleProxy`, `Gateway.handleRoute`,
  `Gateway.jevCandidates`, `Gateway.probeDue`, `Gateway.serveAnthropic`,
  `Gateway.serveGLM`, `Gateway.serveFailover`, `Gateway.failoverProvider`,
  `Gateway.failoverModelFor`, `Gateway.notifyFailover`, `Gateway.tryDeepSeek`,
  `Gateway.serveDeepSeek`, `Gateway.usesLocalToken`, `Gateway.roundTrip`,
  `Gateway.writeUpstream`, `shouldFallToDeepSeek`, `isFailoverReason`,
  `rewriteModel`, `prepareDeepSeekBody`, `inlineToolDefinitions`,
  `disableUnechoedThinking`, `stripThinkingBlocks`, `echoesThinking`,
  `dropArtifactTool`, `jitteredBackoff`, `maxProxyBodyBytes`.
- `internal/classify/classify.go`: `ClassifyAnthropic`, `classify429`,
  `hasUnifiedQuotaHeaders`, `unifiedStatus`, `ProactiveQuota`,
  `untilFromHeaders`.
- `internal/breaker/breaker.go`: `Breaker.Decide`, `Breaker.State`,
  `Breaker.effective`, `expired`, `Breaker.Open`, `Breaker.Close`,
  `Breaker.ReOpenFromProbe`, `Breaker.RoutingProvider`, `Breaker.SetForce`,
  `Breaker.SetMode`, `Breaker.SetCostPolicy`, `Breaker.persistLocked`.
- `internal/config/config.go`: `Default`, `Load`, `applyEnv`,
  `Config.MapModel`, `Config.MapModelDeepSeek`, `Config.FailoverModelDeepSeek`,
  `mapModel`.
- `internal/usage/exhausted.go`: `Service.PlanExhausted`, `exhaustedPercent`.
- `internal/notify/notify.go`: `SetEnabledFromEnv`, `FailoverToGLM`,
  `FailoverToDeepSeek`, `BackToAnthropic`.
- `internal/announce/announce.go`: `DefaultNotice`, `DeepSeekNotice`,
  `InjectJSON`, `NewSSEInjector`.
