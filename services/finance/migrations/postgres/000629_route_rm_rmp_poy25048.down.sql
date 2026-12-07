-- 000629 down — remove the route RM rows added by 000629 (only rows still stamped by it).
BEGIN;

DELETE FROM cost_route_rm
WHERE crm_created_by = 'migration:000629'
  AND crm_updated_by = 'migration:000629'
  AND crm_parent_product_sys_id IN (8792, 8794, 8798, 8801, 8805, 8807, 8814, 32811, 32992, 28776, 28791);

COMMIT;
