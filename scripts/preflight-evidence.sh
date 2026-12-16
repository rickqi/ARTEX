#!/usr/bin/env bash
# Evidence-pipeline preflight for one ARTEX task.
# Usage: scripts/preflight-evidence.sh <task_id>
# Read-only. Prints PASS/WARN/FAIL and exits 1 on FAIL.
set -u

TASK="${1:-}"
if [ -z "$TASK" ]; then
  echo "usage: $0 <task_id>" >&2
  exit 2
fi

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PG="artex-postgres-1"
PANEL="artex-artex-1"
EGRESS="artex-egress-${TASK}"
WORKER="artex-worker-${TASK}"
CA="${ROOT}/data/traffic/_ca/mitmproxy-ca-cert.pem"
IDX="${ROOT}/data/traffic/_index/index.sqlite"

fail=0
pass() { printf 'PASS  %s\n' "$*"; }
warn() { printf 'WARN  %s\n' "$*"; }
bad()  { printf 'FAIL  %s\n' "$*"; fail=1; }

q() { docker exec "$PG" psql -U artex -d artex -At -F '|' -c "$1" 2>/dev/null; }

echo "== task =="
row="$(q "select status||'|'||coalesce(paused::text,'')||'|'||coalesce(exploration_id::text,'') from tasks where id=${TASK}")"
if [ -z "$row" ]; then
  bad "task ${TASK} not found"
  exit 1
fi
echo "task ${TASK}: ${row}"
pass "task exists"

echo "== approved task scope =="
scope="$(q "select string_agg(kind||':'||coalesce(domain,coalesce(net::text,coalesce(value,''))), ',' order by id) from task_scope where task_id=${TASK} and approved_by_operator=true and coalesce(expanded,false)=false")"
echo "${scope:-<empty>}"
if [ -z "$scope" ]; then
  bad "no operator-approved, unexpanded scope rows"
else
  pass "operator-approved scope present"
fi

echo "== frozen company egress =="
frozen="$(q "select count(*) from task_scope_egress where task_id=${TASK}")"
echo "rows=${frozen:-0}"
[ "${frozen:-0}" -gt 0 ] && warn "company egress is frozen for this task; confirm it is intended"

echo "== egress container =="
if docker inspect "$EGRESS" >/dev/null 2>&1; then
  envs="$(docker inspect "$EGRESS" --format '{{range .Config.Env}}{{println .}}{{end}}')"
  doms="$(printf '%s\n' "$envs" | sed -n 's/^ARTEX_SCOPE_DOMAINS=//p')"
  cidrs="$(printf '%s\n' "$envs" | sed -n 's/^ARTEX_SCOPE_CIDRS=//p')"
  echo "domains=${doms:-<empty>}"
  echo "cidrs=${cidrs:-<empty>}"
  case ",${doms},${cidrs}," in
    *example.com*|*test-cignacmb.com*) warn "egress still contains example.com/test-cignacmb.com; stale or over-scope" ;;
    *) pass "egress allowlist looks scoped" ;;
  esac
else
  warn "egress container ${EGRESS} does not exist yet (task not started?)"
fi

echo "== recording proxy / CA =="
if nc -z 127.0.0.1 8788 2>/dev/null; then pass "recording proxy 127.0.0.1:8788 reachable"; else bad "recording proxy 127.0.0.1:8788 not reachable"; fi
if [ -s "$CA" ]; then pass "MITM CA present: $CA"; else bad "MITM CA missing: $CA"; fi
if docker exec "$PANEL" sh -c "strings /app/artex | grep -q SandboxProxyHop" 2>/dev/null; then
  pass "panel binary contains upstream WebFetch recording-proxy hop"
else
  warn "panel binary does not look like it contains SandboxProxyHop (WebFetch may still be blocked)"
fi

echo "== capture / binding settings =="
cap="$(q "select value from settings where key='traffic_capture'")"
bind="$(q "select value from settings where key='agent_traffic_binding'")"
echo "traffic_capture=${cap:-<unset>} agent_traffic_binding=${bind:-<unset>}"
[ "${cap:-}" = "true" ] && pass "traffic capture on" || warn "traffic capture is not true"
[ "${bind:-}" = "true" ] && pass "agent traffic binding on" || warn "agent traffic binding is not true"

echo "== finding-evidence visibility =="
vis="$(q "select string_agg(a.key, ',' order by a.key) from agent_skill_visibility v join agents a on a.id=v.agent_id where v.skill_name='finding-evidence' and v.enabled")"
echo "agents=${vis:-<none>}"
case ",${vis:-}," in
  *worker*|*reporter*) pass "finding-evidence visible to worker/reporter" ;;
  *) warn "finding-evidence is not visible to worker/reporter" ;;
esac

echo "== traffic store =="
if [ -f "$IDX" ]; then
  n="$(python3 - "$IDX" <<'PY'
import sqlite3,sys
c=sqlite3.connect(sys.argv[1])
print(c.execute("select count(*) from exchanges").fetchone()[0])
PY
)"
  echo "exchanges=${n}"
  [ "${n:-0}" -gt 0 ] && pass "traffic store has exchanges" || warn "traffic store is empty; findings will not be bindable"
else
  warn "traffic index not found: $IDX"
fi

echo "== notes =="
warn "worker Bash curl goes through the per-task egress proxy and is NOT recorded in the traffic store; use WebFetch / HTTP custom tool for bindable evidence, or bind after an explicit capture path exists"
warn "if the task is running, check the live worker: docker exec ${WORKER} env | grep -i proxy"
exit "$fail"
