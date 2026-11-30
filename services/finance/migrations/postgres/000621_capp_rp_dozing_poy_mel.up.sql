-- 000621 (mb-dozing-fill F1) — checklist RP_DOZING into CAPP for POY/MEL products that use MB.
--
-- LoadFormulas only runs a formula whose result param is in the product's CAPP.
-- 40 products (prod 2026-11-30: 26 POY bulk-loaded 2026-06-29 + 14 MEL) carry an
-- MB_SP_CODE value but no RP_DOZING row, so F_YARN_RP_DOZING never runs:
-- export column 71 shows 0 and F_YARN_RM_NORMS ((1+WASTE_PERC)*(100-RP_DOZING)/100)
-- gets no dozing deduction. Cost changes after the next calc (approved by the user).
--
-- Scope is RELATIONAL, zero literal product_sys_id: product type POY or MEL, with a
-- non-empty MB_SP_CODE value. Marker 'seed_rp_dozing_capp_000621'
-- in capp_created_by; the .down.sql deletes by that marker only. Existing rows are
-- left untouched (ON CONFLICT DO NOTHING on capp_unique_product_param).

BEGIN;

DO $$
DECLARE
    v_missing BIGINT;
BEGIN
    IF NOT EXISTS (SELECT 1 FROM mst_parameter WHERE param_code = 'RP_DOZING' AND deleted_at IS NULL) THEN
        RAISE NOTICE '000621: RP_DOZING param not defined — nothing to insert.';
    END IF;
    SELECT COUNT(*) INTO v_missing
    FROM cost_product_master pm
    JOIN cost_product_type pt ON pt.cpt_type_id = pm.cpm_product_type_id AND pt.cpt_type_code IN ('POY', 'MEL')
    WHERE EXISTS (SELECT 1 FROM cost_product_parameter c JOIN mst_parameter p ON p.id = c.cpp_param_id
                  WHERE c.cpp_product_sys_id = pm.cpm_product_sys_id AND p.param_code = 'MB_SP_CODE' AND p.deleted_at IS NULL AND COALESCE(c.cpp_value_text, '') <> '')
      AND NOT EXISTS (SELECT 1 FROM cost_product_applicable_param a JOIN mst_parameter p ON p.id = a.capp_param_id
                      WHERE a.capp_product_sys_id = pm.cpm_product_sys_id AND p.param_code = 'RP_DOZING' AND p.deleted_at IS NULL);
    RAISE NOTICE '000621 pre-flight: POY/MEL MB products without RP_DOZING CAPP = %', v_missing;
END $$;

INSERT INTO cost_product_applicable_param (
    capp_product_sys_id, capp_param_id, capp_is_required, capp_display_order, capp_created_by
)
SELECT pm.cpm_product_sys_id, rp.id, FALSE, NULL, 'seed_rp_dozing_capp_000621'
FROM cost_product_master pm
JOIN cost_product_type pt ON pt.cpt_type_id = pm.cpm_product_type_id AND pt.cpt_type_code IN ('POY', 'MEL')
CROSS JOIN mst_parameter rp
WHERE rp.param_code = 'RP_DOZING' AND rp.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM cost_product_parameter c JOIN mst_parameter p ON p.id = c.cpp_param_id
              WHERE c.cpp_product_sys_id = pm.cpm_product_sys_id AND p.param_code = 'MB_SP_CODE' AND p.deleted_at IS NULL AND COALESCE(c.cpp_value_text, '') <> '')
ON CONFLICT ON CONSTRAINT capp_unique_product_param DO NOTHING;

DO $$
DECLARE
    r RECORD;
BEGIN
    FOR r IN
        SELECT pt.cpt_type_code AS ty, pm.cpm_is_active AS active, COUNT(*) AS n
        FROM cost_product_applicable_param a
        JOIN cost_product_master pm ON pm.cpm_product_sys_id = a.capp_product_sys_id
        JOIN cost_product_type pt ON pt.cpt_type_id = pm.cpm_product_type_id
        WHERE a.capp_created_by = 'seed_rp_dozing_capp_000621'
        GROUP BY 1, 2 ORDER BY 1, 2
    LOOP
        RAISE NOTICE '000621: RP_DOZING CAPP inserted type=% active=% n=%', r.ty, r.active, r.n;
    END LOOP;
END $$;

COMMIT;
