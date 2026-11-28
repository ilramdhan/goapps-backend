BEGIN;

UPDATE mst_lookup_master SET lm_code_field = 'mbh_mb_costing' WHERE lm_code = 'MB_HEAD';

COMMIT;
