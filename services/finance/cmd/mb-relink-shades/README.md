# mb-relink-shades

One-shot bulk relink of `MB_SP_CODE` spin pointers for products whose link is dead or has a
better FG match. It reuses the exact rule of the auto-relink hooks:
`mbsourceautofill.ClassifyRelink` (decision D1) and `ApplyForceTagged` (`cpp_filled_by = auto_relink`).
Spec: `docs/superpowers/specs/2026-12-16-mb-spin-auto-relink-spec.md`.

DB connection comes from the service config (`config.Load()`, env `DATABASE_*`).

```
mb-relink-shades plan   --out-dir DIR [--shades A,B]
mb-relink-shades apply  --plan-file F --actor NAME [--limit N] [--commit] [--out-dir DIR]
mb-relink-shades revert --results F[,F2] --actor NAME [--commit] [--out-dir DIR]
```

- `plan` is read-only. Default scope: all distinct shades of unlocked non-MB products that have an
  MB_SP_CODE spin pointer. CSV columns: `product_sysid, product_code, shade, current_spin_id,
  current_orion, current_live, new_spin_id, new_orion, source (MB_SPIN_FG|MB_SPIN|SUPERBA_COST_SP),
  action (RELINK|NOT_NEEDED|NONE)`. Locked products are never listed (`LOCKED` is only a result status).
- `apply` is a DRY-RUN unless `--commit`. Only `RELINK` rows run; edit `action` in the CSV to exclude rows.
  Each row is re-checked: the product must still point at `current_spin_id` (else `SKIPPED_DRIFT`) and the
  resolver must still return `new_spin_id` (else `SKIPPED_RESOLUTION_CHANGED`). The result CSV holds the
  before and after image of every changed `cost_product_parameter` row (needed for revert).
- `revert` restores the before-image of `APPLIED` rows (reverse order) only while the row still holds the
  after-image; rows the write inserted are deleted. DRY-RUN unless `--commit`.
- Result statuses: `APPLIED, DRYRUN_OK, UNCHANGED, SKIPPED_DRIFT, SKIPPED_RESOLUTION_CHANGED, LOCKED, FAILED,
  REVERTED, REVERT_SKIPPED_DRIFT`.

The CLI has no RabbitMQ, so no lookup sync is queued. After `--commit` run
`mb-comparison-fill dozing-sync` (and the recalc) — see `docs/mb-spin-auto-relink/RUNBOOK.md`.

Limit: one transaction per product, per-shade advisory lock held only during that product's write
(the same key space as the service's relink, so it serializes with it).

Eligibility (1 MB spin = 1 product): a pointer-less product is listed only when it owns a live FG spin of
its shade, and is linked only to that spin; a live current spin whose FG is the product is never moved;
same spin with non-canonical `MB_SP_CODE` text gets the text (and children) rewritten. The service's
auto-relink hooks apply the same rule, so take the snapshot before deploying a rule change. Revert keeps
the CAPP row `forceAttachSQL` added (`capp_is_required=FALSE`, harmless).
