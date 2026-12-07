-- 000629 — Add the missing raw material to 11 "RMP" PTY routings fed by POY 250/48 SD/BSD.
--
-- ERP backtest 202608 (docs/erp-integrations/backtest-diff-202608) found these products with an
-- empty level-1 route RM, so costing gives total_rm_cost = 0 and the std cost is conversion only
-- (about -78% vs legacy). Legacy std (OT_STD_COST_PRODUCTS_MGT) prices them with chip
-- POY 250/48/SD or POY 250/48/BSD, RM norm 1. The fix copies the routing of the valid peers
-- PTY0000142 / PTY0000122 NL RMP: one GROUP RM on level 1, ratio 1
-- (202209640 POY 250/48 SD, 202209639 POY 250/48 BSD).
--
-- Guarded per row (product id + ERP item + shade + level-1 seq of the live head + group active +
-- no RM yet), so it is a no-op where data differs. Rows are stamped crm_created_by 'migration:000629'.
-- Costs are NOT recalculated here: recalc + approve ACTUAL 202608 for these products afterwards.
BEGIN;

CREATE TEMP TABLE tmp_000629_map ON COMMIT DROP AS
SELECT * FROM (VALUES
    (8792,  'PTY0000120', 'NL RMP',  '202209640'),
    (8794,  'PTY0000121', 'NL RMP',  '202209640'),
    (8798,  'PTY0000125', 'NL RMP',  '202209640'),
    (8801,  'PTY0000129', 'NL RMP',  '202209640'),
    (8805,  'PTY0000132', 'NL RMP',  '202209640'),
    (8807,  'PTY0000133', 'NL RMP',  '202209640'),
    (8814,  'PTY0000141', 'NL RMP',  '202209640'),
    (32811, 'PTY0001868', 'NL RMP',  '202209640'),
    (32992, 'PTY0002075', 'NL RMP',  '202209640'),
    (28776, 'PTY0000083', 'Z114RMP', '202209639'),
    (28791, 'PTY0000077', 'Z114RMP', '202209639')
) AS v(pid, item, shade, grp);

INSERT INTO cost_route_rm
    (crm_seq_id, crm_parent_product_sys_id, crm_rm_type, crm_rm_group_code, crm_route_rm_name,
     crm_route_rm_ratio, crm_notes, crm_created_by, crm_updated_by)
SELECT s.crs_seq_id, m.pid, 'GROUP', g.group_code, g.group_name,
       1, 'migration:000629 backtest-diff-202608', 'migration:000629', 'migration:000629'
FROM tmp_000629_map m
JOIN cost_product_master pm
  ON pm.cpm_product_sys_id = m.pid AND pm.cpm_is_active
 AND UPPER(TRIM(pm.cpm_erp_item_code)) = m.item AND UPPER(TRIM(pm.cpm_shade_code)) = m.shade
JOIN cost_route_head h ON h.crh_product_sys_id = m.pid AND h.crh_deleted_at IS NULL
JOIN cost_route_seq s
  ON s.crs_head_id = h.crh_head_id AND s.crs_deleted_at IS NULL AND s.crs_route_level = 1
 AND s.crs_product_sys_id = m.pid
JOIN cst_rm_group_head g ON g.group_code = m.grp AND g.is_active AND g.deleted_at IS NULL
WHERE NOT EXISTS (SELECT 1 FROM cost_route_rm r WHERE r.crm_seq_id = s.crs_seq_id)
  AND (SELECT count(*) FROM cost_route_seq s2
       WHERE s2.crs_head_id = h.crh_head_id AND s2.crs_deleted_at IS NULL) = 1;

COMMIT;
