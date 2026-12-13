# Evidence preflight (before a pentest task starts)

Task 13 timed out with 6 of 7 goals open because 13 of 14 findings had **no bound traffic_ref**. The task had done 99 intents and 1018 Bash calls, but the recording path was not usable. Run this check before starting a task that is expected to close goals from HTTP findings.

## Script

```bash
cd /root/ARTEX
./scripts/preflight-evidence.sh <task_id>
```

Read-only. It checks:

| Check | Why |
|---|---|
| task exists, status | avoid inspecting a deleted/typo id |
| operator-approved, unexpanded `task_scope` | empty means worker egress has no grant |
| `task_scope_egress` frozen rows | company grants can widen scope unexpectedly |
| `artex-egress-<id>` env | allowlist must match the approved scope; catch stale `example.com`/`test-cignacmb.com` |
| recording proxy `127.0.0.1:8788` + MITM CA | without them WebFetch/capture cannot work |
| panel binary contains `allowProxyHop` | WebFetch fix (`a209047`) must be deployed |
| `traffic_capture` and `agent_traffic_binding` | capture and report-time binding switches |
| `finding-evidence` visibility | worker/reporter must see the skill |
| traffic index exchange count | zero means findings cannot be bound |
| worker curl note | worker curl goes through the egress allowlist proxy, not the recording MITM |

## Manual checks the script cannot do

1. **Target reachability from the task sandbox**, not from the WSL host:

   ```bash
   docker exec artex-worker-<id> sh -c '
     curl -skI --max-time 10 https://<host>/ | head -5'
   ```

   A CONNECT 403 from `artex-egress-<id>` is an egress/target problem, not a finding.

2. **HSTS/browser behavior**: browser MCP is currently unavailable (`stdio MCP "browser" has no administrator runtime profile`). Do not claim browser HSTS state without a browser test.

3. **Bindable evidence path**: prefer WebFetch or the HTTP custom tool configured for the recording proxy. If only Bash curl is used, the response may not appear in `traffic_search`, so `prove_goal` will refuse the finding.

## Task-design rules

- 2–3 hosts per task, not 7; see templates A/B/C.
- Retry cap: 3 consecutive CONNECT 403 / 0 bytes / timeout → record blocked and stop.
- Provide test accounts/tickets before starting; otherwise mark auth/IDOR goals blocked immediately.
- Operator replies must include external curl output or a recovery confirmation; `Continue.` does not unblock.
- For Low config-only findings with no traffic, record the missing evidence explicitly; do not invent traffic IDs. Use the operator-confirmed fallback written into the task templates: the operator confirms the finding's conclusion in the task chat, the planner records an `operator_input` fact quoting that message, then proves the goal with that fact (not with a fake traffic_ref).
