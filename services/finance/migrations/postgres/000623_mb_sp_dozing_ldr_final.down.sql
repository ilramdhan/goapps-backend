BEGIN;

UPDATE mst_parameter
   SET lookup_source_column = 'mbs_run_ldr_pct',
       updated_at = NOW(),
       updated_by = 'migration_000623_down'
 WHERE param_code = 'MB_SP_DOZING'
   AND deleted_at IS NULL
   AND lookup_source_column = 'mbs_ldr_final';

DELETE FROM public.mst_lookup_master_column
 WHERE lmc_master_code = 'MB_SPIN'
   AND lmc_column_name = 'mbs_ldr_final'
   AND NOT EXISTS (SELECT 1 FROM mst_parameter
                    WHERE lookup_source_column = 'mbs_ldr_final' AND deleted_at IS NULL);

COMMIT;
