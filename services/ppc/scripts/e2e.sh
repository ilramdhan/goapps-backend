#!/usr/bin/env bash
# PPC E2E runner — used by CI (.github/workflows/ppc-service.yml) and locally.
# Throwaway postgres → migrate → seed → start server → wait /healthz → go test → teardown.
# Auth: PPC validates IAM-issued JWTs locally (HS256, JWT_ACCESS_SECRET), so the tests
# mint their own tokens with the same secret — no IAM needed. Oracle/finance are left
# unconfigured/unreachable; the server degrades and the suite avoids those features.
# Usage (from services/ppc): ./scripts/e2e.sh   or   make test-e2e-ci
# Env: E2E_PG_PORT (default: Docker-assigned), E2E_GRPC_PORT (50963), E2E_HTTP_PORT (18982),
# E2E_PG_IMAGE, E2E_SERVER_LOG. Needs: docker, go, migrate (golang-migrate, postgres tag).
set -euo pipefail
cd "$(dirname "$0")/.."

GRPC_PORT=${E2E_GRPC_PORT:-50963}
HTTP_PORT=${E2E_HTTP_PORT:-18982}
PG_IMAGE=${E2E_PG_IMAGE:-postgres:18-alpine}
NAME=ppc-e2e-$$
LOG=${E2E_SERVER_LOG:-/tmp/${NAME}-server.log}
SERVER_PID=""
JWT_SECRET=e2e-access-secret

cleanup() {
  [ -n "$SERVER_PID" ] && kill "$SERVER_PID" 2>/dev/null && wait "$SERVER_PID" 2>/dev/null || true
  docker rm -f "${NAME}-pg" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker run -d --name "${NAME}-pg" -p "127.0.0.1:${E2E_PG_PORT:-}:5432" \
  -e POSTGRES_DB=ppc_db -e POSTGRES_USER=ppc -e POSTGRES_PASSWORD=ppc123 "$PG_IMAGE" >/dev/null
# Host port defaults to a Docker-assigned free port (no clash with other stacks).
PG_PORT=$(docker port "${NAME}-pg" 5432/tcp | head -1 | sed 's/.*://')
DB_URL="postgres://ppc:ppc123@127.0.0.1:${PG_PORT}/ppc_db?sslmode=disable"

for i in $(seq 1 60); do
  docker exec "${NAME}-pg" pg_isready -U ppc -d ppc_db -h 127.0.0.1 >/dev/null 2>&1 && break
  [ "$i" = 60 ] && { docker logs "${NAME}-pg"; exit 1; }
  sleep 1
done

# FINANCE_GRPC_PORT=1 / no ORACLE_USER => finance + Oracle degraded (never contacted successfully).
export APP_ENV=development TRACING_ENABLED=false LOG_LEVEL=info \
  PPC_DATABASE_HOST=127.0.0.1 PPC_DATABASE_PORT=$PG_PORT PPC_DATABASE_USER=ppc \
  PPC_DATABASE_PASSWORD=ppc123 PPC_DATABASE_NAME=ppc_db \
  SERVER_GRPC_PORT=$GRPC_PORT SERVER_HTTP_PORT=$HTTP_PORT \
  FINANCE_GRPC_HOST=localhost FINANCE_GRPC_PORT=1 IAM_GRPC_HOST=localhost IAM_GRPC_PORT=1 \
  JWT_ACCESS_SECRET=$JWT_SECRET
unset ORACLE_HOST ORACLE_USER ORACLE_PASSWORD PPC_JWT_SERVICE_SECRET

migrate -path migrations/postgres -database "$DB_URL" up
go run ./seeds

go build -o bin/ppc-e2e ./cmd/server
./bin/ppc-e2e >"$LOG" 2>&1 &
SERVER_PID=$!
for i in $(seq 1 60); do
  curl -fsS "http://localhost:${HTTP_PORT}/healthz" >/dev/null 2>&1 && break
  if [ "$i" = 60 ] || ! kill -0 "$SERVER_PID" 2>/dev/null; then cat "$LOG"; exit 1; fi
  sleep 1
done

E2E_TEST=true PPC_GRPC_ADDR="localhost:${GRPC_PORT}" E2E_JWT_SECRET=$JWT_SECRET \
  go test -count=1 -shuffle=on -v ./tests/e2e/... || { echo "--- server log: $LOG"; tail -50 "$LOG"; exit 1; }
