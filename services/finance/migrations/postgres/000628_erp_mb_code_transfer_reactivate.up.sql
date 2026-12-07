-- 000628 — Move CMB ERP item code to the MB head's own product, and reactivate demanded VALIDATED MB heads.
--
-- ERP coverage 202608 (Oracle demand matches CMB on item code only). Dry-run 2026-12-07 (stg = prd): A = 57 pairs, B = 6.
-- (A) 57 CMB codes are still held by the head's PREVIOUS product (holder: no head points to it, APPROVED cost history
--     up to 202607, spins only of the same head) while the active VALIDATED head's own product (mbh_cost_product_id,
--     code NULL) was skipped by 000626 because the code was taken. The code moves to the head's product; the holder
--     stays active with its history (only its ERP code/link fields are cleared).
-- (B) 6 VALIDATED but inactive MB heads still demanded by Oracle 202608 are reactivated so MB Push to Head can approve
--     their cost: CMB0000544, CMB0000735, CMB0000738, CMB0000770, CMB0000773, CMB0001304.
-- Every statement is guarded (see conditions below) so it is a no-op when data differs. Old values are kept in
-- bak_000628_cost_product_master / bak_000628_mst_mb_head. Idempotent. Part B heads already hold their codes (no part A needed).
BEGIN;

CREATE TABLE IF NOT EXISTS bak_000628_cost_product_master (
    product_sys_id BIGINT PRIMARY KEY,
    erp_item_code  VARCHAR(50),
    erp_linked_at  TIMESTAMPTZ,
    erp_linked_by  VARCHAR(64),
    is_active      BOOLEAN -- informational; products' is_active is not changed by this migration
);

CREATE TABLE IF NOT EXISTS bak_000628_mst_mb_head (
    mbh_id    UUID PRIMARY KEY,
    is_active BOOLEAN
);

-- A. pairs (head product hp <- orphan holder op)
CREATE TEMP TABLE tmp_000628_pairs ON COMMIT DROP AS
WITH heads AS (
    SELECT UPPER(TRIM(h.mbh_orion_item_code)) AS code, h.mbh_cost_product_id AS hp, h.mbh_id
    FROM mst_mb_head h
    WHERE h.mbh_is_active AND h.deleted_at IS NULL
      AND UPPER(TRIM(h.mbh_orion_item_code)) LIKE 'CMB%'
      AND h.mbh_cost_product_id IS NOT NULL
),
ok_heads AS (
    SELECT code, MIN(hp) AS hp, (ARRAY_AGG(mbh_id))[1] AS mbh_id FROM heads
    GROUP BY code
    HAVING COUNT(*) = 1 AND COUNT(DISTINCT hp) = 1
),
holders AS (
    SELECT UPPER(TRIM(o.cpm_erp_item_code)) AS code, MIN(o.cpm_product_sys_id) AS op
    FROM cost_product_master o
    WHERE o.cpm_is_active AND o.cpm_erp_item_code IS NOT NULL
    GROUP BY UPPER(TRIM(o.cpm_erp_item_code))
    HAVING COUNT(*) = 1
)
SELECT k.hp, k.code, ho.op, k.mbh_id
FROM ok_heads k
JOIN cost_product_master hpm ON hpm.cpm_product_sys_id = k.hp
 AND hpm.cpm_is_active AND hpm.cpm_erp_item_code IS NULL
JOIN holders ho ON ho.code = k.code AND ho.op <> k.hp
WHERE NOT EXISTS (SELECT 1 FROM mst_mb_head x WHERE x.deleted_at IS NULL AND x.mbh_cost_product_id = ho.op)
  AND NOT EXISTS (SELECT 1 FROM cost_route_rm r WHERE r.crm_rm_product_sys_id = ho.op)
  AND NOT EXISTS (SELECT 1 FROM mst_mb_spin s
                  WHERE (s.mbs_cost_product_id = ho.op OR s.mbs_fg_product_id = ho.op) AND s.mbs_mbh_id <> k.mbh_id)
  AND NOT EXISTS (SELECT 1 FROM cst_product_cost c
                  WHERE c.cpc_product_sys_id = ho.op AND c.cpc_period >= '202608' AND c.cpc_status <> 'SUPERSEDED')
  -- a head product may appear in only one pair
  AND k.hp IN (SELECT hp FROM ok_heads GROUP BY hp HAVING COUNT(*) = 1);

INSERT INTO bak_000628_cost_product_master (product_sys_id, erp_item_code, erp_linked_at, erp_linked_by, is_active)
SELECT pm.cpm_product_sys_id, pm.cpm_erp_item_code, pm.cpm_erp_linked_at, pm.cpm_erp_linked_by, pm.cpm_is_active
FROM cost_product_master pm
WHERE pm.cpm_product_sys_id IN (SELECT hp FROM tmp_000628_pairs UNION SELECT op FROM tmp_000628_pairs)
ON CONFLICT DO NOTHING;

-- clear the holder's code first (frees it; holder stays active), then set the head product
UPDATE cost_product_master pm
SET cpm_erp_item_code = NULL, cpm_erp_linked_at = NULL, cpm_erp_linked_by = NULL,
    cpm_updated_by = 'migration:000628', cpm_updated_at = NOW()
FROM tmp_000628_pairs p
WHERE pm.cpm_product_sys_id = p.op;

UPDATE cost_product_master pm
SET cpm_erp_item_code = p.code, cpm_updated_by = 'migration:000628', cpm_updated_at = NOW()
FROM tmp_000628_pairs p
WHERE pm.cpm_product_sys_id = p.hp AND pm.cpm_erp_item_code IS NULL;

-- B. reactivate demanded VALIDATED heads
CREATE TEMP TABLE tmp_000628_heads ON COMMIT DROP AS
SELECT h.mbh_id
FROM mst_mb_head h
JOIN cost_product_master pm ON pm.cpm_product_sys_id = h.mbh_cost_product_id AND pm.cpm_is_active
WHERE h.deleted_at IS NULL AND NOT h.mbh_is_active
  AND h.mbh_entry_status = 'VALIDATED'
  AND UPPER(TRIM(h.mbh_orion_item_code)) IN
      ('CMB0000544', 'CMB0000735', 'CMB0000738', 'CMB0000770', 'CMB0000773', 'CMB0001304')
  AND NOT EXISTS (SELECT 1 FROM mst_mb_head o
                  WHERE o.deleted_at IS NULL AND o.mbh_is_active AND o.mbh_id <> h.mbh_id
                    AND UPPER(TRIM(o.mbh_orion_item_code)) = UPPER(TRIM(h.mbh_orion_item_code)));

INSERT INTO bak_000628_mst_mb_head (mbh_id, is_active)
SELECT h.mbh_id, h.mbh_is_active FROM mst_mb_head h JOIN tmp_000628_heads t ON t.mbh_id = h.mbh_id
ON CONFLICT DO NOTHING;

UPDATE mst_mb_head h
SET mbh_is_active = TRUE, updated_by = 'migration:000628', updated_at = NOW()
FROM tmp_000628_heads t
WHERE h.mbh_id = t.mbh_id;

COMMIT;
