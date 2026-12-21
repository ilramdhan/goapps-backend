-- Remove rows seeded by the up migration (children first). Only marker rows are touched.
BEGIN;
DELETE FROM cst_rm_group_detail WHERE created_by = 'seed_np21_rmg'
  AND group_head_id IN (SELECT group_head_id FROM cst_rm_group_head WHERE created_by = 'seed_np21_rmg');
DELETE FROM cst_rm_group_head WHERE created_by = 'seed_np21_rmg';
DELETE FROM mst_machine WHERE created_by = 'seed_np21_machine';
COMMIT;
