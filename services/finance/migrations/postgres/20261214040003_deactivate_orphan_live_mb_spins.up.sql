-- 20261214040003 — Deactivate orphan live MB spins: live spin (active, not superseded) under an INACTIVE
-- MB recipe, that NO MB_SP_CODE product parameter references.
--
-- Why: since BE#315 deactivating a recipe in the app also deactivates its spins; these rows predate that rule
-- (legacy fill / mb-comparison / 000624). A live orphan still counts in uix_mbs_shade_fg_live and blocked an
-- FG save on recipe 2231-01 (2026-12-14). Audit prd 2026-12-14: 49 orphans, 14 still referenced (left as is,
-- handled by Replace / Finance decision), 35 unreferenced -> deactivated here.
-- Reference rule = supersede/active-sync has_refs (conservative): pointer cpp_value_mb_spin_id, or pointer-less
-- text equal to the spin's ORION code (or its id when it has none), shared ORION codes included.
-- Only mbs_is_active changes; heads, products, FG links and params are untouched. Old values in
-- bak_20261214040003_mst_mb_spin. Idempotent (a re-run finds nothing new).
BEGIN;

CREATE TABLE IF NOT EXISTS bak_20261214040003_mst_mb_spin (
    mbs_id     UUID PRIMARY KEY,
    is_active  BOOLEAN NOT NULL,
    updated_at TIMESTAMPTZ,
    updated_by VARCHAR(100)
);

CREATE TEMP TABLE tmp_20261214040003 ON COMMIT DROP AS
SELECT s.mbs_id
FROM mst_mb_spin s
JOIN mst_mb_head h ON h.mbh_id = s.mbs_mbh_id AND h.deleted_at IS NULL AND NOT h.mbh_is_active
WHERE s.deleted_at IS NULL AND s.mbs_is_active AND s.mbs_superseded_by_spin_id IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM cost_product_parameter c
      JOIN mst_parameter p ON p.id = c.cpp_param_id AND p.param_code = 'MB_SP_CODE' AND p.deleted_at IS NULL
      WHERE c.cpp_value_mb_spin_id = s.mbs_id
         OR (c.cpp_value_mb_spin_id IS NULL
             AND TRIM(COALESCE(c.cpp_value_text, '')) <> ''
             AND UPPER(TRIM(c.cpp_value_text)) =
                 UPPER(TRIM(COALESCE(NULLIF(TRIM(s.mbs_orion_item_code), ''), CAST(s.mbs_id AS TEXT))))));

INSERT INTO bak_20261214040003_mst_mb_spin (mbs_id, is_active, updated_at, updated_by)
SELECT s.mbs_id, s.mbs_is_active, s.updated_at, s.updated_by
FROM mst_mb_spin s JOIN tmp_20261214040003 t ON t.mbs_id = s.mbs_id
ON CONFLICT (mbs_id) DO NOTHING;

UPDATE mst_mb_spin s
   SET mbs_is_active = FALSE, updated_at = NOW(), updated_by = 'migration:20261214040003'
  FROM tmp_20261214040003 t
 WHERE s.mbs_id = t.mbs_id AND s.mbs_is_active;

COMMIT;
