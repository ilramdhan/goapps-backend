-- 000626 — Backfill cost_product_master.cpm_erp_item_code for MB products linked via mst_mb_head.mbh_cost_product_id.
--
-- ERP coverage matches CMB items on item code only; MB products linked through mst_mb_head.mbh_cost_product_id
-- had NULL cpm_erp_item_code. Dry-run 2026-12-04 (stg = prd): 141 candidates, 84 filled, 57 skipped
-- (code already on another active product), 0 multi-head.
-- Rule: active non-deleted head with orion code CMB%, active product with NULL code; skip codes shared by >1 active
-- head, codes already held by any active product, and products that would receive >1 distinct code.
-- Old values (all NULL) are kept in bak_000626_cpm_erp_item_code. Idempotent (re-run fills nothing new).
BEGIN;

CREATE TABLE IF NOT EXISTS bak_000626_cpm_erp_item_code (
    product_sys_id BIGINT PRIMARY KEY,
    old_value      VARCHAR(50) NULL
);

CREATE TEMP TABLE tmp_000626_pick ON COMMIT DROP AS
WITH heads AS (
    SELECT UPPER(TRIM(h.mbh_orion_item_code)) AS code, h.mbh_cost_product_id AS pid
    FROM mst_mb_head h
    WHERE h.mbh_is_active AND h.deleted_at IS NULL
      AND UPPER(TRIM(h.mbh_orion_item_code)) LIKE 'CMB%'
),
dup_codes AS (
    SELECT code FROM heads GROUP BY code HAVING COUNT(*) > 1
)
SELECT hd.pid, MIN(hd.code) AS code
FROM heads hd
JOIN cost_product_master pm ON pm.cpm_product_sys_id = hd.pid
 AND pm.cpm_is_active AND pm.cpm_erp_item_code IS NULL
WHERE hd.code NOT IN (SELECT code FROM dup_codes)
  AND NOT EXISTS (
      SELECT 1 FROM cost_product_master o
      WHERE o.cpm_is_active AND o.cpm_erp_item_code IS NOT NULL
        AND UPPER(TRIM(o.cpm_erp_item_code)) = hd.code)
GROUP BY hd.pid
HAVING COUNT(DISTINCT hd.code) = 1;

INSERT INTO bak_000626_cpm_erp_item_code (product_sys_id, old_value)
SELECT pid, NULL FROM tmp_000626_pick
ON CONFLICT DO NOTHING;

UPDATE cost_product_master pm
SET cpm_erp_item_code = p.code,
    cpm_updated_by    = 'migration:000626',
    cpm_updated_at    = NOW()
FROM tmp_000626_pick p
WHERE pm.cpm_product_sys_id = p.pid
  AND pm.cpm_erp_item_code IS NULL;

COMMIT;
