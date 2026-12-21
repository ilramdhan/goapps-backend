-- Seed 17 RM groups (+ 1 dummy item each) and 3 machines from Oracle legacy
-- (new-product-21-dec; CSV f8 CST_GRP_HEAD, f9 CST_GRP_ITEM, f5 CST_MST_MACHINE).
-- Pattern = 20261218031443: group_code = CGH_SYS_ID, group_name = CGH_GROUP_CODE,
-- description = CGH_DESCRIPTION + legacy marker; each legacy item is a DUMMY without
-- item code -> empty-code dummy, inactive. Legacy duty values (CGI_FIXVAL_DUTY 500/4000,
-- PRSN_DUTY) are NOT mapped: cost fields stay default, set in the RM Group UI.
-- Per-period pricing is a separate SQL, not here.
-- Machines: Oracle values mapped as-is; Oracle has no mc_speed/mc_efficiency/type/location,
-- so table defaults apply (speed 0, efficiency 95 -- same as existing BT-S rows). NULL where
-- Oracle is empty (DW Project mc_weightage).
-- Additive + idempotent (prod checked: none of these groups/machines existed).
-- Markers created_by = 'seed_np21_rmg' / 'seed_np21_machine'.
BEGIN;

INSERT INTO cst_rm_group_head (group_code, group_name, description, is_active, created_by)
SELECT v.code, v.name, v.descr, TRUE, 'seed_np21_rmg'
FROM (VALUES
  ('202302671', 'NOY 85/68 FSD (NYLON )', 'NOY 85/68 FSD (NYLON ) [legacy_code=NOY 85/68 FSD (NYLON )]'),
  ('202505859', '250/48 BR-FR =>6000 PPM', 'POY 250/48 BR-FR =>6000 PPM [legacy_code=250/48 BR-FR =>6000 PPM]'),
  ('202610951', 'POY 250/48 IR OP-KHAKI', 'POY 250/48 IR OPTICAL WHITE-KHAKI [legacy_code=POY 250/48 IR OP-KHAKI]'),
  ('202610952', 'POY 250/144/CAT', 'POY 250/144/CATIONIC [legacy_code=POY 250/144/CAT]'),
  ('202611956', 'DTY 150/144 BR CD', 'DTY 150/144 BR CD (CATIONIC) [legacy_code=DTY 150/144 BR CD]'),
  ('202611957', 'FR BRT', 'FR BRT [legacy_code=FR BRT]'),
  ('202611958', 'POY 250/288 BEIGE', 'POY 250/288/RND/DSD/SIM/NS/1/O [legacy_code=POY 250/288 BEIGE]'),
  ('202611959', 'POY 250/288 GREEN', 'POY 250/288/RND/DSD/SIM/NS/1/O [legacy_code=POY 250/288 GREEN]'),
  ('202611960', 'POY 250/288 GREY', 'POY 250/288/RND/DSD/SIM/NS/1/O [legacy_code=POY 250/288 GREY]'),
  ('202611961', 'POY 250/288 MOCHA', 'POY 250/288/RND/DSD/SIM/NS/1/O [legacy_code=POY 250/288 MOCHA]'),
  ('202611962', 'POY 125/144 CATIONIC BRIGHT', 'POY 125/144 CATIONIC BRIGHT [legacy_code=POY 125/144 CATIONIC BRIGHT]'),
  ('202611963', 'POY 160/144 CATIONIC BRIGHT', 'POY 160/144 CATIONIC BRIGHT [legacy_code=POY 160/144 CATIONIC BRIGHT]'),
  ('202611964', 'POY 250/144 CATIONIC BRIGHT', 'POY 250/144 CATIONIC BRIGHT [legacy_code=POY 250/144 CATIONIC BRIGHT]'),
  ('202611965', 'DTY 150/288 SLIT SIM', 'DTY 150/288 /1 SD SIM SLIT CROSS SECTION [legacy_code=DTY 150/288 SLIT SIM]'),
  ('202611970', 'POY 380/400 SLIT LIGHT', 'POY 380/400 SLIT CROSS SECTION LIGHT [legacy_code=POY 380/400 SLIT LIGHT]'),
  ('202611971', 'POY 380/400 SLIT MEDIUM', 'POY 380/400 SLIT CROSS SECTION MEDIUM [legacy_code=POY 380/400 SLIT MEDIUM]'),
  ('202611972', 'POY 380/400 SLIT DARK', 'POY 380/400 SLIT CROSS SECTION DARK [legacy_code=POY 380/400 SLIT DARK]')
) AS v(code, name, descr)
WHERE NOT EXISTS (SELECT 1 FROM cst_rm_group_head h WHERE h.group_code = v.code AND h.deleted_at IS NULL);

INSERT INTO cst_rm_group_detail (group_head_id, item_code, grade_code, is_dummy, is_active, created_by)
SELECT h.group_head_id, '', 'NA', TRUE, FALSE, 'seed_np21_rmg'
FROM cst_rm_group_head h
WHERE h.created_by = 'seed_np21_rmg' AND h.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM cst_rm_group_detail d
                  WHERE d.group_head_id = h.group_head_id AND d.created_by = 'seed_np21_rmg');

INSERT INTO mst_machine (mc_code, mc_name, no_of_position, no_of_end, power_per_day, mp_per_day,
                         ohs_per_day, spares_per_day, mc_poy_bobbin_weight, mc_weightage,
                         mc_oracle_sys_id, is_active, created_by)
SELECT v.code, v.code, v.pos, 1, v.pwr, v.mp, v.ohs, v.spr, 0, v.wt, v.sys, TRUE, 'seed_np21_machine'
FROM (VALUES
  ('DW Project',      40,  66.14, 129.55, 26.00,  88.00, NULL::numeric, '20261012'),
  ('BT-S (336 poss)', 336, 301.63, 251.83, 11.11, 106.18, 1::numeric,   '20261213'),
  ('BT-S (360 poss)', 360, 323.17, 269.82, 11.90, 106.18, 1::numeric,   '20261214')
) AS v(code, pos, pwr, mp, ohs, spr, wt, sys)
WHERE NOT EXISTS (SELECT 1 FROM mst_machine m
                  WHERE m.deleted_at IS NULL AND (m.mc_code = v.code OR m.mc_oracle_sys_id = v.sys));

COMMIT;
