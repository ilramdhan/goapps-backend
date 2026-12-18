-- Seed RM group 202612973 ANTIBACTERIAL (SETAS) (+ its dummy item) from Oracle
-- MGTAPPS.CST_GRP_HEAD / CST_GRP_ITEM. It is the only composition item of MB head
-- 20261205622 (MB ANTIBACTERIAL/ANTIFUNGAL SILVER BASED (SETAS)), which cannot be
-- seeded until the group exists. Legacy users (G3): MB 20261205622 only.
--
-- Pattern mirrors 000581 / 000460:
--   group_code = CGH_SYS_ID, group_name = CGH_GROUP_CODE,
--   description = CGH_DESCRIPTION + legacy marker; the single legacy item row is a
--   DUMMY without item code -> inserted as an empty-code dummy, inactive.
-- Legacy CGH_PRSN_DUTY 5 / CGH_FIXVAL_DUTY 500 are NOT mapped: cost fields default 0
-- and are set by the costing team in the RM Group UI, as for 000581.
--
-- Additive + idempotent: ON CONFLICT DO NOTHING. Marker created_by = 'seed_rmg_202612973'.
BEGIN;

INSERT INTO cst_rm_group_head (group_code, group_name, description, is_active, created_by)
VALUES ('202612973', 'ANTIBACTERIAL (SETAS)',
        'MB ANTIBACTERIAL/ANTIFUNGAL SILVER BASED (SETAS) [legacy_code=ANTIBACTERIAL (SETAS)]',
        TRUE, 'seed_rmg_202612973')
ON CONFLICT (group_code) WHERE deleted_at IS NULL DO NOTHING;

-- Only for the group seeded here, and only once.
INSERT INTO cst_rm_group_detail (group_head_id, item_code, grade_code, is_dummy, is_active, created_by)
SELECT h.group_head_id, '', 'NA', TRUE, FALSE, 'seed_rmg_202612973'
FROM cst_rm_group_head h
WHERE h.group_code = '202612973' AND h.deleted_at IS NULL AND h.created_by = 'seed_rmg_202612973'
  AND NOT EXISTS (SELECT 1 FROM cst_rm_group_detail d
                  WHERE d.group_head_id = h.group_head_id AND d.created_by = 'seed_rmg_202612973')
ON CONFLICT DO NOTHING;

COMMIT;
