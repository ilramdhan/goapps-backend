-- 000620: MB_HEAD lookup option value = mbh_id (UUID) instead of the NON-UNIQUE mb_costing name
-- (names may repeat since 000619). Label stays mbh_mgt_name. No stored param values use MB_HEAD
-- (0 rows on stg/prd, 2026-11-29), so no data backfill is needed.
BEGIN;

UPDATE mst_lookup_master SET lm_code_field = 'mbh_id' WHERE lm_code = 'MB_HEAD';

COMMIT;
