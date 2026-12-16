# Use Jev mode and pick a cost policy

In Jev mode conduit asks Jev (TypeSafe System One) which provider and model
should serve each call. The cost policy decides how much list price weighs
against capability. This guide turns Jev mode on, picks a policy, and shows how
to check that it does what you expect.

> **Data leaves your machine.** For every non-leased call, conduit sends
> `api.typesafe.ai` a bounded summary of the request: the last user message
> (clipped), tool names, short tool-result excerpts and similar metadata. The
> system prompt and tool schemas are never sent. Make sure that is acceptable
> for the code you work on before you turn Jev mode on.

## Before you begin

- `TYPESAFE_API_KEY` must be set in `~/.config/conduit/.env`. `./setup.sh`
  asks for it once; if you skipped, add the line yourself, remove any
  `CONDUIT_SKIP_JEV_PROMPT=1` line, and restart conduit (`./start.sh`).
- Check: `conduitctl route` shows `jev: on`.

## Turn Jev mode on

```bash
conduitctl route jev            # keep the current cost policy (default quality)
conduitctl route jev balanced   # set the policy at the same time
```

Without a key the gateway answers 400 `jev disabled (no TYPESAFE_API_KEY)` and
the CLI tells you where the key goes.

## Pick a cost policy

| Policy | Jev is told | Classified tier | Choose it when |
|---|---|---|---|
| `quality` (default) | Use the strongest model that will do the work well. Prices are not shown. | As classified | Wrong answers cost you more than tokens do. |
| `balanced` | Each candidate's list price; pick the cheapest model that will still do the work well. | As classified | You want savings on routine work without giving up hard-task quality. |
| `budget` | Each candidate's list price; pick the cheapest model that can plausibly do the step. | One lower: heavy to standard, standard to light. A call with a thinking budget never drops below standard. | Cost matters most and you accept some quality loss. |

Change only the policy, keeping the mode:

```bash
curl -s -X POST localhost:8787/_gateway/route -d '{"cost_policy":"budget"}'
```

Or use the **Quality / Balanced / Budget** switch in the Jev card of the
control page (`conduitctl ui`).

The policy is saved in `state.json`. It takes effect on the very next call:
a model choice reused from an earlier call (a lease) is dropped when the
policy changes.

## Know what limits the choice

The policy chooses among the candidates that are offered. It never adds any.

- **`plan_first = true` (default)** offers only Claude models while Claude has
  capacity. With the built-in catalog, the standard tier then holds only
  `claude-sonnet-5` and the light tier only `claude-haiku-4-5`, so:
  - `balanced` mostly matters on heavy calls (Fable vs Opus 5.5 vs Opus 5).
  - `budget` works mostly by moving calls down a tier.
- **`plan_first = false`** in `[jev]` offers GLM and DeepSeek models too, so
  `balanced` and `budget` can pick a cheaper provider.
- **Sensitive turns** (messages mentioning `.env`, SSH keys, `*.pem`,
  `*.tfvars`, kubeconfig and similar) drop GLM and DeepSeek from the
  candidates.
- **An open breaker** drops the Claude model that is out of quota.

## Check what it does

```bash
conduitctl decisions -n 20
```

Each line shows the requested and chosen model, the step, the lease, the
source, the tier, the policy (`cost=`), Jev's confidence, the estimated input
cost against the requested model, and the latency:

```text
2026-12-16 12:31:02 claude-opus-5-5→anthropic/claude-sonnet-5 step=user_turn lease=one_call src=jev tier=standard(2) cost=balanced conf=0.90 in=$0.0001 base=$0.0001 12ms
```

What healthy output looks like:

- `src=lease` on most tool continuations and `src=jev` on new user turns.
- `src=fail_open` now and then is fine. A stream of them means Jev is
  unreachable and you are getting plain `auto` routing.
- `src=sticky` or `src=low_confidence` means conduit kept the thread on its
  current model to avoid a cold-cache rebuild.

Responses also carry an `X-Conduit-Decision` header with the same source.

## Turn it off

```bash
conduitctl route auto
```

The cost policy is kept for the next time you switch to Jev.

## Related

- [Jev routing explained](../explanation/jev-routing.md)
- [Configuration: `[jev]`](../reference/configuration.md)
- [Logs and files: `decisions.jsonl`](../reference/logs-and-files.md)
