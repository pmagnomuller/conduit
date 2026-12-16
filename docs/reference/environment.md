# Environment variables reference

This page lists every environment variable that conduit reads: the gateway binary (`cmd/gateway`, through `internal/config`, `internal/notify` and `internal/usage`), the control client `conduitctl` (`cmd/conduit`), and the shell scripts (`setup.sh`, `start.sh`, `stop.sh`, `status.sh`, `uninstall.sh`, `scripts/lib.sh`, `scripts/conduit-run`, `scripts/install-launchagent.sh`). For each variable you get who reads it, its default and its effect. The gateway also loads `~/.config/conduit/.env` (more precisely, the `.env` next to the config file) into its own environment at startup without overriding variables that are already set; see [How the `.env` file is loaded](#how-the-env-file-is-loaded). For the `config.toml` keys these variables override, see [Configuration reference](configuration.md).

## How the `.env` file is loaded

`config.Load` calls `loadDotEnvFile(<config dir>/.env)` after reading `config.toml` and before applying environment overrides. `<config dir>` is the directory of the resolved config path, so with the default path the file is `~/.config/conduit/.env`.

The loader (`loadDotEnvFile` in `internal/config/config.go`):

- Ignores a missing or unreadable file.
- Reads one `KEY=VALUE` per line. It trims surrounding whitespace, skips empty lines and lines that start with `#`, and skips lines without `=` or with an empty key.
- Does not override a variable that is already set to a non-empty value in the process environment. A variable exported as an empty string counts as unset, so the file fills it.
- Trims whitespace around the value, then strips any leading and trailing `"` and `'` characters. It does not process escapes, variable references, inline `#` comments or an `export ` prefix (a line `export FOO=bar` sets a variable literally named `export FOO`).
- Sets values with `os.Setenv`, so every later `os.Getenv` in the gateway process sees them.

Consequences:

- A value you export in the shell, the LaunchAgent or the service manager always wins over `.env`.
- Every runtime variable in the gateway section below can live in `.env`, because they are all read after `Load` runs. The exceptions are `CLAUDE_GLM_GATEWAY_CONFIG` and `XDG_CONFIG_HOME`: they choose the config path, and so the `.env` location, before the file is read. Setting them in `.env` has no effect.
- `scripts/lib.sh` writes `.env` values single-quoted (`shell_quote`), so the shell scripts can `source` the file. The Go loader strips those quotes. A value that itself contains a single quote is written as `'\''` for the shell, which the Go loader does not decode (unverified in practice; derived from reading both functions).

The shell scripts read the same file separately: `ensure_env` in `scripts/lib.sh` runs `set -a && source "$ENV_FILE" && set +a`, so in `setup.sh` every `.env` line is exported into the script's environment, and from there into a gateway started with `nohup` on non-macOS hosts.

## Gateway (`cmd/gateway`)

### API keys

| Variable | Read by | Default | Effect |
|---|---|---|---|
| `ZAI_API_KEY` | `config.Load` | none (required) | Z.ai key injected on GLM requests. If empty, the gateway refuses to start with an error that starts `ZAI_API_KEY is unset` and points to `<config dir>/.env`. The variable name can be changed with `[glm] api_key_env`. |
| `DEEPSEEK_API_KEY` | `config.Load` | unset | Enables the DeepSeek tier and the DeepSeek balance lookup. Unset: the tier is skipped and `failover_provider = "deepseek"` degrades to GLM. Name configurable with `[deepseek] api_key_env`. |
| `TYPESAFE_API_KEY` | `config.Load` | unset | Enables Jev routing mode. Unset: `{"mode":"jev"}` is refused with 400. Name configurable with `[jev] api_key_env`. |
| `ANTHROPIC_API_KEY` | `config.Load` | unset | Not used to authenticate (the inbound credential is forwarded unchanged). Its presence makes the spend ledger record Anthropic traffic as `metered` instead of `subscription`. |

### Config overrides

These are applied by `applyEnv` after `config.toml` and `.env`. Each one is applied only when the variable is non-empty.

| Variable | Default | Overrides | Effect and parsing |
|---|---|---|---|
| `CLAUDE_GLM_GATEWAY_CONFIG` | unset | config path | Path to `config.toml` when `-config` is not passed. `~/` is expanded. Ignored when `-config` is given, which is the case for the LaunchAgent, `scripts/conduit-run` and `start_nohup`. |
| `CLAUDE_GLM_GATEWAY_LISTEN` | unset | `listen` | Listen address. Still subject to the loopback check. |
| `CLAUDE_GLM_GATEWAY_ANTHROPIC_BASE_URL` | unset | `[anthropic] base_url` | Anthropic upstream URL. |
| `CLAUDE_GLM_GATEWAY_MAX_TRANSIENT_RETRIES` | unset | `[anthropic] max_transient_retries` | Integer. A value that fails `strconv.Atoi` is ignored silently. Negative is clamped to 0. |
| `CLAUDE_GLM_GATEWAY_GLM_BASE_URL` | unset | `[glm] base_url` | Z.ai upstream URL. |
| `CLAUDE_GLM_GATEWAY_GLM_DEFAULT_MODEL` | unset | `[glm] default_model` | GLM fallback model. |
| `CONDUIT_FAILOVER_MODEL` | unset | `[deepseek] failover_model` | DeepSeek model for every quota failover. |
| `CLAUDE_GLM_GATEWAY_FALLBACK_OPEN_SECONDS` | unset | `[breaker] fallback_open_seconds` | Integer; invalid values are ignored. `0` or less is reset to 300. |
| `CLAUDE_GLM_GATEWAY_PROACTIVE_THRESHOLD` | unset | `[breaker] proactive_threshold` | Integer; invalid values are ignored. |
| `CLAUDE_GLM_GATEWAY_FAILOVER_PROVIDER` | unset | `[breaker] failover_provider` | `glm` or `deepseek`. Any other value fails startup with `breaker.failover_provider must be glm or deepseek`. |
| `CLAUDE_GLM_GATEWAY_TREAT_HEADERLESS_429_AS_QUOTA` | unset | `[breaker] treat_headerless_429_as_quota` | `1` or `true` (case-insensitive) sets it to true; any other non-empty value sets it to false, so you can also turn the TOML setting off. |
| `CLAUDE_GLM_GATEWAY_LOG_LEVEL` | unset | `[log] level` | `debug`, `info`, `warn`/`warning`, `error`; anything else means `info`. |
| `CLAUDE_GLM_GATEWAY_CAPTURE_PATH` | unset | `[log] capture_path` | Upstream-error JSONL path. `~/` is expanded. |
| `CLAUDE_GLM_GATEWAY_STATE_PATH` | unset | `[paths] state_path` | Breaker state file. `~/` is expanded. |
| `CONDUIT_JEV_TIMEOUT_MS` | unset | `[jev] timeout_ms` | Integer milliseconds; invalid values are ignored. `0` or less is reset to 4000. |

No other `config.toml` key has an environment override. The header of `config.example.toml` says "Every key can be overridden by an environment variable"; that is not the case.

### Routing, notices and spend

| Variable | Read by | Default | Effect |
|---|---|---|---|
| `CONDUIT_LOCAL_TOKEN` | `config.Load` | `conduit-local` | Marker credential. Inbound requests whose credential equals this value bypass Anthropic and go to `CONDUIT_LOCAL_PROVIDER`. Used for token-less clients such as OpenCode. |
| `CONDUIT_LOCAL_PROVIDER` | `config.Load` | `glm` | Provider for local-token traffic: `glm`, `deepseek` or `anthropic`. Any other value fails startup with `CONDUIT_LOCAL_PROVIDER must be glm, deepseek, or anthropic (got "...")`. |
| `CONDUIT_SPEND_NOTIFY` | `config.Load` | unset | `0` or `false` (case-insensitive) turns off the paid-spend alert, overriding `[spend] alert`. It cannot turn the alert on. |
| `CONDUIT_NOTIFY` | `notify.SetEnabledFromEnv` | unset | `0` disables both failover notices: the desktop toast and the in-chat notice. Does not affect the spend alert. |
| `CONDUIT_DESKTOP_NOTIFY` | `notify.SetEnabledFromEnv` | unset | `0` disables the failover desktop toast only. |
| `CONDUIT_CHAT_NOTICE` | `notify.SetEnabledFromEnv` | unset | `0` disables the one-shot in-chat failover notice only. |
| `CONDUIT_ROUTE_PATH` | `notify.RouteFile` | unset | Path of the route file (`route.json`) that records the current provider for status lines and tools. |

The `CONDUIT_NOTIFY` family is checked for the exact string `0`; `false` does not work there, unlike `CONDUIT_SPEND_NOTIFY`.

### System variables

| Variable | Read by | Default | Effect |
|---|---|---|---|
| `XDG_CONFIG_HOME` | `config.DefaultPath` | unset | When `-config` and `CLAUDE_GLM_GATEWAY_CONFIG` are both absent, the config path is `$XDG_CONFIG_HOME/conduit/config.toml`. |
| `XDG_STATE_HOME` | `config.DefaultStatePath`, `notify.RouteFile` | unset | Default directory for `state.json` (when `[paths] state_path` is empty) and `route.json`: `$XDG_STATE_HOME/conduit/`. It does not move `usage.jsonl`, `decisions.jsonl` or `upstream-errors.jsonl`, which default to fixed `~/.local/state/conduit/` paths. |
| `HOME` | `os.UserHomeDir` (in `ExpandHome`, `notify.RouteFile`) | system | Base for every `~/` path. |
| `PATH` | `exec.LookPath` and `exec.Command` | system | Locates `quota-axi` (Claude plan windows, `[spend] claude_quota`), and `osascript` (macOS) or `notify-send` (Linux) for desktop notifications. Under launchd, `PATH` is the LaunchAgent's environment, which the plist does not set (unverified: which `PATH` launchd provides, and so whether `quota-axi` is found). |

## `conduitctl` (`cmd/conduit`)

`conduitctl` reads no config file and no `.env`. It accepts `-config` and ignores it.

| Variable | Read by | Default | Effect |
|---|---|---|---|
| `CONDUIT_GATEWAY_URL` | `newClient` (`client.go`) | `http://127.0.0.1:8787` | Base URL for every subcommand that calls the gateway (`route`, `status`, `spend`, `ui`). A trailing `/` is trimmed. |
| `CONDUIT_DECISIONS_PATH` | `decisionsPath` (`decisions.go`) | `$HOME/.local/state/conduit/decisions.jsonl` | Decision log read by `conduitctl decisions`. Set it when you change `[jev] decisions_path`: `conduitctl` does not read the gateway's config and does not consult `XDG_STATE_HOME`. |
| `HOME` | `decisionsPath` | system | Base of the default decision log path. |
| `PATH` | `conduitctl ui` | system | Locates `open` (macOS) or `xdg-open` (Linux) to open the control page. |

## Setup and service scripts

`setup.sh`, `start.sh`, `stop.sh`, `status.sh` and `uninstall.sh` each source `scripts/lib.sh`, so the variables in the first table apply to all of them.

### `scripts/lib.sh`

| Variable | Read by | Default | Effect |
|---|---|---|---|
| `ROOT` | `lib.sh` (top level) | Directory of the calling script; else the repo root derived from `lib.sh` | Repo root used to build binaries and find `config.example.toml`, `.env`, `.env.example` and the plist template. The top-level scripts set it themselves. |
| `CONFIG_DIR` | `lib.sh` | `$HOME/.config/conduit` | Directory for `config.toml` and the default `.env`. Affects where setup writes them and the `-config` path used by `start_nohup`. The LaunchAgent plist and `scripts/conduit-run` hard-code `~/.config/conduit/config.toml`, so on macOS the gateway ignores a changed `CONFIG_DIR`. |
| `STATE_DIR` | `lib.sh` | `$HOME/.local/state/conduit` | Directory for `gateway.log` and, on non-macOS hosts, `gateway.pid`. Does not change where the gateway writes its own state files. |
| `ENV_FILE` | `lib.sh` | `$CONFIG_DIR/.env` | File where setup stores and reads keys. The gateway always reads the `.env` next to its config file, not `ENV_FILE`. |
| `CONDUIT_LOCAL_TOKEN` | `lib.sh` (as `LOCAL_TOKEN`) | `conduit-local` | Token written into the OpenCode provider entry by `patch_opencode_settings`. It is read from the shell environment when `lib.sh` is sourced, before `.env` is sourced, so a value only in `.env` is not used here. Keep it equal to the gateway's `CONDUIT_LOCAL_TOKEN`. |
| `CONDUIT_OTHER_GATEWAY_LABEL` | `install_macos_service` | unset | launchd label of another gateway to stop (`launchctl bootout`) before installing, because only one process can bind port 8787. |
| `CONDUIT_SKIP_JEV_PROMPT` | `ensure_jev_env` | unset | `1` skips the optional TypeSafe key prompt. A line `CONDUIT_SKIP_JEV_PROMPT=1` in `ENV_FILE` (quoted or not) also skips it; setup writes that line when you decline the prompt. |
| `ZAI_API_KEY` | `ensure_env` | unset | If set (in the environment, `ENV_FILE`, or the repo's `.env`), setup saves it to `ENV_FILE` when the file has no non-empty `ZAI_API_KEY` line. If still empty, setup prompts on a TTY, or fails on a non-TTY. |
| `TYPESAFE_API_KEY` | `ensure_jev_env` | unset | If set in the environment or present in `ENV_FILE`, the prompt is skipped. A key entered at the prompt is saved to `ENV_FILE`. |
| `XDG_CONFIG_HOME` | `lib.sh` (`OPENCODE_CONFIG`) | `$HOME/.config` | Location of `opencode/opencode.json` for the OpenCode wiring and unwiring. |
| `HOME` | `lib.sh` | system | Base for `~/.local/bin`, `~/.claude/settings.json`, `~/Library/LaunchAgents` and the defaults above. |

Values fixed in `lib.sh` with no environment override: `GATEWAY_URL` (`http://127.0.0.1:8787`), `LABEL` (`com.pedro.conduit`), `BIN` (`~/.local/bin/conduit`) and `CTL_BIN` (`~/.local/bin/conduitctl`).

### `setup.sh`

| Variable | Default | Effect |
|---|---|---|
| `CONDUIT_WIRE_OPENCODE` | `0` | `1` also adds an `anthropic` provider entry to OpenCode's config pointing at the gateway with the local token. |

All `scripts/lib.sh` variables apply as well.

### `scripts/conduit-run` and `scripts/install-launchagent.sh`

| Script | Variable | Effect |
|---|---|---|
| `scripts/conduit-run` | `HOME` | Execs `$HOME/.local/bin/conduit -config $HOME/.config/conduit/config.toml`. No other variables. |
| `scripts/install-launchagent.sh` | none | Deprecated wrapper that execs `setup.sh`. |

### Written by setup, read by Claude Code

`patch_claude_settings` sets `env.ANTHROPIC_BASE_URL` to `http://127.0.0.1:8787` in `~/.claude/settings.json` (keeping a `.json.bak` backup), and `uninstall.sh` removes it if it still has that value. Claude Code, not conduit, reads this variable.

## Sources

- `internal/config/config.go`: `DefaultPath`, `Load`, `LoadForTest`, `DefaultStatePath`, `ExpandHome`, `loadDotEnvFile`, `applyEnv`
- `internal/notify/notify.go`: `RouteFile`, `SetEnabledFromEnv`
- `internal/usage/price.go`: `BillingFor`
- `internal/usage/sources.go`: `runQuotaAXI`
- `internal/usage/spend.go`: `alertIfDue`, `DesktopNotify`
- `cmd/gateway/main.go`: `main`, `newLogger`
- `cmd/conduit/main.go`: `usageText`, `newFlagSet`
- `cmd/conduit/client.go`: `newClient`
- `cmd/conduit/decisions.go`: `decisionsPath`
- `cmd/conduit/ui.go`: `openCommand`, `runUI`
- `scripts/lib.sh`: top-level variables, `shell_quote`, `upsert_env`, `ensure_env`, `ensure_jev_env`, `patch_claude_settings`, `patch_opencode_settings`, `unpatch_opencode_settings`, `unpatch_claude_settings`, `install_macos_service`, `start_nohup`, `wait_healthy`, `status_service`, `uninstall_service`
- `setup.sh`, `start.sh`, `stop.sh`, `status.sh`, `uninstall.sh`
- `scripts/conduit-run`, `scripts/install-launchagent.sh`
- `contrib/macos/com.pedro.conduit.plist`
- `.env.example`, `config.example.toml`, `README.md` (Environment table)
