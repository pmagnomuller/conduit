# Test failover without spending quota

This guide runs a second, private conduit against local stub servers so you
can watch the circuit breaker open and traffic move to GLM without touching
your Claude plan, your real keys or your running gateway. The stubs play
Anthropic (always answering a plan-quota 429) and GLM and DeepSeek (always
answering 200).

Everything lives in a throwaway directory. Nothing leaves `127.0.0.1`.

## Before you begin

- A built gateway binary. From the repository root: `go build -o /tmp/conduit-test/gateway ./cmd/gateway`
  and `go build -o /tmp/conduit-test/conduitctl ./cmd/conduit`.
- Python 3 for the stub.
- Free ports 8797 and 8801-8803. Your real gateway on 8787 is not touched.

## Step 1: Create the stub

Save as `/tmp/conduit-test/stub.py`:

```python
# Fake Anthropic (429 with plan-quota headers) and fake GLM/DeepSeek (200).
import json, sys, time
from http.server import BaseHTTPRequestHandler, HTTPServer
role, port = sys.argv[1], int(sys.argv[2])
class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get('content-length', 0))) or b'{}')
        if role == 'anthropic':
            data = json.dumps({'type': 'error', 'error': {'type': 'rate_limit_error', 'message': 'plan limit reached'}}).encode()
            self.send_response(429)
            self.send_header('anthropic-ratelimit-unified-status', 'rejected')
            self.send_header('anthropic-ratelimit-unified-reset', str(int(time.time()) + 120))
        else:
            data = json.dumps({'id': 'msg_stub', 'type': 'message', 'role': 'assistant', 'model': body.get('model'),
                               'content': [{'type': 'text', 'text': 'hello from ' + role}], 'stop_reason': 'end_turn',
                               'usage': {'input_tokens': 5, 'output_tokens': 3}}).encode()
            self.send_response(200)
        self.send_header('content-type', 'application/json'); self.send_header('content-length', str(len(data)))
        self.end_headers(); self.wfile.write(data)
HTTPServer(('127.0.0.1', port), H).serve_forever()
```

The `anthropic-ratelimit-unified-*` headers are what make the 429 count as a
plan limit. Remove them and conduit treats the 429 as a transient throttle and
does not fail over. That is the behaviour described in
[FINDINGS.md](../../FINDINGS.md).

## Step 2: Write a private config

Create `/tmp/conduit-test/conduit/config.toml`:

```toml
listen = "127.0.0.1:8797"
[anthropic]
base_url = "http://127.0.0.1:8801"
[glm]
base_url = "http://127.0.0.1:8802"
[deepseek]
base_url = "http://127.0.0.1:8803"
[paths]
state_path = "/tmp/conduit-test/state/state.json"
[log]
capture_path = "/tmp/conduit-test/state/upstream-errors.jsonl"
[spend]
usage_path = "/tmp/conduit-test/state/usage.jsonl"
claude_quota = false
alert = false
[jev]
decisions_path = "/tmp/conduit-test/state/decisions.jsonl"
```

and `/tmp/conduit-test/conduit/.env` with placeholder keys (the stubs ignore
them, but the gateway refuses to start without a Z.ai key):

```text
ZAI_API_KEY=placeholder
DEEPSEEK_API_KEY=placeholder
```

The `.env` next to the config is the one the gateway loads, so your real keys
in `~/.config/conduit/.env` are not read.

## Step 3: Start the stubs and the gateway

```bash
cd /tmp/conduit-test
python3 stub.py anthropic 8801 & python3 stub.py glm 8802 & python3 stub.py deepseek 8803 &
env -i PATH="$PATH" HOME=/tmp/conduit-test CONDUIT_NOTIFY=0 ./gateway -config /tmp/conduit-test/conduit/config.toml &
```

`env -i` starts the gateway with a clean environment so no real key in your
shell leaks into the test. `CONDUIT_NOTIFY=0` keeps desktop toasts quiet.

## Step 4: Send two requests

```bash
for i in 1 2; do
  curl -s -o /dev/null -w "%{http_code} provider=%header{x-conduit-provider}\n" \
    -X POST http://127.0.0.1:8797/v1/messages \
    -H 'content-type: application/json' -H 'x-api-key: placeholder' -H 'anthropic-version: 2023-06-01' \
    -d '{"model":"claude-sonnet-5","max_tokens":20,"messages":[{"role":"user","content":"hi"}]}'
done
```

Expected:

```text
200 provider=glm
200 provider=glm
```

The first request hit the stub Anthropic, got the quota 429, opened the
breaker and was replayed to GLM in the same call. The second went straight to
GLM because the breaker was already open.

## Step 5: Inspect the breaker

```bash
CONDUIT_GATEWAY_URL=http://127.0.0.1:8797 ./conduitctl status
```

```text
mode: auto  routing: glm  forced: none
breaker: anthropic|claude-sonnet-5 OPEN until 1m59s
counts: anthropic=0 glm=2 deepseek=0 failovers=1 transient=0 jev=0 fail_open=0
```

The open window comes from the stub's `anthropic-ratelimit-unified-reset`
header (now + 120 s). When it expires, the next request is a probe to
Anthropic; with this stub it fails again and the breaker re-opens.

The gateway log shows the same story:

```text
{"level":"WARN","msg":"BREAKER OPEN claude-sonnet-5 -> glm (unified_rejected, retry-after=1m59s)"}
{"level":"INFO","msg":"request","model":"claude-sonnet-5","upstream_model":"glm-5.3","provider":"glm","status":200,"failover":true,"mode":"auto"}
```

## Variations

- **GLM down too:** make the GLM stub answer 503 and you will see the request
  move on to DeepSeek.
- **DeepSeek first:** add `failover_provider = "deepseek"` under `[breaker]`.
- **Transient 429:** drop the two `anthropic-ratelimit-unified-*` headers.
  The 429 is passed through and the breaker stays closed.

## Clean up

```bash
kill %1 %2 %3 %4   # or kill the PIDs
rm -rf /tmp/conduit-test
```

## Related

- [Routing and failover explained](../explanation/routing-and-failover.md)
- [Troubleshooting](../troubleshooting.md)
