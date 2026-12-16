# Tutorial: getting started with conduit

In this tutorial you install conduit, point Claude Code at it, send a request
through it and read back what happened. It takes about ten minutes. At the end
you will know where conduit runs, where it keeps its keys and logs, and how to
check which provider answered your last request.

## Before you begin

You need:

- macOS or Linux. On macOS conduit runs as a LaunchAgent; elsewhere it runs
  under `nohup`.
- [Go 1.26 or later](https://go.dev/dl/). `./setup.sh` stops if Go is missing.
- Claude Code, signed in with your normal Claude subscription.
- A Z.ai API key (`ZAI_API_KEY`). It is required: GLM is the default failover
  tier.
- Optional: a DeepSeek API key (`DEEPSEEK_API_KEY`) for the last-resort tier,
  and a TypeSafe API key (`TYPESAFE_API_KEY`) if you want Jev mode.

## Step 1: Run setup

From the repository root:

```bash
./setup.sh
```

The script:

1. Builds the gateway into `~/.local/bin/conduit` and the CLI into
   `~/.local/bin/conduitctl`.
2. Copies `config.example.toml` to `~/.config/conduit/config.toml` if that
   file is missing, and creates `~/.config/conduit/.env` with mode `0600`.
3. Asks for your Z.ai key (input hidden) if `ZAI_API_KEY` is not set yet.
4. Asks once for an optional TypeSafe key. Press Enter to skip; setup then
   writes `CONDUIT_SKIP_JEV_PROMPT=1` so it never asks again.
5. Sets `env.ANTHROPIC_BASE_URL` to `http://127.0.0.1:8787` in
   `~/.claude/settings.json`, keeping a backup as `settings.json.bak`.
6. Starts the service (LaunchAgent `com.pedro.conduit` on macOS) and waits for
   `/_gateway/health` to answer.

When it finishes you see:

```text
Gateway running at http://127.0.0.1:8787
Restart Claude Code if this is the first time (open sessions keep the old URL).
Logs: tail -f ~/.local/state/conduit/gateway.log
```

Keep your Claude login as it is. Do not put the Z.ai or DeepSeek key into
Claude Code's own auth: conduit adds those keys itself, and only on the GLM and
DeepSeek paths.

## Step 2: Restart Claude Code

Quit every open Claude Code session and start a new one. Sessions that were
already open keep the old base URL until they restart.

## Step 3: Check that conduit is up

```bash
./status.sh
```

The first line is `health: ok  (http://127.0.0.1:8787)`, followed by the
`conduitctl status` summary:

```text
mode: auto  routing: anthropic  forced: none
breaker: (none)
counts: anthropic=0 glm=0 deepseek=0 failovers=0 transient=0 jev=0 fail_open=0
```

- `mode: auto` is the default: Anthropic first, failover only on a real plan
  limit.
- `breaker: (none)` means no model is currently marked as out of quota.

## Step 4: Send a request through it

Ask Claude Code anything, for example "say hi". Then run:

```bash
conduitctl route
```

```text
mode: auto  forced: none  jev: off
routing: anthropic
last request: anthropic claude-opus-5-5 at 2026-12-16T11:18:58Z
```

`last request` names the provider and the model that actually answered. The
`anthropic` counter in `conduitctl status` has gone up by one.

## Step 5: Read the request log

```bash
tail -n 3 ~/.local/state/conduit/gateway.log
```

Each proxied request writes one JSON line. Look for `"msg":"request"` with
`"provider":"anthropic"` and `"status":200`. When conduit ever fails over, the
same line shows `"provider":"glm"` or `"provider":"deepseek"` with both the
requested model and the `upstream_model` it was rewritten to.

## Step 6: Open the control page

```bash
conduitctl ui
```

This opens `http://127.0.0.1:8787/_gateway/ui`. The **Control** tab shows the
routing mode switch, the breaker state and the live counters. The **Spend**
tab shows tokens and any paid spend.

## What you have now

- A loopback-only gateway on `127.0.0.1:8787` that restarts if it dies and
  starts at login (macOS).
- Keys in `~/.config/conduit/.env`, never in the repository.
- State and logs in `~/.local/state/conduit/`.
- Claude Code routed through conduit, still on your Claude plan.

## Next steps

- [Choose a routing mode](../how-to/choose-a-routing-mode.md)
- [Test failover without spending quota](../how-to/test-failover-locally.md)
- [Routing and failover explained](../explanation/routing-and-failover.md)

To pause conduit run `./stop.sh`, to resume `./start.sh`. To remove it and
un-point Claude Code, run `./uninstall.sh`.
