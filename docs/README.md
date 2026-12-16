# conduit documentation

conduit is a local HTTP gateway that sits between a coding agent (Claude Code
or OpenCode) and the Anthropic Messages API. It keeps you on your Claude plan
while the plan has capacity, switches to GLM (Z.ai) or DeepSeek when the plan
quota is really exhausted, and switches back on its own. An optional third
mode, Jev, picks a provider and model per call.

The [project README](../README.md) is the operator's quick guide and
[ARCHITECTURE.md](../ARCHITECTURE.md) is the map of the code. The pages below
go deeper, organised by what you are trying to do.

## Start here

| If you want to... | Read |
|---|---|
| Install conduit and see your first request go through it | [Tutorial: getting started](tutorials/getting-started.md) |
| Get a specific job done | [How-to guides](#how-to-guides) |
| Look up an exact key, field, endpoint or flag | [Reference](#reference) |
| Understand why it behaves the way it does | [Explanation](#explanation) |
| Fix something that is not working | [Troubleshooting](troubleshooting.md) |
| See what is planned next | [Roadmap](ROADMAP.md) |

## How-to guides

- [Choose a routing mode](how-to/choose-a-routing-mode.md) - auto, pinned or jev, and how to switch.
- [Pin a provider or model](how-to/pin-a-provider.md)
- [Use Jev mode and pick a cost policy](how-to/use-jev-mode.md) - quality, balanced, budget.
- [Test failover without spending quota](how-to/test-failover-locally.md) - a private gateway against local stubs.
- [Track what your AI traffic costs](how-to/track-spend.md)
- [Connect OpenCode](how-to/connect-opencode.md)

## Reference

- [Configuration (`config.toml`)](reference/configuration.md) - every key, default and override.
- [Environment variables](reference/environment.md)
- [HTTP API](reference/http-api.md) - `/_gateway/*` endpoints and the proxied path.
- [CLI (`conduitctl`)](reference/cli.md)
- [Logs and files on disk](reference/logs-and-files.md) - `state.json`, `decisions.jsonl`, `usage.jsonl`, the request log.

## Explanation

- [Routing and failover](explanation/routing-and-failover.md) - modes, the circuit breaker, the failover chain.
- [Jev routing](explanation/jev-routing.md) - the dossier, the complexity classifier, cost policies, leases, switch cost.
- [Findings on Anthropic quota signals](../FINDINGS.md) - why only some 429s count as quota.

## Conventions in these docs

- Commands assume the default listen address `127.0.0.1:8787` and the default
  paths `~/.config/conduit/` (config and keys) and `~/.local/state/conduit/`
  (state and logs).
- `conduitctl` is the CLI that `./setup.sh` installs into `~/.local/bin`.
- Keys and tokens are always shown as placeholders. conduit never needs them
  in a command line.
