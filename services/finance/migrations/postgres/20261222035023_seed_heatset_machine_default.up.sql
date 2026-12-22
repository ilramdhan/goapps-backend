-- Fixed HEATSET_COST_PER_KG per machine (mechanism of 000614):
--   Hanking (Cone to Hank) 0.02, SP Dyeing 0.04
-- Legacy Oracle / Finance Excel hold typed values for these machines, not
-- HEATSET_COST_PER_BATCH / BATCH_WEIGHT. A stored per-product value keeps
-- winning (engine costcalc applyMachineDefaults).
--
-- PART 2 attaches the param (CAPP) where missing, because the engine only
-- applies a default to params the product has. Unlike 000614 no value is
-- stored: the engine falls back to the machine default, so products without a
-- value keep following it.
-- Marker 'heatset_machine_default' (created_by / capp_created_by).

BEGIN;

-- PART 1: defaults (skipped silently when the machine/param is missing).
INSERT INTO mst_machine_param_default (
    mmpd_machine_id, mmpd_param_id, mmpd_default_value, mmpd_notes, created_by
)
SELECT m.mc_id, p.id, v.val, v.notes, 'heatset_machine_default'
FROM (VALUES
    ('SP Dyeing',              0.04, 'Legacy fixed heatset cost for SP Dyeing'),
    ('Hanking (Cone to Hank)', 0.02, 'Legacy fixed heatset cost for Hanking')
) AS v(machine, val, notes)
JOIN mst_machine m
  ON m.deleted_at IS NULL
 AND (LOWER(BTRIM(m.mc_name)) = LOWER(v.machine) OR LOWER(BTRIM(m.mc_code)) = LOWER(v.machine))
JOIN mst_parameter p
  ON p.deleted_at IS NULL
 AND p.param_code = 'HEATSET_COST_PER_KG'
WHERE NOT EXISTS (
    SELECT 1 FROM mst_machine_param_default d
    WHERE d.mmpd_machine_id = m.mc_id
      AND d.mmpd_param_id = p.id
      AND d.deleted_at IS NULL
);

-- PART 2: attach the param to active products on those machines.
INSERT INTO cost_product_applicable_param (
    capp_product_sys_id, capp_param_id, capp_is_required, capp_display_order, capp_created_by
)
SELECT DISTINCT cpp.cpp_product_sys_id, d.mmpd_param_id, FALSE, NULL::INT, 'heatset_machine_default'
FROM cost_product_parameter cpp
JOIN mst_parameter mc
  ON mc.id = cpp.cpp_param_id
 AND mc.param_code = 'MC_NAME'
 AND mc.deleted_at IS NULL
JOIN cost_product_master pm
  ON pm.cpm_product_sys_id = cpp.cpp_product_sys_id
 AND pm.cpm_is_active
JOIN mst_machine m
  ON m.deleted_at IS NULL
 AND (LOWER(BTRIM(m.mc_name)) = LOWER(BTRIM(cpp.cpp_value_text))
      OR LOWER(BTRIM(m.mc_code)) = LOWER(BTRIM(cpp.cpp_value_text)))
JOIN mst_machine_param_default d
  ON d.mmpd_machine_id = m.mc_id
 AND d.deleted_at IS NULL
JOIN mst_parameter p
  ON p.id = d.mmpd_param_id
 AND p.param_code = 'HEATSET_COST_PER_KG'
 AND p.deleted_at IS NULL
ON CONFLICT ON CONSTRAINT capp_unique_product_param DO NOTHING;

COMMIT;
