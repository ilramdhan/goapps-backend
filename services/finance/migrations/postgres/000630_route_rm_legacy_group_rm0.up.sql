-- 000630 — Add the legacy RM group to the level-1 route of 36 products whose ACTUAL 202608 cost has
-- total_rm_cost = 0 because the route has no RM at all.
--
-- Source: Oracle trace docs/erp-integrations/rm-zero-trace (T1/T2): for each product (Left No =
-- cpm_flex_02) the legacy TOP 55 RM is 'Store Rate' with exactly one RM group (CYRD_RM_CODE), and that
-- group exists, is active and has a 202608 price in GoApps. Same shape as 000629 and the valid peers:
-- one GROUP RM on level 1, ratio 1. Includes FDY 28154 TRIAL-30062501 (RM of TTY0000310/316 ->
-- TFY0000018/20) and 18 PTY RMP products.
--
-- Guards (per row, no-op when data differs): product active with the same ERP item, shade and
-- flex_02 (Left No); live route head with a single route level and no RM; group active, not deleted.
-- One item = one active group is enforced by uk_rm_group_detail_item_grade_active (checked: 0 items in
-- more than one active group on stg/prd), so the target groups are the ones GoApps kept active.
-- Rows are stamped 'migration:000630'. Costs are NOT recalculated here.
BEGIN;

CREATE TEMP TABLE tmp_000630_map ON COMMIT DROP AS
SELECT * FROM (VALUES
    (8809, 'PTY0000134', 'NL RMP', '11682', '202209640'),
    (9030, 'PTY0000263', 'NL RMP', '7034', '202210646'),
    (9034, 'PTY0000266', 'NL RMP', '12119', '202210646'),
    (9036, 'PTY0000267', 'NL RMP', '7861', '202210646'),
    (9039, 'PTY0000271', 'NL RMP', '7009', '202210646'),
    (9041, 'PTY0000272', 'NL RMP', '8119', '202210646'),
    (9103, 'PTY0000339', 'NL RMP', '11952', '202210646'),
    (9128, 'PTY0000349', 'Z114RMP', '11585', '202209639'),
    (9369, 'PTY0000575', 'NL RMP', '7241', '202212653'),
    (9371, 'PTY0000576', 'NL RMP', '6317', '202212653'),
    (9517, 'PTY0000797', 'NL RMP', '4351', '202210646'),
    (23380, 'TRIAL-28032501', 'NL', '9975', '202209640'),
    (27592, 'TRIAL-04122502', 'NL-7 GPD', '12136', '202511905'),
    (28152, 'TRIAL-31052405', 'Z114S', '7275', '202405782'),
    (28154, 'TRIAL-30062501', 'NL', '10752', '202506870'),
    (28167, 'TRIAL-04052309', 'NL', '4413', '202209637'),
    (28784, 'PTY0000079', 'Z114RMP', '11449', '202209639'),
    (28787, 'PTY0000078', 'Z114RMP', '11716', '202209639'),
    (28847, 'PTY0000022', 'NL RMP', '7008', '202212653'),
    (28866, 'PRJ-28062301', 'NL', '4855', '202210646'),
    (28873, 'PRJ-27092206', 'NL', '2697', '202209640'),
    (28874, 'PRJ-27092205', 'NL', '2696', '202209640'),
    (28875, 'PRJ-27092204', 'NL', '2695', '202209640'),
    (28876, 'PRJ-27092203', 'Z114S', '2694', '202209639'),
    (28877, 'PRJ-27092202', 'Z114S', '2693', '202209639'),
    (28878, 'PRJ-27092201', 'Z114S', '2692', '202209639'),
    (28879, 'PRJ-08122204', 'NL', '3189', '202212653'),
    (28883, 'PRJ-07062301', 'NL', '4624', '202210646'),
    (28884, 'PRJ-05072313', 'NL', '4877', '202209638'),
    (30855, 'PTY0000609', 'Z114RMP', '11713', '202209639'),
    (32373, 'PTY0001574', 'NL RMP', '7881', '202210646'),
    (33321, 'PTY0002095', 'NL RMP', '11705', '202209640'),
    (34002, 'TRIAL-20072303', 'NL', '4952', '202302669'),
    (34004, 'TRIAL-20072301', 'NL', '4954', '202302669'),
    (34026, 'TRIAL-20022305', 'NL', '3772', '202302669'),
    (34030, 'TRIAL-20022301', 'NL', '3766', '202302669')
) AS v(pid, item, shade, left_no, grp);

INSERT INTO cost_route_rm
    (crm_seq_id, crm_parent_product_sys_id, crm_rm_type, crm_rm_group_code, crm_route_rm_name,
     crm_route_rm_ratio, crm_notes, crm_created_by, crm_updated_by)
SELECT s.crs_seq_id, m.pid, 'GROUP', g.group_code, g.group_name,
       1, 'migration:000630 legacy Store Rate group', 'migration:000630', 'migration:000630'
FROM tmp_000630_map m
JOIN cost_product_master pm
  ON pm.cpm_product_sys_id = m.pid AND pm.cpm_is_active
 AND UPPER(TRIM(pm.cpm_erp_item_code)) = m.item AND UPPER(TRIM(pm.cpm_shade_code)) = m.shade
 AND TRIM(pm.cpm_flex_02) = m.left_no
JOIN cost_route_head h ON h.crh_product_sys_id = m.pid AND h.crh_deleted_at IS NULL
JOIN cost_route_seq s
  ON s.crs_head_id = h.crh_head_id AND s.crs_deleted_at IS NULL AND s.crs_route_level = 1
 AND s.crs_product_sys_id = m.pid
JOIN cst_rm_group_head g ON g.group_code = m.grp AND g.is_active AND g.deleted_at IS NULL
WHERE (SELECT count(*) FROM cost_route_seq s2
       WHERE s2.crs_head_id = h.crh_head_id AND s2.crs_deleted_at IS NULL) = 1
  AND NOT EXISTS (SELECT 1 FROM cost_route_rm r
                  JOIN cost_route_seq s3 ON s3.crs_seq_id = r.crm_seq_id
                  WHERE s3.crs_head_id = h.crh_head_id);

COMMIT;
