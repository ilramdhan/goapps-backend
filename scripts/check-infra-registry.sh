#!/usr/bin/env bash
# Every services/<dir> with migrations must be registered in goapps-infra services/registry.yaml
# (source_dir: services/<dir>), otherwise the production release workflow never migrates it.
# Registered-but-not-deployed (deployed: false, e.g. payroll) is fine.
# Usage: scripts/check-infra-registry.sh [registry.yaml]   (default: fetched from goapps-infra main)
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
reg="${1:-}"
if [ -z "$reg" ]; then
  reg="$(mktemp)"; trap 'rm -f "$reg"' EXIT
  curl -fsSL --retry 3 https://raw.githubusercontent.com/mutugading/goapps-infra/main/services/registry.yaml -o "$reg"
fi
grep -q '^services:' "$reg" || { echo "FAIL: $reg is not a registry.yaml"; exit 2; }
rc=0
for d in services/*/migrations; do
  [ -d "$d" ] || continue
  svc="${d%/migrations}"
  if ! grep -Eq "^[[:space:]]+source_dir:[[:space:]]*${svc}[[:space:]]*(#.*)?$" "$reg"; then
    echo "::error::$svc has migrations but no entry with 'source_dir: $svc' in goapps-infra services/registry.yaml. Add it there (registry entry + PreSync hook, see goapps-infra docs/runbooks/release-production.md 'Adding a new service') before this merges."
    rc=1
  fi
done
[ "$rc" = 0 ] && echo "registry-check: all services with migrations are registered"
exit $rc
