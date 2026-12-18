-- Remove RM group 202612973 seeded by the up migration (children first). Only seed rows are touched.
BEGIN;
DELETE FROM cst_rm_group_detail WHERE created_by = 'seed_rmg_202612973'
  AND group_head_id IN (SELECT group_head_id FROM cst_rm_group_head WHERE created_by = 'seed_rmg_202612973');
DELETE FROM cst_rm_group_head WHERE created_by = 'seed_rmg_202612973';
COMMIT;
