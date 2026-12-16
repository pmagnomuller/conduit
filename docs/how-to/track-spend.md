# Track what your AI traffic costs

conduit records the token usage of every successful reply and prices the
traffic that is billed per token. This guide shows where to read it and how
to get an alert when you start paying.

## See today at a glance

```bash
conduitctl spend line
```

```text
AI spend: today $0.00 paid (0 req) | 7d $0.00 | DeepSeek credit $1080.00 | serving anthropic
```

Use this line in run reports and status updates. Any value above `$0.00`
paid means some traffic was billed per token today.

## See the breakdown

```bash
conduitctl spend               # paid today, per provider, credit, plan windows, per day
conduitctl spend -days 30      # a longer window
conduitctl spend -days 30 -json   # the raw /_gateway/spend payload
```

Or open the **Spend** tab in the control page (`conduitctl ui`). It refreshes
every 10 seconds and shows paid spend today, DeepSeek requests and remaining
credit, Claude extra usage, the Claude plan windows with reset countdowns,
requests per hour by provider, a per-day table and the latest requests. While
anything has been paid today, the browser tab title starts with the amount.

## Know what counts as paid

| Traffic | Billing | Priced? |
|---|---|---|
| Claude Code on your Claude subscription (OAuth) | `subscription` | Tokens recorded, `usd` 0 |
| GLM on a Z.ai coding plan | `subscription` | Tokens recorded, `usd` 0 |
| GLM with `[spend] glm_billing = "metered"` | `metered` | Yes |
| DeepSeek | `metered` | Yes |
| Anthropic when `ANTHROPIC_API_KEY` is set | `metered` | Yes |

Prices are list USD per million tokens (input, output, cache read, cache
write). A model missing from the price table is priced at its provider's most
expensive known rate and marked `"estimated": true`. Override prices per model
with `[[spend.prices]]` in `config.toml`.

## Get an alert

By default conduit posts a desktop notification when today's paid spend first
goes above $0, and again each time it grows by `alert_step_usd` ($0.50). It
fires once per amount per day, also across restarts.

To change the step, set `alert_step_usd` under `[spend]`. To turn alerts off,
set `alert = false` under `[spend]` or `CONDUIT_SPEND_NOTIFY=0`.

## Where the data lives

Every priced reply is one line in `~/.local/state/conduit/usage.jsonl` (mode
`0600`, rotates at 32 MiB). A line holds models, token counts, cost, the
billing kind, whether it was a failover and the provider's message id. It
never holds the prompt, the reply or a credential. See
[Logs and files](../reference/logs-and-files.md) for the field list.

## Where the extra numbers come from

- **DeepSeek credit:** `GET https://api.deepseek.com/user/balance`, only when
  `DEEPSEEK_API_KEY` is set, cached for 2 minutes.
- **Claude plan windows and extra usage:** `quota-axi --provider claude --json --max-age 2m`,
  only when `quota-axi` is on `PATH`.

If either is missing, its section is left out.

## Related

- [HTTP API: `/_gateway/spend`](../reference/http-api.md)
- [Configuration: `[spend]`](../reference/configuration.md)
