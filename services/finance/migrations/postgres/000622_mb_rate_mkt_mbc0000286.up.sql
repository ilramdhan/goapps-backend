-- 000622 (mb-dozing-fill F4 decision 5) — MB_RATE_MKT for spin MBC0000286.
--
-- Prod 2026-11-30: spin cd6d1913-e77d-4faa-bae1-5e8c474da77c (orion MBC0000286, Boughtout, NL)
-- has mbs_cost_rate_mkt NULL. 22 active POY products point at it via MB_SP_CODE; 21 have no
-- MB_RATE_MKT value and no CAPP row, so F_YARN_MB_COST treats the rate as 0. sid 42479 already
-- holds 25.5355 (legacy head 20220503294 CMCH_RM_MKT 2026-08) and is never touched.
--
-- Writes (user-approved, fill-empty only):
--   1. spin rate = 25.5355 when still NULL (matched by id AND orion code).
--   2. MB_RATE_MKT value + CAPP for the 21 listed sids only, when the product is still active,
--      unlocked, and its MB_SP_CODE still points at that spin. Existing values/CAPP rows are kept.
-- On a DB without that spin (fresh/local) this is a no-op with a NOTICE.
-- Marker 'seed_mb_rate_mkt_000622' (spin updated_by, cpp_filled_by/created_by, capp_created_by);
-- the .down.sql removes only marker rows. No recalculation is performed.
BEGIN;

CREATE TEMP TABLE tmp_000622_target ON COMMIT DROP AS
SELECT pm.cpm_product_sys_id AS product_sys_id
FROM cost_product_master pm
JOIN cost_product_parameter sp ON sp.cpp_product_sys_id = pm.cpm_product_sys_id
JOIN mst_parameter spp ON spp.id = sp.cpp_param_id AND spp.param_code = 'MB_SP_CODE' AND spp.deleted_at IS NULL
-- Pointer = the spin id (prod: all 22 rows carry it). Older snapshots have cpp_value_mb_spin_id NULL:
-- then the text must be the orion code AND exactly one live spin may carry that code.
JOIN mst_mb_spin s ON s.mbs_orion_item_code = sp.cpp_value_text
                  AND (sp.cpp_value_mb_spin_id = s.mbs_id
                       OR (sp.cpp_value_mb_spin_id IS NULL
                           AND (SELECT COUNT(*) FROM mst_mb_spin u
                                WHERE u.mbs_orion_item_code = 'MBC0000286' AND u.deleted_at IS NULL) = 1))
WHERE pm.cpm_product_sys_id IN (3335, 3336, 3343, 3344, 3367, 3408, 3409, 3410, 3416, 3463, 3464,
                                3554, 3751, 3786, 3821, 3822, 3866, 27195, 27262, 27451, 27469)
  AND pm.cpm_is_active AND NOT pm.cpm_is_locked
  AND s.mbs_id = 'cd6d1913-e77d-4faa-bae1-5e8c474da77c'
  AND s.mbs_orion_item_code = 'MBC0000286'
  AND s.deleted_at IS NULL
  AND NOT EXISTS (  -- skip products that already hold any MB_RATE_MKT value (e.g. sid 42479)
        SELECT 1 FROM cost_product_parameter c
        JOIN mst_parameter p ON p.id = c.cpp_param_id AND p.param_code = 'MB_RATE_MKT' AND p.deleted_at IS NULL
        WHERE c.cpp_product_sys_id = pm.cpm_product_sys_id
          AND (c.cpp_value_numeric IS NOT NULL OR c.cpp_value_flag IS NOT NULL OR COALESCE(c.cpp_value_text, '') <> ''));

DO $$
DECLARE v_spin BIGINT; v_null BIGINT; v_target BIGINT; v_has_val BIGINT;
BEGIN
    SELECT COUNT(*), COUNT(*) FILTER (WHERE mbs_cost_rate_mkt IS NULL) INTO v_spin, v_null
    FROM mst_mb_spin
    WHERE mbs_id = 'cd6d1913-e77d-4faa-bae1-5e8c474da77c' AND mbs_orion_item_code = 'MBC0000286'
      AND deleted_at IS NULL;
    SELECT COUNT(*) INTO v_target FROM tmp_000622_target;
    SELECT COUNT(*) INTO v_has_val FROM cost_product_parameter c
    JOIN mst_parameter p ON p.id = c.cpp_param_id AND p.param_code = 'MB_RATE_MKT' AND p.deleted_at IS NULL
    WHERE c.cpp_value_numeric IS NOT NULL
      AND c.cpp_product_sys_id IN (SELECT x.cpp_product_sys_id FROM cost_product_parameter x
                                   WHERE x.cpp_value_mb_spin_id = 'cd6d1913-e77d-4faa-bae1-5e8c474da77c' OR x.cpp_value_text = 'MBC0000286');
    IF v_spin = 0 THEN
        RAISE NOTICE '000622: spin MBC0000286 (cd6d1913) not found — no-op.';
    END IF;
    RAISE NOTICE '000622 before: spin found=% rate NULL=% | eligible products to fill=% (of 21) | products on this spin already holding MB_RATE_MKT=%',
        v_spin, v_null, v_target, v_has_val;
END $$;

-- 1. Spin rate, only while still NULL.
UPDATE mst_mb_spin
SET mbs_cost_rate_mkt = 25.5355, updated_at = NOW(), updated_by = 'seed_mb_rate_mkt_000622'
WHERE mbs_id = 'cd6d1913-e77d-4faa-bae1-5e8c474da77c'
  AND mbs_orion_item_code = 'MBC0000286'
  AND deleted_at IS NULL
  AND mbs_cost_rate_mkt IS NULL;

-- 2a. Product value, only where no value exists (missing row or an empty-text row).
INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_numeric,
                                    cpp_filled_by, cpp_created_by)
SELECT t.product_sys_id, p.id, 25.5355, 'seed_mb_rate_mkt_000622', 'seed_mb_rate_mkt_000622'
FROM tmp_000622_target t
CROSS JOIN mst_parameter p
WHERE p.param_code = 'MB_RATE_MKT' AND p.deleted_at IS NULL
ON CONFLICT (cpp_product_sys_id, cpp_param_id) DO UPDATE SET
    cpp_value_numeric = EXCLUDED.cpp_value_numeric, cpp_value_text = NULL,
    cpp_filled_at = NOW(), cpp_filled_by = EXCLUDED.cpp_filled_by,
    cpp_updated_at = NOW(), cpp_updated_by = EXCLUDED.cpp_filled_by
WHERE cost_product_parameter.cpp_value_numeric IS NULL AND cost_product_parameter.cpp_value_flag IS NULL
  AND COALESCE(cost_product_parameter.cpp_value_text, '') = '';

-- 2b. CAPP so LoadFormulas/engine read the value.
INSERT INTO cost_product_applicable_param (capp_product_sys_id, capp_param_id, capp_is_required, capp_created_by)
SELECT t.product_sys_id, p.id, FALSE, 'seed_mb_rate_mkt_000622'
FROM tmp_000622_target t
CROSS JOIN mst_parameter p
WHERE p.param_code = 'MB_RATE_MKT' AND p.deleted_at IS NULL
ON CONFLICT ON CONSTRAINT capp_unique_product_param DO NOTHING;

DO $$
DECLARE v_spin BIGINT; v_cpp BIGINT; v_capp BIGINT;
BEGIN
    SELECT COUNT(*) INTO v_spin FROM mst_mb_spin WHERE updated_by = 'seed_mb_rate_mkt_000622';
    SELECT COUNT(*) INTO v_cpp FROM cost_product_parameter WHERE cpp_filled_by = 'seed_mb_rate_mkt_000622';
    SELECT COUNT(*) INTO v_capp FROM cost_product_applicable_param WHERE capp_created_by = 'seed_mb_rate_mkt_000622';
    RAISE NOTICE '000622 after: spin rows with marker=% | MB_RATE_MKT values with marker=% | CAPP with marker=%',
        v_spin, v_cpp, v_capp;
END $$;

COMMIT;
