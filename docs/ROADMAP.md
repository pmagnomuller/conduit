# Roadmap: Cursor-Auto-style routing

Last updated: 2026-12-16. Issue numbers refer to `pmagnomuller/conduit`.

## Goal

One default mode that, for every turn:

1. picks the cheapest model that will still do the work well,
2. never fails because a provider is out of quota or down,
3. keeps employer data on approved vendors (Anthropic, DeepSeek, Zhipu),
4. adds no noticeable latency.

Today conduit has the parts but not the whole. `auto` covers point 2. `jev`
covers point 1, but through TypeSafe, an external service that breaks point 3
and adds 200-800 ms per new turn, which breaks point 4. The cost policy
(PR #23) adds the price dial.

## Where we are

| Piece | State |
|---|---|
| Quota failover (`auto`, breaker, GLM then DeepSeek) | Done, in production |
| Per-call model choice (`jev`) | Done, depends on TypeSafe |
| Cost policy `quality`/`balanced`/`budget` | PR #23, open |
| Local complexity classifier (light/standard/heavy) | Done, used inside `jev` |
| Leases and switch-cost guards | Done, inside `jev` |
| Spend tracking (`conduitctl spend`) | Done |
| Outcome feedback (did the pick work?) | Missing |
| Local router with no external call | Missing |

## Phase 0 - Land what exists

Small, no new design.

- Merge PR #23 (cost policy).
- Commit and merge the `docs/` reference set and this roadmap.
- Remove the temporary catalog override from the live `config.toml` and
  restart onto the new build.
- CI: vet, race tests, gofmt, shellcheck (#6). Fix gofmt drift (#7).
- Close #4 if `conduitctl spend` covers it.

**Done when:** `main` has the cost policy and docs, CI is green on every PR,
the running gateway is on `main`.

## Phase 1 - Correctness and safety

Fix before conduit routes anything automatically for other people.

| Priority | Item | Ref |
|---|---|---|
| P0 | A turn flagged as sensitive (secrets) can reach GLM or DeepSeek via fail-open when `plan_first` is off and the requested model's breaker is OPEN, or via quota failover of a Jev-picked Claude model | new issue |
| P0 | Proactive breaker opens on `anthropic-ratelimit-unified-status` in 2xx responses (false positive) | #13 |
| P1 | Local token with `CONDUIT_LOCAL_PROVIDER=deepseek` and no key falls through to Anthropic | new issue |
| P1 | Config ignores unknown TOML keys | #14 |
| P1 | Retired model ids alias silently to a weaker model | #15 |
| P1 | GLM exhaustion breaker | #1 |
| P1 | Catalog entry with partial prices is billed at $0 output in spend | new issue |
| P2 | `status.routing` shows deepseek when no key is set | new issue |
| P2 | DeepSeek notice says "GLM failed" when GLM was skipped | new issue |
| P2 | `upstream-errors.jsonl` never rotates; `gateway.log` truncated on non-launchd start | new issue |
| P2 | Scripts hard-code `127.0.0.1:8787` | new issue |
| P2 | Model-less requests forwarded upstream | #11 |
| P2 | LaunchAgent bootstrap races bootout | #12 |

**Done when:** every P0 and P1 has a regression test, and a secrets turn is
proven (by test) never to leave Anthropic in any mode.

## Phase 2 - Local router (`smart` mode)

The core of the Cursor Auto copy. A new mode that chooses the model inside
conduit, with no external call.

```
conduitctl route smart [quality|balanced|budget]
```

- **Decision:** classifier tier + cost policy + catalog -> model. Deterministic,
  sub-millisecond, logged to `decisions.jsonl` like a Jev decision.
- **Reuse, do not rewrite:** leases, switch-cost guards, the sensitive-turn
  restriction and tier failover already exist in `internal/route`. Jev's
  fail-open path already does "top model of the tier"; `smart` makes that the
  main path and the cost policy picks inside the tier.
- **Plan-quota aware:** the Claude plan is flat-rate, so its real cost is
  quota, not dollars. Read utilisation from the unified rate-limit headers and
  step down a tier (or to GLM/DeepSeek) before the plan runs out, not after.
- **Health aware:** drop candidates with recent errors or high latency (#2,
  #5). Detect stalls before the first byte and replay (#3).
- **Hard tasks:** evaluate `deepseek-reasoner` for the heavy tier (#10).
- **Catalog-driven:** replace the hard-coded `capabilityOrder` with an order
  read from the catalog, so adding a model needs no code change.
- **Jev stays optional:** `jev` remains a mode for personal repos. Add a guard
  so it cannot be enabled for employer traffic (TypeSafe is not an approved
  vendor).

**Done when:** `smart balanced` serves a full working day with no external
routing call, no failed turns, and a decision log a human can audit.

## Phase 3 - Feedback loop

What makes Cursor's picker good is outcome data. conduit has none yet.

- Record per decision: stop reason, tool-call errors, retries of the same
  turn, latency, tokens and cost.
- `conduitctl decisions report`: success rate and cost per tier, model and
  policy, over a time window.
- Offline replay: rerun the classifier over captured dossiers to test
  keyword and threshold changes before shipping them.
- Validate lease fingerprints against real Claude Code traffic (#9).

**Done when:** a classifier change can be judged by a report, not by feel.

## Phase 4 - Make it the default

- Ship `smart balanced` as the default mode. `auto` (failover only) and
  `pinned` stay as explicit choices.
- Show the why of each decision in the UI and in `X-Conduit-Decision`.
- Refresh the docs and the explainer artifact.

**Done when:** a new install routes per turn by default, and switching back to
plain failover is one command.

## Not planned

- Routing employer data through any non-approved vendor, including TypeSafe.
- Team or multi-user features. conduit stays a single-user loopback gateway.
- Cost dashboards beyond estimates. Spend figures stay labelled as estimates.
