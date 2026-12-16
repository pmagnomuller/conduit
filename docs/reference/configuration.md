# Configuration reference (`config.toml`)

This page lists every key the conduit gateway reads from `config.toml`, grouped by TOML table. For each key you get its type, the real default from `internal/config/config.go` (`Default()` plus the fix-ups in `Load()`), what it controls, the environment variable that overrides it (if any), and the validation that `Load()` applies. The file is optional: when it does not exist, the gateway runs on built-in defaults plus environment variables. The only hard requirement at startup is a Z.ai key (`ZAI_API_KEY` by default). For environment variables, see [Environment variables](environment.md).

## Where the file is read from

The gateway binary takes one flag, `-config <path>`. `config.Load` resolves the path as follows:

1. If you pass `-config`, that path is used. A leading `~/` is expanded.
2. Otherwise `CLAUDE_GLM_GATEWAY_CONFIG`, if set (with `~/` expanded).
3. Otherwise `$XDG_CONFIG_HOME/conduit/config.toml`, if `XDG_CONFIG_HOME` is set.
4. Otherwise `~/.config/conduit/config.toml`.

The macOS LaunchAgent (`contrib/macos/com.pedro.conduit.plist`), `scripts/conduit-run` and the non-macOS `start_nohup` path in `scripts/lib.sh` all pass `-config` explicitly, so steps 2-4 apply only when you run the binary by hand without `-config`.

A missing file is not an error. Any other read error fails with `read config <path>: ...`; a TOML syntax error fails with `parse config <path>: ...`.

## Load order

`config.Load` builds the effective configuration in this order. Later steps win.

1. Built-in defaults from `Default()`.
2. `config.toml`, unmarshalled on top of the defaults. Keys you omit keep their default value.
3. The `.env` file in the same directory as the config file, loaded into the process environment without overriding variables that are already set. See [Environment variables](environment.md#how-the-env-file-is-loaded).
4. Environment overrides (`applyEnv`): the `CLAUDE_GLM_GATEWAY_*` variables, `CONDUIT_FAILOVER_MODEL` and `CONDUIT_JEV_TIMEOUT_MS`.
5. API key resolution, default fill-ins, path expansion and validation.

Unknown keys in `config.toml` are ignored, not rejected. `Load` does not enable strict decoding, so a misspelled key silently has no effect.

Paths in the keys below that accept `~/` are expanded with `ExpandHome`, which only handles a leading `~/`. Environment variables such as `$HOME` inside a TOML string are not expanded.

## Top-level keys

| Key | Type | Default | Env override | Description |
|---|---|---|---|---|
| `listen` | string | `"127.0.0.1:8787"` | `CLAUDE_GLM_GATEWAY_LISTEN` | TCP address the gateway listens on. |

Validation:

- `Load` rejects any value that does not start with the string `127.0.0.1` or `localhost`: `listen must bind to loopback only (got "...")`. An IPv6 loopback such as `[::1]:8787` is rejected by this check.
- After binding, `cmd/gateway/main.go` checks again that the bound IP is a loopback address and exits with `conduit: refusing non-loopback bind ...` if it is not.

The setup scripts do not read `listen`. `scripts/lib.sh` hard-codes `GATEWAY_URL="http://127.0.0.1:8787"` for the health check, `status.sh` and the Claude Code and OpenCode settings it writes. If you change `listen`, you have to update those clients by hand and set `CONDUIT_GATEWAY_URL` for `conduitctl`.

## `[anthropic]`

| Key | Type | Default | Env override | Description |
|---|---|---|---|---|
| `base_url` | string | `"https://api.anthropic.com"` | `CLAUDE_GLM_GATEWAY_ANTHROPIC_BASE_URL` | Upstream for Anthropic traffic. The inbound credential is forwarded unchanged. |
| `max_transient_retries` | int | `2` | `CLAUDE_GLM_GATEWAY_MAX_TRANSIENT_RETRIES` | Extra attempts against Anthropic after a transient failure (transport error or a response classified as transient). Total attempts are `1 + max_transient_retries`. |

Validation: a negative `max_transient_retries` is clamped to `0`.

## `[glm]`

GLM (Z.ai) is the default failover tier.

| Key | Type | Default | Env override | Description |
|---|---|---|---|---|
| `base_url` | string | `"https://api.z.ai/api/anthropic"` | `CLAUDE_GLM_GATEWAY_GLM_BASE_URL` | Anthropic-compatible Z.ai endpoint. |
| `api_key_env` | string | `"ZAI_API_KEY"` | none | Name of the environment variable that holds the Z.ai key. An empty value falls back to `ZAI_API_KEY`. |
| `default_model` | string | `"glm-5.3"` | `CLAUDE_GLM_GATEWAY_GLM_DEFAULT_MODEL` | GLM model used when the requested Claude model has no `model_map` match. |
| `model_map` | table (string to string) | See [Default GLM model map](#default-glm-model-map) | none | Rewrites a Claude model ID to a GLM model ID when a request is served by GLM. |

Validation:

- The key named by `api_key_env` must be set (in the environment or the `.env` file). If it is empty, `Load` fails with an error that starts `<VAR> is unset` and tells you to put it in `<config dir>/.env` or export it before starting the gateway. This is the only required secret.
- A `[glm.model_map]` table in TOML is merged into the default map: your entries are added or override the same keys, and the other default entries stay. You cannot remove a default entry; map it to `""` to make the lookup skip it (an empty value is treated as no match). The same applies to `[deepseek.model_map]`. Verified with go-toml v2 against `Load`.

### How model mapping works

`MapModel` (GLM) and `MapModelDeepSeek` use the same lookup, `mapModel`:

1. An exact key match with a non-empty value wins.
2. Otherwise, the longest key that is a prefix of the requested model wins. For example, a dated ID such as `claude-haiku-4-5-20251001` matches `claude-haiku-4-5` if no exact entry exists.
3. Otherwise `default_model`, if non-empty.
4. Otherwise no mapping. For DeepSeek the gateway then answers 502 with `no DeepSeek model mapping for "..." and default_model unset`.

### Default GLM model map

| Claude model | GLM model |
|---|---|
| `claude-opus-5-5` | `glm-5.3` |
| `claude-opus-5` | `glm-5.3` |
| `claude-sonnet-5` | `glm-5.3` |
| `claude-haiku-4-5` | `glm-5.3-flash` |
| `claude-opus-4-6` | `glm-5.3` |
| `claude-sonnet-4-6` | `glm-5.3` |
| `claude-haiku-4-5-20251001` | `glm-5.3-flash` |

`claude-fable-5-1` has no entry, so it maps to `default_model` (`glm-5.3`).

## `[deepseek]`

DeepSeek is the terminal failover tier behind GLM, or the primary failover tier when `[breaker] failover_provider = "deepseek"`. The tier is enabled only when the resolved API key is non-empty; otherwise it is skipped.

| Key | Type | Default | Env override | Description |
|---|---|---|---|---|
| `base_url` | string | `"https://api.deepseek.com/anthropic"` | none | Anthropic-compatible DeepSeek endpoint. |
| `api_key_env` | string | `"DEEPSEEK_API_KEY"` | none | Name of the environment variable that holds the DeepSeek key. An empty value falls back to `DEEPSEEK_API_KEY`. The key is optional. |
| `default_model` | string | `"deepseek-v4-flash"` | none | DeepSeek model used when `model_map` has no match (pinned and local-token routing). |
| `failover_model` | string | `"deepseek-v4-flash"` | `CONDUIT_FAILOVER_MODEL` | The single model every quota failover request to DeepSeek uses, whatever Claude model was requested. Jev picks and pinned routing do not use it. |
| `model_map` | table (string to string) | See [Default DeepSeek model map](#default-deepseek-model-map) | none | Claude-to-DeepSeek rewrites for pinned and local-token routing. TOML entries are merged into the defaults, as for `[glm.model_map]`. |

If `failover_model` is empty, `FailoverModelDeepSeek()` falls back to `default_model`, then to `deepseek-v4-flash`.

### Default DeepSeek model map

| Claude model | DeepSeek model |
|---|---|
| `claude-fable-5-1` | `deepseek-v4-flash` |
| `claude-opus-5-5` | `deepseek-v4-flash` |
| `claude-opus-5` | `deepseek-v4-flash` |
| `claude-sonnet-5` | `deepseek-v4-flash` |
| `claude-haiku-4-5` | `deepseek-v4-flash` |

## `[breaker]`

The circuit breaker tracks Anthropic quota per model and decides when to fail over.

| Key | Type | Default | Env override | Description |
|---|---|---|---|---|
| `fallback_open_seconds` | int | `300` | `CLAUDE_GLM_GATEWAY_FALLBACK_OPEN_SECONDS` | How long the breaker stays OPEN when the upstream response gives no usable reset time. A reset time from the response headers takes precedence when it is in the future. |
| `proactive_threshold` | int | `0` (disabled) | `CLAUDE_GLM_GATEWAY_PROACTIVE_THRESHOLD` | When greater than 0, open the breaker after a successful Anthropic response whose `anthropic-ratelimit-*-remaining` or `x-ratelimit-*-remaining` header is below this number. |
| `proactive_utilization` | float | `0` (disabled) | none | When greater than 0, open the breaker after a successful response whose `anthropic-ratelimit-unified-*-utilization` header is at or above this value. The `-overage-utilization` header is ignored. |
| `probe_on_expiry` | bool | `true` | none | When the OPEN window expires, send one probe request to Anthropic before closing. With `false`, the breaker closes as soon as the window expires. |
| `failover_provider` | string | `"glm"` | `CLAUDE_GLM_GATEWAY_FAILOVER_PROVIDER` | First failover tier when the Anthropic breaker opens: `glm` or `deepseek`. With `deepseek` and no DeepSeek key, the gateway uses GLM. |
| `treat_headerless_429_as_quota` | bool | `false` | `CLAUDE_GLM_GATEWAY_TREAT_HEADERLESS_429_AS_QUOTA` | Treat a 429 `rate_limit_error` without unified rate-limit headers as a quota event instead of a transient one. See the note below. |

Validation:

- `fallback_open_seconds` of `0` or less is reset to `300`.
- `failover_provider`: an empty value becomes `glm`. Any value other than `glm` or `deepseek` fails with `breaker.failover_provider must be glm or deepseek (got "...")`. This check runs after the environment override, so an invalid `CLAUDE_GLM_GATEWAY_FAILOVER_PROVIDER` also fails startup.

Note on `treat_headerless_429_as_quota`: even when it is `true`, the proxy only fails over if the Claude plan windows read from `quota-axi` confirm that a window has 3% or less remaining (`exhaustedPercent = 3.0` in `internal/usage/exhausted.go`). If `quota-axi` is not on `PATH`, if `[spend] claude_quota = false`, or if the plan still has room, the 429 stays transient and is retried. Messages such as "not your usage limit" and "temporarily limiting" always stay transient.

## `[log]`

| Key | Type | Default | Env override | Description |
|---|---|---|---|---|
| `level` | string | `"info"` | `CLAUDE_GLM_GATEWAY_LOG_LEVEL` | Log level for the JSON logger on stdout. Accepted (case-insensitive): `debug`, `info`, `warn`, `warning`, `error`. Any other value means `info`. |
| `capture_upstream_errors` | bool | `true` | none | Append non-2xx Anthropic responses (status, headers, body, classification reason) to `capture_path`. |
| `capture_path` | string | `"~/.local/state/conduit/upstream-errors.jsonl"` | `CLAUDE_GLM_GATEWAY_CAPTURE_PATH` | JSONL file for captured upstream errors. `~/` is expanded. An empty path disables capture even when `capture_upstream_errors` is `true`. |

## `[paths]`

| Key | Type | Default | Env override | Description |
|---|---|---|---|---|
| `state_path` | string | `""`, resolved to `$XDG_STATE_HOME/conduit/state.json` or `~/.local/state/conduit/state.json` | `CLAUDE_GLM_GATEWAY_STATE_PATH` | Breaker persistence file. It also stores the routing mode, the pinned provider and model, and the Jev cost policy. `~/` is expanded. |

Only `state_path` consults `XDG_STATE_HOME`. The other state files (`capture_path`, `[spend] usage_path`, `[jev] decisions_path`) default to fixed `~/.local/state/conduit/...` paths.

## `[jev]`

Jev routing mode asks TypeSafe System One to pick a provider and model per call. The mode is inert unless the key named by `api_key_env` is set. You select the mode at runtime (control page, `conduitctl route jev`, or `POST /_gateway/route`), not in `config.toml`.

| Key | Type | Default | Env override | Description |
|---|---|---|---|---|
| `base_url` | string | `"https://api.typesafe.ai/v1/systemone"` | none | Jev endpoint. An empty value is reset to the default. |
| `api_key_env` | string | `"TYPESAFE_API_KEY"` | none | Name of the environment variable that holds the TypeSafe key. An empty value falls back to `TYPESAFE_API_KEY`. When the key is empty, Jev mode is disabled and `{"mode":"jev"}` is refused. |
| `timeout_ms` | int | `4000` | `CONDUIT_JEV_TIMEOUT_MS` | Deadline for Jev's answer. On timeout the call fails open to auto routing. `0` or less is reset to `4000`. |
| `lease_ttl_seconds` | int | `600` | none | How long a Jev decision may be reused within one conversation. `0` or less is reset to `600`. |
| `decisions_path` | string | `"~/.local/state/conduit/decisions.jsonl"` | none | Append-only JSONL log of every routing decision. `~/` is expanded. An empty string disables the log. The log rotates to a single `.1` file at a size cap. |
| `max_switch_context` | int | `60000` | none | Estimated context size in tokens above which switching away from the thread's current model requires `switch_confidence`. `0` means the default; a negative value disables the guard. |
| `switch_confidence` | float | `0.8` | none | Confidence Jev must give to switch models above `max_switch_context`. Below it the thread stays put (decision source `sticky`). `0` means the default. |
| `min_margin` | float | `0.15` | none | Minimum `p(top) - p(second)` from Jev before its pick is honoured. Below it the thread stays on its current model (source `low_confidence`). `0` means the default; a negative value disables the check. |
| `restrict_sensitive` | bool | `true` | none | Drop `restricted_providers` from the candidates of any call whose recent messages match `restricted_patterns`. Applies to Jev mode only; auto-mode breaker failover is not covered. |
| `restricted_providers` | array of strings | `["glm", "deepseek"]` | none | Providers removed from sensitive turns. An empty list disables the restriction. |
| `restricted_patterns` | array of strings (regexps) | See [Default restricted patterns](#default-restricted-patterns) | none | Patterns that mark a turn as sensitive. When the key is absent, the built-in list is used. A value you set replaces the built-in list. |
| `classifier` | bool | `true` | none | Local complexity classifier. Each call is scored `light`, `standard` or `heavy`; candidates are filtered to that tier's band before Jev is asked, and a Jev failure falls to the band's top model instead of plain auto. An explicit `false` is honoured. |
| `plan_first` | bool | `true` | none | While Claude has capacity, Jev is offered Claude models only. When the Anthropic breaker is OPEN for the requested model, Jev is bypassed and the failover path serves. With `false`, all providers can be offered. |
| `catalog` | array of tables | Built-in [default catalog](#default-jev-catalog) | none | Candidates Jev chooses between. See [`[[jev.catalog]]`](#jevcatalog). |

Validation:

- Every entry in `restricted_patterns` must compile as a Go regular expression. A bad pattern fails with `jev.restricted_patterns: "<pattern>": <error>`.
- The `0 means default` rule for `max_switch_context`, `switch_confidence` and `min_margin` is applied both in `Load` and in `route.New` (`orDefault`). You cannot set any of them to exactly `0`.

Setting `restricted_patterns = []` gives an empty, non-nil list, so the built-in list is not filled in and no turn is treated as sensitive. To turn the feature off, prefer `restrict_sensitive = false`.

### Default restricted patterns

From `DefaultRestrictedPatterns()`. They err toward matching; a false positive only keeps a turn on Anthropic.

| Pattern | Matches |
|---|---|
| `` (^\|[/\\\s"'=]\|\\[nt])\.env(\.[\w-]+)?($\|[\s"'/\\]) `` | `.env` and `.env.<suffix>` as a path segment, including inside escaped JSON |
| `` \.ssh/ `` | Paths under `.ssh/` |
| `` \bid_(rsa\|ed25519\|ecdsa\|dsa)\b `` | SSH private key file names |
| `` \.(pem\|p12\|pfx\|keystore\|jks)\b `` | Certificate and keystore files |
| `` \.tfvars\b\|\.tfstate\b `` | Terraform variables and state |
| `` \bkubeconfig\b\|\.kube/config `` | Kubernetes credentials |
| `` \.aws/credentials\|\.netrc\b\|\.npmrc\b\|\.pgpass\b `` | Cloud and tool credential files |
| `` \bsecrets?\.(ya?ml\|json\|toml)\b `` | `secret(s).yaml/yml/json/toml` |

The `\|` in the table source escapes the regex alternation `|` for Markdown; the real patterns contain a plain `|`.

### `[[jev.catalog]]`

Each entry is one candidate (`config.Candidate`).

| Field | Type | Default | Description |
|---|---|---|---|
| `provider` | string | none | `anthropic`, `glm` or `deepseek`. |
| `model` | string | none | Model ID sent upstream. The catalog key sent to Jev is `<provider>/<model>`. |
| `profile` | string | none | Capability prior Jev reads as criteria text. This is the main tuning lever. |
| `tier` | string | Inherited | `light`, `standard` or `heavy`. Bands the candidate for the classifier. A blank tier inherits the default catalog's tier for the same key, else `standard`. |
| `price_in` | float | Inherited | List price, USD per million input tokens. |
| `price_out` | float | Inherited | List price, USD per million output tokens. |
| `price_cache_read` | float | Inherited | USD per million cache-read tokens. |
| `price_cache_write` | float | Inherited | USD per million cache-write tokens. |

Behaviour:

- Defining any `[[jev.catalog]]` entry replaces the whole default catalog. `Default()` leaves the catalog nil so TOML entries replace rather than append; `Load` fills `DefaultCatalog()` only when the list is still empty.
- Prices are not sent to Jev under the `quality` cost policy. Under `balanced` and `budget`, each candidate's profile is sent with its list price appended (`List price: $<in> in / $<out> out per million tokens.`). Candidates without a positive input price are sent unpriced.
- For the router's price table (`priceTable` in `internal/route/router.go`), an entry's positive `price_in`, `price_out` and `price_cache_read` override the default catalog's rates for the same key, rate by rate. `price_cache_write` from a catalog override is not copied into this table.
- For the spend ledger (`NewPrices` in `internal/usage/price.go`), an entry with a positive `price_in` or `price_out` replaces the default entry for that key as a whole, so a rate you leave at 0 there counts as 0, not as the built-in rate. To override a single rate for spend, use `[[spend.prices]]`.

### Default Jev catalog

From `DefaultCatalog()`. Prices are list USD per million tokens as of 2026-09-24 (DeepSeek at peak-hour rates). Anthropic traffic on a Claude plan and GLM on the Coding Plan are not billed per token, so read these as API-equivalent estimates.

| Provider | Model | Tier | Input | Output | Cache read | Cache write |
|---|---|---|---|---|---|---|
| `anthropic` | `claude-fable-5-1` | heavy | 10 | 50 | 0.25 | 12.5 |
| `anthropic` | `claude-opus-5-5` | heavy | 4 | 20 | 0.20 | 5 |
| `anthropic` | `claude-opus-5` | heavy | 5 | 25 | 0.50 | 6.25 |
| `anthropic` | `claude-sonnet-5` | standard | 2 | 10 | 0.20 | 2.5 |
| `anthropic` | `claude-haiku-4-5` | light | 1 | 5 | 0.10 | 1.25 |
| `glm` | `glm-5.3` | standard | 1.40 | 4.40 | 0.26 | 1.40 |
| `glm` | `glm-5.3-flash` | light | 0.15 | 0.50 | 0.03 | 0.15 |
| `deepseek` | `deepseek-v4-pro` | standard | 1.32 | 3.96 | 0.044 | 1.32 |
| `deepseek` | `deepseek-v4-flash` | light | 0.30 | 1.20 | 0.006 | 0.30 |

Each entry also carries a `profile` string; read `DefaultCatalog()` for the exact text.

### Cost policy (runtime, not a config key)

The Jev cost policy (`quality`, `balanced` or `budget`) has no `config.toml` key. You set it at runtime with `conduitctl route jev <policy>`, the control page, or `{"cost_policy": "..."}` on `POST /_gateway/route`. It is persisted in the breaker state file (`[paths] state_path`, field `cost_policy`). An empty or missing value loads as `quality`.

| Policy | Effect (`internal/route/cost.go`) |
|---|---|
| `quality` (default) | Capability-first. Prices are not shown to Jev. |
| `balanced` | Jev sees each candidate's list price and is asked for the cheapest model that will still do the work well. |
| `budget` | Jev sees list prices and is asked for the cheapest model that can plausibly do the step. With the classifier on, the band shifts one lower (`heavy` to `standard`, `standard` to `light`); a call with a thinking budget never goes below `standard`. |

The policy never widens the candidate set: the breaker, `plan_first` and sensitive-turn filtering still decide which models are offered. The prices Jev sees come from the router price table described above.

## `[spend]`

Configures the per-request usage ledger, `GET /_gateway/spend`, the Spend tab, and the paid-spend alert.

| Key | Type | Default | Env override | Description |
|---|---|---|---|---|
| `usage_path` | string | `"~/.local/state/conduit/usage.jsonl"` | none | Append-only JSONL ledger of per-request usage and cost. `~/` is expanded. Empty disables recording; the spend endpoint then reports an empty ledger and the alert stays silent. The alert state is stored beside it as `<usage_path>.alert`. |
| `prices` | array of tables | `[]` | none | Price overrides. See [`[[spend.prices]]`](#spendprices). |
| `glm_billing` | string | `""` (subscription) | none | How GLM traffic is billed. `""` or `subscription`: a coding plan, recorded at USD 0. `metered`: a pay-as-you-go key, priced from the price table. |
| `alert` | bool | `true` | `CONDUIT_SPEND_NOTIFY` (`0` or `false` turns it off) | Desktop notification when today's paid spend first goes above $0, then each time it grows by `alert_step_usd`. |
| `alert_step_usd` | float | `0.50` | none | Step, in USD, between repeat alerts. `0` or less is reset to `0.50`. |
| `balance_url` | string | `"https://api.deepseek.com/user/balance"` | none | DeepSeek credit-balance endpoint. Empty disables the lookup. The lookup needs the DeepSeek key. |
| `balance_cache_seconds` | int | `120` | none | Maximum age of the cached DeepSeek balance. `0` or less is reset to `120`. |
| `claude_quota` | bool | `true` | none | Read the Claude plan windows and extra usage from `quota-axi` (when it is on `PATH`) for the spend view. `false` skips it. It also gates `treat_headerless_429_as_quota` (see [`[breaker]`](#breaker)). |

Validation: `glm_billing` must be `""`, `subscription` or `metered`; anything else fails with `spend.glm_billing must be subscription or metered (got "...")`.

Billing classification (`BillingFor` in `internal/usage/price.go`):

- `anthropic`: subscription, unless `ANTHROPIC_API_KEY` is set in the gateway's environment, which makes it metered.
- `glm`: subscription, unless `glm_billing = "metered"`.
- `deepseek` and any unknown provider: metered.

The spend alert is controlled only by `alert` and `CONDUIT_SPEND_NOTIFY`. `CONDUIT_NOTIFY=0` and `CONDUIT_DESKTOP_NOTIFY=0` do not silence it.

### `[[spend.prices]]`

Each entry uses the same fields as [`[[jev.catalog]]`](#jevcatalog); only `provider`, `model` and the four `price_*` fields matter here.

- For a model in the default catalog, `Load` fills each rate you leave at `0` from the default catalog, so you can override a single rate.
- For a model not in the default catalog, a rate you leave out stays `0`. An entry whose `price_in` and `price_out` are both `0` is ignored.
- Precedence in the spend price table, lowest to highest: `DefaultCatalog()`, then `[[jev.catalog]]`, then `[[spend.prices]]`.
- A dated model ID such as `claude-sonnet-5-20260101` matches its undated entry. An unknown model of a known provider is priced at that provider's most expensive entry (by output price) and flagged as estimated. An unknown provider costs nothing.

Example (placeholder values):

```toml
[[spend.prices]]
provider = "deepseek"
model = "deepseek-v4-flash"
price_out = 1.10   # other rates keep the built-in values
```

## Settings with no config key

These are read from the environment only. See [Environment variables](environment.md).

| Setting | Variable | Default |
|---|---|---|
| Z.ai key | `ZAI_API_KEY` (or the name in `[glm] api_key_env`) | required |
| DeepSeek key | `DEEPSEEK_API_KEY` (or `[deepseek] api_key_env`) | unset: tier disabled |
| TypeSafe key | `TYPESAFE_API_KEY` (or `[jev] api_key_env`) | unset: Jev disabled |
| Anthropic API key presence (billing only) | `ANTHROPIC_API_KEY` | unset: subscription |
| Local marker token | `CONDUIT_LOCAL_TOKEN` | `conduit-local` |
| Local-token provider | `CONDUIT_LOCAL_PROVIDER` | `glm` |
| Failover notices | `CONDUIT_NOTIFY`, `CONDUIT_DESKTOP_NOTIFY`, `CONDUIT_CHAT_NOTICE` | on |

## Sources

- `internal/config/config.go`: `Config` and sub-structs, `Candidate`, `DefaultCatalog`, `DefaultRestrictedPatterns`, `inheritTiers`, `Default`, `DefaultPath`, `Load`, `DefaultStatePath`, `ExpandHome`, `loadDotEnvFile`, `applyEnv`, `FailoverModelDeepSeek`, `mapModel`
- `config.example.toml`
- `cmd/gateway/main.go`: `main`, `newLogger`
- `internal/route/router.go`: `New`, `orDefault`, `priceTable`, `appendJSONL`
- `internal/route/cost.go`: `CostPolicy`, `ParseCostPolicy`, `costInstruction`, `withPrices`, `shiftTier`
- `internal/usage/price.go`: `BillingFor`, `NewPrices`, `Prices.Price`
- `internal/usage/spend.go`: `alertIfDue`
- `internal/usage/exhausted.go`: `PlanExhausted`, `exhaustedPercent`
- `internal/usage/sources.go`: `QuotaClient.Claude`, `runQuotaAXI`
- `internal/classify/classify.go`: `ProactiveQuota`
- `internal/breaker/breaker.go`: `New`, `Open`, `Snapshot` (`cost_policy`)
- `internal/capture` (`New`)
- `internal/proxy/proxy.go`: Anthropic retry loop, headerless-429 gate, `failoverProvider`, `serveDeepSeek`
- `scripts/lib.sh`, `scripts/conduit-run`, `contrib/macos/com.pedro.conduit.plist`
