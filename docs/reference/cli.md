# `conduitctl` CLI reference

`conduitctl` is the control client for a running conduit gateway. It is built from `./cmd/conduit` and installed by `./setup.sh` as `~/.local/bin/conduitctl` (the gateway binary itself is installed as `~/.local/bin/conduit`). It holds no credentials and reads no config file: every subcommand except `decisions` is a loopback HTTP call to the gateway's `/_gateway/*` endpoints, and `decisions` reads the local decision log directly. This page lists every subcommand and flag, the endpoint each one calls, its output format, its error messages and its exit codes.

Some messages in the code contain the Unicode em dash (U+2014). This page shows that character as `{U+2014}`.

## Synopsis

```
conduitctl route
conduitctl route auto
conduitctl route jev [quality|balanced|budget]
conduitctl route pin <provider> [model]
conduitctl status [-json]
conduitctl decisions [-n N]
conduitctl spend [-days N] [-json]
conduitctl spend line
conduitctl ui
conduitctl help | -h | --help
```

## Global behavior

- **Gateway URL.** `CONDUIT_GATEWAY_URL`, or `http://127.0.0.1:8787` when unset. Trailing slashes are removed.
- **HTTP timeout.** 10 seconds per request.
- **Response size limits.** `GET` replies are read up to 4 MiB; `POST` replies up to 1 MiB.
- **Flags.** Each subcommand parses its own flags with Go's `flag` package: `-flag value`, `-flag=value` and `--flag` all work, and flags must come before positional arguments. Every subcommand also accepts `-config <path>`, which is ignored.
- **Help.** `help`, `-h` or `--help` as the first argument, or `-h`/`-help` after a subcommand, prints the usage text to stdout and exits 0.
- **No `Origin` header.** `POST` requests send `Content-Type: application/json` and no `Origin`, so they pass the gateway's CSRF guard.

## Exit codes

| Code | Constant | Meaning |
|---|---|---|
| 0 | `exitOK` | Success, including `help` and `decisions` with no log file. |
| 1 | `exitError` | Runtime failure: gateway unreachable, non-200 reply, unexpected payload, file read error, browser opener failure. |
| 2 | `exitUsage` | Usage error: no arguments, unknown command, bad flag, wrong positional arguments, invalid flag value, invalid provider or policy. |

## Environment variables

| Variable | Used by | Effect |
|---|---|---|
| `CONDUIT_GATEWAY_URL` | all subcommands except `decisions` | Gateway base URL. Default `http://127.0.0.1:8787`. |
| `CONDUIT_DECISIONS_PATH` | `decisions` | Decision log path. Overrides the default below. |
| `HOME` | `decisions` | Default log path is `$HOME/.local/state/conduit/decisions.jsonl`. `XDG_STATE_HOME` is deliberately not consulted, because the gateway's default `decisions_path` does not consult it either. |

## Common error messages

These are printed to stderr, prefixed with `conduitctl: `.

| Message | Cause | Exit |
|---|---|---|
| `gateway not reachable at <url> {U+2014} is it running? (./status.sh)` | Dial failure: connection refused, no route, DNS error, connect timeout. | 1 |
| `gateway <url>: <error>` | Any other transport error (for example a read timeout). | 1 |
| `<path>: HTTP <status>: <message>` | Non-200 reply. When the body is `{"error":"..."}`, `<message>` is the unwrapped error string; otherwise it is the trimmed body. | 1 |
| `gateway <path>: unexpected payload: <error>` | 200 reply that is not the expected JSON. | 1 |
| `unknown command "<cmd>"` | First argument is not a known subcommand. Usage text follows. | 2 |
| `flag provided but not defined: -<flag>` | Unknown flag (printed by Go's `flag` package, without the `conduitctl: ` prefix). Usage text follows on stdout. | 2 |

## `conduitctl route`

Shows the routing mode, pin, Jev state and the last request.

**Calls:** `GET /_gateway/route`, then `GET /_gateway/status`.

**Output:**

```
mode: <mode>  forced: <provider>[/<model>]|none  jev: on|off[ (policy <policy>)]
routing: <status.routing>
last request: <provider> [<upstream_model>] [at <time>]|none yet
```

`(policy ...)` appears only when Jev is enabled.

```
$ conduitctl route
mode: jev  forced: none  jev: on (policy balanced)
routing: anthropic
last request: anthropic claude-haiku-4-5 at 2026-12-16T11:39:58Z
```

## `conduitctl route auto`

Returns to automatic routing.

**Calls:** `POST /_gateway/route` with `{"clear":true}`.

```
$ conduitctl route auto
mode: auto  forced: none
```

## `conduitctl route jev [policy]`

Switches to `jev` mode, optionally setting the cost policy.

**Calls:** `POST /_gateway/route` with `{"mode":"jev"}`, or `{"mode":"jev","cost_policy":"<policy>"}` when a policy is given. Without a policy the gateway keeps the stored one.

`policy` must be `quality`, `balanced` or `budget`; it is checked before any request is sent.

**Output:** `mode: jev  policy: <policy>`.

```
$ conduitctl route jev balanced
mode: jev  policy: balanced
```

**Errors:**

| Message | Exit |
|---|---|
| `jev policy must be quality\|balanced\|budget (got "<value>")` | 2 |
| `/_gateway/route: HTTP 400: jev disabled (no TYPESAFE_API_KEY)` followed by a second line `TYPESAFE_API_KEY goes in ~/.config/conduit/.env, then re-run ./setup.sh` | 1 |

The second hint line is printed only for a 400 whose message contains `TYPESAFE_API_KEY`.

## `conduitctl route pin <provider> [model]`

Pins every request to one provider, optionally with a model.

**Calls:** `POST /_gateway/route` with `{"provider":"<provider>"}` or `{"provider":"<provider>","model":"<model>"}`.

`provider` must be `anthropic`, `glm` or `deepseek`; it is checked before any request is sent.

**Output:** `mode: pinned  forced: <provider>[/<model>]`.

```
$ conduitctl route pin glm glm-5.3
mode: pinned  forced: glm/glm-5.3
```

**Errors:**

| Message | Exit |
|---|---|
| `route pin takes a provider and an optional model` (usage text follows) | 2 |
| `provider must be anthropic\|glm\|deepseek (got "<value>")` | 2 |
| `/_gateway/route: HTTP 400: deepseek tier disabled (no DEEPSEEK_API_KEY)` | 1 |

Any other `route` argument fails with `unknown route argument "<args>"` and the usage text, exit 2.

## `conduitctl status [-json]`

Shows mode, routing, breaker entries and counters.

**Calls:** `GET /_gateway/status`.

**Flags:**

| Flag | Default | Description |
|---|---|---|
| `-json` | false | Print the raw payload, re-indented with two spaces. If it is not valid JSON, the raw text is printed. |

**Output (default):**

```
mode: <mode>[ (<cost_policy>)]  routing: <routing>  forced: <provider>[/<model>]|none
breaker: <entries>|(none)
counts: anthropic=N glm=N deepseek=N failovers=N transient=N jev=N fail_open=N
```

The cost policy is shown only in `jev` mode. `<entries>` is a comma-separated list sorted by key, each `<key> <STATE>[ until <countdown>]`, where `<countdown>` is a Go duration rounded to the second, or `expired`.

```
$ conduitctl status
mode: jev (balanced)  routing: anthropic  forced: none
breaker: (none)
counts: anthropic=1 glm=0 deepseek=0 failovers=0 transient=0 jev=1 fail_open=0
```

**Errors:** `status takes no arguments` (usage text follows), exit 2.

## `conduitctl decisions [-n N]`

Prints the tail of the Jev decision log. This subcommand does not contact the gateway.

**Reads:** `CONDUIT_DECISIONS_PATH`, or `$HOME/.local/state/conduit/decisions.jsonl`. The rotated `decisions.jsonl.1` is not read. Lines up to 1 MiB are supported.

**Flags:**

| Flag | Default | Description |
|---|---|---|
| `-n` | 20 | Number of most recent non-blank lines to show, oldest first. Must be at least 1. |

**Output:** one line per decision:

```
<local time> <requested_model>→<provider>/<model> step=<step> lease=<lease> src=<source>[ tier=<tier>[(<evidence>)]][ cost=<cost_policy>][ conf=<0.00>][ margin=<0.00>][ pick=<pick>][ policy=<policy>][ in=$<0.0000> base=$<0.0000>] <latency>ms[ reason=<reason>]
```

- The time is local, formatted `2006-01-02 15:04:05`.
- The chosen model is `?` when the decision has neither provider nor model (fail-open).
- Optional parts appear only when the field is non-empty or non-zero.

When at least one shown decision has both `est_input_usd` and `baseline_input_usd` greater than 0, a summary line follows. It totals only those decisions:

```
input cost est (list price, <n> calls): jev $<est> vs requested-model baseline $<base> (<+/-pct>%)
```

```
$ conduitctl decisions -n 1
2026-12-16 12:39:58 claude-sonnet-5→anthropic/claude-haiku-4-5 step=user_turn lease=one_call src=tier tier=light(2) cost=balanced in=$0.0000 base=$0.0001 6ms reason=jev: no model answer
input cost est (list price, 1 calls): jev $0.0000 vs requested-model baseline $0.0001 (-50%)
```

**Other messages:**

| Message | Stream | Exit |
|---|---|---|
| `jev has not produced a decision yet (<path>)` | stdout | 0 (file does not exist) |
| `no decisions in <path> yet` | stdout | 0 (file has no non-blank lines) |
| `skipped <n> unparseable line(s)` | stderr, prefixed | 0 (torn or invalid lines are skipped) |
| `-n must be at least 1` | stderr, prefixed | 2 |
| `decisions takes no arguments` (usage text follows) | stderr, prefixed | 2 |
| `<os error>` | stderr, prefixed | 1 (open or scan error other than not-exist) |

## `conduitctl spend [-days N] [-json]`

Shows paid spend today, per provider, DeepSeek credit, Claude plan windows, the serving provider and a per-day table.

**Calls:** `GET /_gateway/spend?days=<N>`. `recent` is not passed, so the gateway uses its default (40).

**Flags:**

| Flag | Default | Description |
|---|---|---|
| `-days` | 7 | Days of history. Must be positive. The gateway clamps it to 366. |
| `-json` | false | Print the raw payload, re-indented. If it is not valid JSON, the raw text is printed. |

> **Note:** the CLI default is 7 days; the endpoint's own default (when `days` is absent) is 14.

**Output (default):**

```
today (<day>): paid $<0.00>  requests <n>  tokens <human>
  by provider: <provider> <n> req[ (<n> failover)] $<0.00>[ subscription] | ...
deepseek credit: $<0.00>                 (or: deepseek credit: unavailable (<error>))
claude plan: <label> <pct>% left[ (resets <in>)] | ...[ | extra usage $<spent>/$<limit>]
serving now: <provider> <upstream_model>

day            req      tokens    paid $   failov
<YYYY-MM-DD>   <n>    <tokens>    <0.00>      <n>
```

- Each optional line appears only when its data is present. `claude plan:` shows `no windows readable` when no window has a percentage, or `unavailable (<error>)` when only `claude_error` is set.
- `<human>` tokens: `1.2B`, `3.4M`, `56k` (from 10,000 up), else the plain number.
- `(resets <in>)` is `<d>d<h>h` for 24 hours or more, `<h>h<m>m` otherwise, or `now`.
- `(ledger read is partial: showing the newest records only)` is appended when the payload has `truncated: true`.

```
$ conduitctl spend
today (2026-12-16): paid $0.00  requests 2  tokens 30
  by provider: anthropic 1 req $0.00 subscription | glm 1 req $0.00 subscription
deepseek credit: unavailable (deepseek balance: HTTP 401)
serving now: glm glm-5.3

day            req      tokens    paid $   failov
2026-12-16       2          30      0.00        0
```

**Errors:**

| Message | Exit |
|---|---|
| `-days must be positive` | 2 |
| `spend takes no positional arguments` (usage text follows) | 2 |

## `conduitctl spend line`

Prints a one-line spend summary for run reports. `line` must be the first argument after `spend`; only `-config` is accepted after it.

**Calls:** `GET /_gateway/spend?days=7`.

**Output:**

```
AI spend: today $<paid> paid (<n> req[, <n> DeepSeek]) | 7d $<paid>[ | DeepSeek credit $<usd>][ | Claude plan <pct>% week left][ | <pct>% session left][ | extra usage $<spent>/$<limit>][ | serving <provider>]
```

- `7d` sums `paid_usd` over the returned days (the last 7 local days, including today).
- The week and session figures come from the Claude windows with `id` `seven_day` and `five_hour`.

```
$ conduitctl spend line
AI spend: today $0.00 paid (2 req) | 7d $0.00 | serving glm
```

**Errors:** `spend line takes no arguments` (usage text follows), exit 2.

## `conduitctl ui`

Opens the control page in a browser.

**Calls:** `GET /_gateway/health` first, then opens `<gateway URL>/_gateway/ui` with `open` (macOS) or `xdg-open` (Linux), bounded to 5 seconds. The opener's output is discarded.

**Output:** `opened <url>`.

**Errors:**

| Message | Exit |
|---|---|
| `ui takes no arguments` (usage text follows) | 2 |
| `no browser opener for <goos>; open <url> manually (open <url> manually)` | 1 (unsupported OS) |
| `<opener error> (open <url> manually)` | 1 |

## Endpoint map

| Subcommand | Endpoint |
|---|---|
| `route` | `GET /_gateway/route`, `GET /_gateway/status` |
| `route auto`, `route jev`, `route pin` | `POST /_gateway/route` |
| `status` | `GET /_gateway/status` |
| `decisions` | none (reads `decisions.jsonl`) |
| `spend` | `GET /_gateway/spend?days=N` |
| `spend line` | `GET /_gateway/spend?days=7` |
| `ui` | `GET /_gateway/health`, then the browser loads `/_gateway/ui` |

For request and response details, see [HTTP API reference](http-api.md).

## Sources

- `cmd/conduit/main.go`: `usageText`, `exitOK`, `exitError`, `exitUsage`, `run`, `newFlagSet`, `parseFlags`
- `cmd/conduit/client.go`: `defaultGatewayURL`, `newClient`, `unreachable`, `transportError`, `apiError`, `getRaw`, `get`, `post`, `gatewayError`, `routeState`, `routeInfo`, `statusInfo`
- `cmd/conduit/route.go`: `providers`, `costPolicies`, `runRoute`, `jevHint`, `routePin`, `routePost`, `reportPostError`, `routeShow`, `lastRequest`, `printRouteState`
- `cmd/conduit/status.go`: `runStatus`, `breakerLine`, `countdown`
- `cmd/conduit/decisions.go`: `decision`, `decisionsPath`, `runDecisions`, `formatCostSummary`, `formatDecision`
- `cmd/conduit/spend.go`: `spendInfo`, `runSpend`, `spendPath`, `printSpend`, `runSpendLine`, `findWindow`, `humanIn`, `humanTokens`
- `cmd/conduit/ui.go`: `defaultOpenURL`, `runUI`, `openCommand`
- `internal/proxy/spend.go`: `handleSpend` (endpoint default and clamping)
- Output examples captured from a locally built `conduitctl` against a gateway running with placeholder keys and a stub upstream.
