-- 000630 down — remove the route RM rows added by 000630 (only rows still stamped by it).
BEGIN;

DELETE FROM cost_route_rm
WHERE crm_created_by = 'migration:000630'
  AND crm_updated_by = 'migration:000630'
  AND crm_parent_product_sys_id IN (8809, 9030, 9034, 9036, 9039, 9041, 9103, 9128, 9369, 9371, 9517, 23380, 27592, 28152, 28154, 28167, 28784, 28787, 28847, 28866, 28873, 28874, 28875, 28876, 28877, 28878, 28879, 28883, 28884, 30855, 32373, 33321, 34002, 34004, 34026, 34030);

COMMIT;
