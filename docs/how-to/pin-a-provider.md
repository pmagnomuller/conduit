# Pin a provider or model

Pinning sends every request to one provider, optionally with one model,
regardless of the breaker. Use it to try a provider on purpose, to keep a
session on GLM while you save Claude quota, or to see raw Anthropic errors.

## Pin

```bash
conduitctl route pin glm                 # GLM, model from [glm] model_map
conduitctl route pin glm glm-5.3-flash   # GLM, this exact model
conduitctl route pin deepseek deepseek-v4-pro
conduitctl route pin anthropic           # Anthropic only, failover suppressed
```

The CLI checks the provider name before sending anything: it must be
`anthropic`, `glm` or `deepseek`. Pinning `deepseek` fails with
`deepseek tier disabled (no DEEPSEEK_API_KEY)` when that key is not set.

Without a model, conduit uses the provider's normal mapping: on GLM and
DeepSeek the requested Claude model id is rewritten through `model_map` and
`default_model`.

On Anthropic the requested model is always sent unchanged. A model given with
`pin anthropic <model>` is saved and shown as `forced_model`, but the
Anthropic path does not apply it (only the GLM and DeepSeek paths read
`forced_model`). To change the Claude model, change it in Claude Code.

The same with curl:

```bash
curl -s -X POST localhost:8787/_gateway/route -d '{"provider":"glm","model":"glm-5.3-flash"}'
```

## What changes while pinned

- Every request goes to the pinned provider. The breaker is not consulted.
- Failover is suppressed. A pinned Anthropic session sees quota 429s as they
  are; a pinned GLM session sees GLM errors as they are.
- The pin is saved as `forced_provider` / `forced_model` in `state.json` and
  survives restarts.

## Unpin

```bash
conduitctl route auto
```

or `curl -s -X POST localhost:8787/_gateway/route -d '{"clear":true}'`.

## Re-enter pinned mode later

`{"mode":"pinned"}` re-activates the last pin. It returns 400
`pinned mode needs provider` when nothing was pinned before.

## Related

- [Choose a routing mode](choose-a-routing-mode.md)
- [HTTP API: `/_gateway/route`](../reference/http-api.md)
