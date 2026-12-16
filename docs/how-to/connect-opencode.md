# Connect OpenCode

OpenCode speaks the same Anthropic wire protocol as Claude Code, so it can use
conduit too. It has no Claude credential, so conduit routes its traffic
straight to GLM (or another provider you choose) instead of Anthropic.

## Wire it

```bash
CONDUIT_WIRE_OPENCODE=1 ./setup.sh
```

This adds an `anthropic` provider entry to `~/.config/opencode/opencode.json`:

```json
{
  "provider": {
    "anthropic": {
      "options": { "baseURL": "http://127.0.0.1:8787", "apiKey": "conduit-local" },
      "models": { "claude-opus-5": {}, "claude-sonnet-5": {}, "claude-haiku-4-5": {} }
    }
  }
}
```

- The file must already exist; setup skips the wiring otherwise.
- An existing `anthropic` entry is backed up to `opencode.json.bak` first.
- `conduit-local` is a marker, not a secret: it tells conduit "this client has
  no Anthropic credential".

In OpenCode the models appear as `anthropic/claude-opus-5`,
`anthropic/claude-sonnet-5` and `anthropic/claude-haiku-4-5`.

## Choose where its traffic goes

Requests carrying the marker token go to `CONDUIT_LOCAL_PROVIDER`:

| Value | Effect |
|---|---|
| `glm` (default) | Z.ai GLM, model rewritten through `[glm] model_map` |
| `deepseek` | DeepSeek, needs `DEEPSEEK_API_KEY` |
| `anthropic` | Anthropic. The request is forwarded with the client's own credential; conduit does not add a key on this path, so the marker token alone is rejected by Anthropic. |

Set it in `~/.config/conduit/.env` and restart conduit (`./start.sh`).
To use a different marker, set `CONDUIT_LOCAL_TOKEN` before running setup.

A pinned provider still wins over the marker-token rule.

## Unwire

```bash
./uninstall.sh
```

removes the OpenCode entry along with the rest of the installation.

## Related

- [Environment variables](../reference/environment.md)
- [Routing and failover explained](../explanation/routing-and-failover.md)
