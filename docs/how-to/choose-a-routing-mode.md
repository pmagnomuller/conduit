# Choose a routing mode

conduit has three routing modes. This guide helps you pick one and switch to
it. The mode persists in `~/.local/state/conduit/state.json`, so it survives
restarts.

## Pick a mode

| You want... | Mode | Notes |
|---|---|---|
| To stay on your Claude plan and fail over only when it is really exhausted | `auto` (default) | Anthropic first. On a real plan limit the breaker opens and requests go to the failover tier until the window resets. |
| Every request to go to one provider (and optionally one model), no matter what | `pinned` | The breaker is ignored and failover is off. Pinning `anthropic` means quota errors reach Claude Code unchanged. |
| A model picked per call based on the task | `jev` | Needs `TYPESAFE_API_KEY`. Falls back to `auto` routing for any call Jev cannot answer. Sends prompt excerpts to `api.typesafe.ai`. |

If you are unsure, stay in `auto`.

## Switch with the CLI

```bash
conduitctl route auto                    # automatic, breaker-driven
conduitctl route pin glm glm-5.3         # pinned to a provider and model
conduitctl route jev                     # jev, keeping the current cost policy
conduitctl route jev balanced            # jev with a cost policy
conduitctl route                         # show the current mode
```

## Switch from inside Claude Code

Prefix a shell command with `!` in the Claude Code prompt:

```bash
!curl -s -X POST localhost:8787/_gateway/route -d '{"mode":"auto"}'
!curl -s -X POST localhost:8787/_gateway/route -d '{"mode":"jev","cost_policy":"quality"}'
!curl -s -X POST localhost:8787/_gateway/route -d '{"provider":"glm","model":"glm-5.3"}'
```

## Switch in the control page

Run `conduitctl ui` and use the **Auto / Pinned / Jev** switch at the top of
the Control tab. The Jev button is disabled when no TypeSafe key is set.

## Check the result

```bash
conduitctl route
```

```text
mode: jev  forced: none  jev: on (policy balanced)
routing: anthropic
last request: anthropic claude-opus-5-5 at 2026-12-16T11:18:58Z
```

## Related

- [Pin a provider or model](pin-a-provider.md)
- [Use Jev mode and pick a cost policy](use-jev-mode.md)
- [Routing and failover explained](../explanation/routing-and-failover.md)
