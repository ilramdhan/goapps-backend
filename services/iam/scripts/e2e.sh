#!/usr/bin/env bash
# IAM E2E runner — used by CI (.github/workflows/iam-service.yml) and locally.
# Throwaway postgres+redis → migrate → seed → start server → wait /healthz → go test → teardown.
# Usage (from services/iam): ./scripts/e2e.sh   or   make test-e2e-ci
# Env: E2E_PG_PORT / E2E_REDIS_PORT (default: Docker-assigned), E2E_GRPC_PORT (50962),
# E2E_HTTP_PORT (18981), E2E_PG_IMAGE, E2E_REDIS_IMAGE, E2E_SERVER_LOG. Needs: docker, go, migrate (golang-migrate, postgres tag).
set -euo pipefail
cd "$(dirname "$0")/.."

GRPC_PORT=${E2E_GRPC_PORT:-50962}
HTTP_PORT=${E2E_HTTP_PORT:-18981}
PG_IMAGE=${E2E_PG_IMAGE:-postgres:18-alpine}
REDIS_IMAGE=${E2E_REDIS_IMAGE:-redis:7-alpine}
NAME=iam-e2e-$$
LOG=${E2E_SERVER_LOG:-/tmp/${NAME}-server.log}
SERVER_PID=""

cleanup() {
  [ -n "$SERVER_PID" ] && kill "$SERVER_PID" 2>/dev/null && wait "$SERVER_PID" 2>/dev/null || true
  docker rm -f "${NAME}-pg" "${NAME}-redis" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker run -d --name "${NAME}-pg" -p "127.0.0.1:${E2E_PG_PORT:-}:5432" \
  -e POSTGRES_DB=iam_db -e POSTGRES_USER=iam -e POSTGRES_PASSWORD=iam123 "$PG_IMAGE" >/dev/null
docker run -d --name "${NAME}-redis" -p "127.0.0.1:${E2E_REDIS_PORT:-}:6379" "$REDIS_IMAGE" >/dev/null
# Host ports default to Docker-assigned free ports (no clash with other stacks).
PG_PORT=$(docker port "${NAME}-pg" 5432/tcp | head -1 | sed 's/.*://')
REDIS_PORT=$(docker port "${NAME}-redis" 6379/tcp | head -1 | sed 's/.*://')
DB_URL="postgres://iam:iam123@127.0.0.1:${PG_PORT}/iam_db?sslmode=disable"

for i in $(seq 1 60); do
  docker exec "${NAME}-pg" pg_isready -U iam -d iam_db -h 127.0.0.1 >/dev/null 2>&1 && break
  [ "$i" = 60 ] && { docker logs "${NAME}-pg"; exit 1; }
  sleep 1
done

export APP_ENV=development TRACING_ENABLED=false LOG_LEVEL=info \
  DATABASE_HOST=127.0.0.1 DATABASE_PORT=$PG_PORT DATABASE_USER=iam DATABASE_PASSWORD=iam123 DATABASE_NAME=iam_db \
  REDIS_HOST=127.0.0.1 REDIS_PORT=$REDIS_PORT \
  SERVER_GRPC_PORT=$GRPC_PORT SERVER_HTTP_PORT=$HTTP_PORT \
  STORAGE_ENDPOINT=localhost:1 \
  JWT_ACCESS_SECRET=e2e-access-secret JWT_REFRESH_SECRET=e2e-refresh-secret
unset SEED_ADMIN_PASSWORD # development seed => admin/admin123 (tests log in with it)

migrate -path migrations/postgres -database "$DB_URL" up
go run ./seeds

go build -o bin/iam-e2e ./cmd/server
./bin/iam-e2e >"$LOG" 2>&1 &
SERVER_PID=$!
for i in $(seq 1 60); do
  curl -fsS "http://localhost:${HTTP_PORT}/healthz" >/dev/null 2>&1 && break
  if [ "$i" = 60 ] || ! kill -0 "$SERVER_PID" 2>/dev/null; then cat "$LOG"; exit 1; fi
  sleep 1
done

E2E_TEST=true IAM_GRPC_ADDR="localhost:${GRPC_PORT}" go test -count=1 -shuffle=on -v ./tests/e2e/... || { echo "--- server log: $LOG"; tail -50 "$LOG"; exit 1; }
