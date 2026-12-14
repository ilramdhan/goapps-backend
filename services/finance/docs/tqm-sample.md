# TQM Sample: development requests and master data

The TQM Sample module covers colour/sample development requests, the TQM master data that requests use, and the finance customer master (synced from Oracle). It lives in the **finance** service. Roles, menus and permissions are seeded by **IAM**.

Branch: `feat/tqm` in `goapps-shared-proto`, `goapps-backend` and `goapps-frontend`. `goapps-infra` has no changes.

## 1. Important files

### Proto (`goapps-shared-proto`)
| File | What |
|---|---|
| `finance/v1/tqm_sample_master.proto` | Lookup, base colour, colour and supplier CRUD, plus Excel import/export |
| `finance/v1/tqm_sample_request.proto` | Request CRUD, submit/approve/reject/revise/cancel, duplicate, history |
| `finance/v1/customer.proto` | Finance customer master and its Oracle sync |

### Backend (`goapps-backend/services/finance`)
| Path | What |
|---|---|
| `internal/domain/tqmsample/` | Request aggregate, statuses (`status.go`), state machine (`transition.go`), document numbering (`number.go`) |
| `internal/domain/tqmsamplemaster/` | Lookup, colour and base colour entities |
| `internal/application/tqmsample/` | Create, update, validate, transition, duplicate, history, list |
| `internal/application/tqmsamplemaster/` | Master CRUD and Excel import/export |
| `internal/delivery/grpc/tqm_sample_*_handler.go` | gRPC handlers. RPC to permission mapping: `auth_interceptor.go` (covered by `tqm_sample_permission_map_test.go`) |
| `internal/infrastructure/postgres/tqm_sample_*.go` | Repositories and doc counter |
| `internal/infrastructure/iamnotifier/tqm_sample_notifier.go` | Notifies the requester on approve/reject through IAM |
| `internal/infrastructure/oracle/tqm_sample_master_source.go`, `customer_repository.go` | Oracle readers (SELECT only) |
| `cmd/import-tqm-sample-master/` | One-shot importer from Oracle `MGTDAT`. See its [README](../cmd/import-tqm-sample-master/README.md) |
| `cmd/server/main.go` | Wiring (search for `tqm` / `customer`) |

### Migrations
| Service | File | Creates |
|---|---|---|
| finance | `20261212031114_create_tqm_sample_doc_counter` | `tqm_sample_doc_counter` |
| finance | `20261212031115_create_mst_customer` | `mst_customer` |
| finance | `20261212031116_create_tqm_sample_master` | `tqm_sample_lookup`, `_base_color`, `_color`, `_supplier` |
| finance | `20261212031117_create_tqm_sample_request` | Request header, details and history tables |
| iam | `20261214020738_seed_tqm_sample_roles_menus_permissions` | 6 `TQM_SAMPLE_*` roles, the `TQM` menu tree, `finance.tqmsample.*` permissions |
| iam | `20261214020739_seed_finance_customer_permissions` | `finance.master.customer.*` permissions |

### Frontend (`goapps-frontend/src`)
| Path | What |
|---|---|
| `app/(dashboard)/tqm/sample/master/` | Master data page (tabs in `components/tqm/sample/master/`) |
| `app/(dashboard)/tqm/sample/requests/` | Request list, new, detail (components in `components/tqm/sample/request/`) |
| `app/(dashboard)/finance/master/customers/` | Customer master page |
| `app/api/v1/finance/tqm-sample/` | BFF routes (`_handlers.ts`, `requests/_rpc.ts`) |
| `app/api/v1/finance/customers/` | Customer BFF, including `sync/` |
| `hooks/finance/use-tqm-sample-{master,request}.ts` | TanStack Query hooks |
| `types/finance/tqm-sample-{master,request}.ts` | Normalizers |
| `lib/tqm/request-actions.ts` | Decides which action buttons a user sees |

### Workspace root (local only, not in any repo)
- `seed-tqm-test-users.sh` seeds 4 test users into the local v2 `iam_db`.

## 2. Roles and request flow

| Role | Can |
|---|---|
| `TQM_SAMPLE_REQUESTER` | Create, update, submit, cancel, duplicate and revise **own** requests |
| `TQM_SAMPLE_OFFICER` | Requester abilities plus export |
| `TQM_SAMPLE_APPROVER` | Approve or reject submitted requests |
| `TQM_SAMPLE_ADMIN` | Manage master data |
| `TQM_SAMPLE_LAB`, `TQM_SAMPLE_DESPATCH` | Read-only until phase 2 |
| `SUPER_ADMIN` | Every `finance.tqmsample.*` permission, and may approve/reject their own request |

```
DRAFT --submit--> SUBMITTED --approve--> APPROVED
                      |----reject---> REJECTED
SUBMITTED / APPROVED / REJECTED --revise--> DRAFT
DRAFT / SUBMITTED / APPROVED / REJECTED --cancel--> CANCELLED
```
Only `DRAFT` can be edited. Cancel and revise send `expected_status`, and a stale status returns 412. `LAB_TRIAL` and the later statuses exist in the enum but are reserved for phase 2.

## 3. Local development

```bash
# backend, from goapps-backend/
make v2-up && make v2-migrate && make v2-seed     # or: make v2-sync, then v2-migrate
TQM_TEST_PASSWORD='...' ../seed-tqm-test-users.sh  # rerun after every v2-sync (sync wipes the users)
cd services/finance && make run

# frontend, from goapps-frontend/
npm run dev    # http://localhost:3000/tqm/sample/requests
```
Test users: `tqm_req_a`, `tqm_req_b` (requester), `tqm_officer`, `tqm_approver`. Five failed logins lock an account; the seed script unlocks it.

Load master data locally (needs Oracle access through `ORACLE_HOST/PORT/SERVICE/USER/PASSWORD`):
```bash
cd services/finance
go run ./cmd/import-tqm-sample-master            # dry run: counts and anomalies only
go run ./cmd/import-tqm-sample-master --apply    # idempotent upsert
```

### Checks before pushing
```bash
# proto
cd goapps-shared-proto && make lint && make breaking
# backend (also run the lint pre-flight in goapps-backend/CLAUDE.md §14)
cd goapps-backend/services/finance && make test-unit && make lint
INTEGRATION_TEST=true make test-integration       # testcontainers Postgres
cd goapps-backend && make migration-lint BASE=upstream/main   # R8: migration timestamps must be newer than main
# frontend
cd goapps-frontend && npx tsc --noEmit && npm run lint && npx vitest run
```

## 4. Deploy (staging, then production)

The order matters: proto first, then backend, IAM before finance, frontend last.

1. **Merge the proto PR** (`goapps-shared-proto`). Generated code is already committed in backend and frontend, so check that `make gen-all` produces no diff.
2. **Rebase the backend on `main` and run `make migration-lint BASE=upstream/main`.** golang-migrate stores only the highest version. A TQM migration with a timestamp older than one already on `main` is **skipped silently** in staging/prod. If R8 fails, regenerate the timestamps with `make migrate-create` (see `docs/migrations.md`), for both the finance and the IAM TQM migrations.
3. **Merge the backend PR.** CI builds the images. ArgoCD rolls out finance and IAM.
4. **Run migrations, IAM first** (the finance permission checks need the IAM seed):
   ```bash
   # from goapps-infra/
   ./scripts/iam-setup.sh <namespace>        # or the iam-service migrate-job.yaml
   ./scripts/finance-setup.sh <namespace>    # runs services/finance-service/base/migrate-job.yaml
   kubectl logs -f job/finance-migrate -n <namespace>
   ```
   Check that `schema_migrations_finance` is at `20261212031117` or higher and that `iam_db.mst_role` has the 6 `TQM_SAMPLE_*` roles.
5. **Import master data once:**
   ```bash
   import-tqm-sample-master                 # dry run, review the anomalies
   import-tqm-sample-master --apply
   ```
   The importer is **not in the finance Docker image** (the Dockerfile builds only server, worker, seed and the backfills). Run it from a machine that reaches both Oracle and the target Postgres, with `DATABASE_*` and `ORACLE_*` pointed at that environment. Or add it to `services/finance/Dockerfile` and run it as a Job, like `backfill-mb-validate-job.yaml`.
6. **Sync the customer master:** use the Sync button on `/finance/master/customers` (permission `finance.master.customer.sync`). Without Oracle the RPC returns `ErrSyncNotConfigured` and the service keeps running.
7. **Merge and deploy the frontend PR.** It needs no new env vars and uses the existing `FINANCE_GRPC_HOST/PORT`.
8. **Assign roles** to real users in IAM. The seed creates the roles but assigns them to nobody except `SUPER_ADMIN`.
9. **Smoke test:** as a requester, create, submit and check the request appears in the list. As the approver, approve it and check the requester's notification.

### Rollback
- Frontend and backend: roll back the image in ArgoCD. The new tables are unused by the old code, so leaving them is harmless.
- Schema: `migrate ... down N` from the migrate job image, finance first, then IAM `20261214020739`, `20261214020738`. The down migrations **drop the TQM tables and their data**, so back up first.

## 5. Lookup proposal (one-off with TQM)

Free-text Oracle columns (polymer, luster, end use and so on) become lookups through a reviewed CSV:
```bash
import-tqm-sample-master --proposal-csv proposal.csv     # reads Oracle only
# TQM fills approved = Y/N and may edit proposed_code / proposed_name
import-tqm-sample-master --load-mapping proposal.csv          # dry run
import-tqm-sample-master --load-mapping proposal.csv --apply
```
