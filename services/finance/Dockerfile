# Multi-stage Dockerfile for Finance Service
# Build from repository ROOT: docker build -t finance-service -f services/finance/Dockerfile .
# Stage 1: Build
FROM golang:1.27-alpine AS builder

WORKDIR /app

# Install dependencies
RUN apk add --no-cache git ca-certificates tzdata

# Copy gen module first (needed for replace directive)
COPY gen/ ./gen/

# Copy pkg module (needed for the pkg/costcalc replace directive in services/finance/go.mod).
# Without this, `go mod download` fails: open /app/pkg/costcalc/go.mod: no such file or directory.
COPY pkg/ ./pkg/

# Copy shared module (preemptive — future replace directive: services/shared => ../shared).
# Adding now keeps the Dockerfile consistent with IAM and avoids CI breakage when
# Finance starts importing from services/shared.
COPY services/shared/ ./services/shared/

# Copy finance service
COPY services/finance/ ./services/finance/

WORKDIR /app/services/finance

# Download dependencies
RUN go mod download

# Build arguments
ARG VERSION=dev
ARG BUILD_TIME

# Build binary with optimizations
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w -X main.Version=${VERSION} -X main.BuildTime=${BUILD_TIME}" \
    -o /bin/finance-service \
    ./cmd/server

# Build worker binary
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w -X main.Version=${VERSION} -X main.BuildTime=${BUILD_TIME}" \
    -o /bin/finance-worker \
    ./cmd/worker

# Build seeder binary
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o /bin/finance-seed \
    ./seeds/main.go

# Build backfill-mb-validate binary (one-shot: drives VALIDATE workflow on seeded DRAFT heads)
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o /bin/backfill-mb-validate \
    ./cmd/backfill-mb-validate/main.go

# Build backfill-mb-spin-fg binary (one-shot: dry-run/apply FG link of legacy MB spins, P6)
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o /bin/backfill-mb-spin-fg \
    ./cmd/backfill-mb-spin-fg

# Build sync-mb-active binary (one-shot: plan/report/apply sinkron MB aktif dari file Finance)
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o /bin/sync-mb-active \
    ./cmd/sync-mb-active

# Build legacy-fill-mb binary (one-shot: plan/apply/revert isi MB dari proposal legacy Oracle)
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o /bin/legacy-fill-mb \
    ./cmd/legacy-fill-mb

# Build mb-comparison-fill binary (one-shot: plan/apply/revert nilai aktual MB dari Excel Finance)
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o /bin/mb-comparison-fill \
    ./cmd/mb-comparison-fill

# Build mb-relink-shades binary (one-shot: bulk relink MB_SP_CODE spin pointers, run via kubectl exec)
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o /bin/mb-relink-shades \
    ./cmd/mb-relink-shades

# Build pp-facts-rebuild binary (one-shot: re-aggregates PP_PACK_* facts from staging, P007)
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o /bin/pp-facts-rebuild \
    ./cmd/pp-facts-rebuild/main.go

# Build import-tqm-sample-master binary (one-shot: Oracle -> tqm_sample_*, run via kubectl exec, Q011)
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o /bin/import-tqm-sample-master \
    ./cmd/import-tqm-sample-master

# Install golang-migrate (for running migrations via K8s Job)
RUN go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@v4.18.1 \
    && cp $(go env GOPATH)/bin/migrate /bin/migrate

# Stage 2: Runtime
FROM alpine:3.24

WORKDIR /app

# Install ca-certificates for HTTPS and tzdata for timezone
# apk upgrade pulls security fixes published after the base tag (Trivy: openssl, busybox, zlib).
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates tzdata

# Create non-root user with specific UID/GID
RUN addgroup -g 1000 appgroup && \
    adduser -u 1000 -G appgroup -s /bin/sh -D appuser

# Copy binaries from builder
COPY --from=builder /bin/finance-service /app/finance-service
COPY --from=builder /bin/finance-worker /app/finance-worker
COPY --from=builder /bin/finance-seed /app/finance-seed
COPY --from=builder /bin/backfill-mb-validate /app/backfill-mb-validate
COPY --from=builder /bin/backfill-mb-spin-fg /app/backfill-mb-spin-fg
COPY --from=builder /bin/sync-mb-active /app/sync-mb-active
COPY --from=builder /bin/legacy-fill-mb /app/legacy-fill-mb
COPY --from=builder /bin/mb-comparison-fill /app/mb-comparison-fill
COPY --from=builder /bin/mb-relink-shades /app/mb-relink-shades
COPY --from=builder /bin/pp-facts-rebuild /app/pp-facts-rebuild
COPY --from=builder /bin/import-tqm-sample-master /app/import-tqm-sample-master
COPY --from=builder /bin/migrate /app/migrate

# Copy config (can be overridden by ConfigMap in Kubernetes)
COPY services/finance/config.yaml /app/config.yaml

# Copy migration files (for running migrations via K8s Job)
COPY services/finance/migrations/postgres/ /app/migrations/

# Set ownership
RUN chown -R appuser:appgroup /app

# Switch to non-root user
USER appuser

# Expose ports
# 50051 - gRPC
# 8080 - HTTP Gateway
EXPOSE 50051 8080

# Health check using HTTP endpoint
HEALTHCHECK --interval=30s --timeout=10s --start-period=5s --retries=3 \
    CMD wget -q --spider http://localhost:8080/healthz || exit 1

# Labels for metadata
LABEL maintainer="mutugading" \
    service="finance-service" \
    description="Finance microservice for UOM management"

ENTRYPOINT ["/app/finance-service"]

