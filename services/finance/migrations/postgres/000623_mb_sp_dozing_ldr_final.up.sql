BEGIN;

-- mb-doz-cross: MB_SP_DOZING reads the FINAL LDR (calculated + adjustment) via the
-- virtual reader mbs_ldr_final (no physical column; Go reader in mbspin.NumericFillReaders).
-- 1) Register it as a selectable MB_SPIN source column (idempotent).
INSERT INTO public.mst_lookup_master_column
  (lmc_master_code, lmc_column_name, lmc_display_name, lmc_data_type, lmc_sort_order)
VALUES
  ('MB_SPIN', 'mbs_ldr_final', 'Final LDR (Run LDR, else Calculated + Adjustment)', 'NUMBER', 170)
ON CONFLICT (lmc_master_code, lmc_column_name) DO NOTHING;

-- 2) Repoint, guarded by current value so re-running is a no-op.
UPDATE mst_parameter
   SET lookup_source_column = 'mbs_ldr_final',
       updated_at = NOW(),
       updated_by = 'migration_000623'
 WHERE param_code = 'MB_SP_DOZING'
   AND deleted_at IS NULL
   AND lookup_source_column = 'mbs_run_ldr_pct';

COMMIT;
