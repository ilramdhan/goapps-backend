-- 000627 — Link 4 TRIAL yarn products to their ERP item code (coverage period 202608).
--
-- ERP coverage 202608 had 4 yarn items in NO_MAPPING. Oracle trace (CST_YARN_LEFT, Left No = cpm_flex_02)
-- shows they are existing TRIAL products. This links them to the ERP item code, fixes the shade of 27748
-- to the Oracle shade (M661), and deactivates 4 empty placeholder products created by the coverage
-- "Create product" button (staging only; no-op on prod).
-- Every statement is guarded (id + flex_02 + current code/shade + active + no duplicate) so it is a no-op
-- when data differs. Old values are kept in bak_000627_cost_product_master / bak_000627_cost_product_parameter.
BEGIN;

CREATE TABLE IF NOT EXISTS bak_000627_cost_product_master (
    product_sys_id BIGINT PRIMARY KEY,
    erp_item_code  VARCHAR(50),
    erp_linked_at  TIMESTAMPTZ,
    erp_linked_by  VARCHAR(64),
    shade_code     VARCHAR(50),
    shade_name     VARCHAR(100),
    is_active      BOOLEAN
);

CREATE TABLE IF NOT EXISTS bak_000627_cost_product_parameter (
    product_sys_id BIGINT NOT NULL,
    param_id       UUID   NOT NULL,
    value_text     TEXT,
    PRIMARY KEY (product_sys_id, param_id)
);

-- 1. Deactivate empty placeholder products.
CREATE TEMP TABLE tmp_000627_ph ON COMMIT DROP AS
SELECT pm.cpm_product_sys_id AS pid
FROM cost_product_master pm
WHERE (pm.cpm_product_sys_id, UPPER(TRIM(pm.cpm_erp_item_code))) IN
      ((44376, 'PTY0002365'), (44377, 'PTY0002414'), (44378, 'TCY0000117'), (44379, 'TTY0000317'))
  AND pm.cpm_is_active
  AND pm.cpm_flex_02 IS NULL
  AND NOT EXISTS (SELECT 1 FROM cost_route_head h WHERE h.crh_product_sys_id = pm.cpm_product_sys_id)
  AND NOT EXISTS (SELECT 1 FROM cst_product_cost c WHERE c.cpc_product_sys_id = pm.cpm_product_sys_id);

INSERT INTO bak_000627_cost_product_master
    (product_sys_id, erp_item_code, erp_linked_at, erp_linked_by, shade_code, shade_name, is_active)
SELECT pm.cpm_product_sys_id, pm.cpm_erp_item_code, pm.cpm_erp_linked_at, pm.cpm_erp_linked_by,
       pm.cpm_shade_code, pm.cpm_shade_name, pm.cpm_is_active
FROM cost_product_master pm JOIN tmp_000627_ph p ON p.pid = pm.cpm_product_sys_id
ON CONFLICT DO NOTHING;

UPDATE cost_product_master pm
SET cpm_is_active = FALSE, cpm_updated_by = 'migration:000627', cpm_updated_at = NOW()
FROM tmp_000627_ph p
WHERE pm.cpm_product_sys_id = p.pid;

-- 2. Shade of 27748 -> Oracle shade (after step 1, which may free PTY0002414/M661).
INSERT INTO bak_000627_cost_product_master
    (product_sys_id, erp_item_code, erp_linked_at, erp_linked_by, shade_code, shade_name, is_active)
SELECT pm.cpm_product_sys_id, pm.cpm_erp_item_code, pm.cpm_erp_linked_at, pm.cpm_erp_linked_by,
       pm.cpm_shade_code, pm.cpm_shade_name, pm.cpm_is_active
FROM cost_product_master pm
WHERE pm.cpm_product_sys_id = 27748 AND pm.cpm_flex_02 = '13278' AND UPPER(TRIM(pm.cpm_shade_code)) = 'MELANGE'
  AND NOT EXISTS (SELECT 1 FROM cost_product_master o
                  WHERE o.cpm_is_active AND o.cpm_product_sys_id <> pm.cpm_product_sys_id
                    AND UPPER(TRIM(o.cpm_erp_item_code)) = 'PTY0002414' AND UPPER(TRIM(o.cpm_shade_code)) = 'M661')
ON CONFLICT DO NOTHING;

UPDATE cost_product_master pm
SET cpm_shade_code = 'M661', cpm_shade_name = 'MELANGE 661',
    cpm_updated_by = 'migration:000627', cpm_updated_at = NOW()
WHERE pm.cpm_product_sys_id = 27748 AND pm.cpm_flex_02 = '13278' AND UPPER(TRIM(pm.cpm_shade_code)) = 'MELANGE'
  AND NOT EXISTS (SELECT 1 FROM cost_product_master o
                  WHERE o.cpm_is_active AND o.cpm_product_sys_id <> pm.cpm_product_sys_id
                    AND UPPER(TRIM(o.cpm_erp_item_code)) = 'PTY0002414' AND UPPER(TRIM(o.cpm_shade_code)) = 'M661');

-- 3. Link TRIAL products to the ERP item code.
CREATE TEMP TABLE tmp_000627_map ON COMMIT DROP AS
SELECT * FROM (VALUES
    (33910, '13200', 'TRIAL-13042601', 'PTY0002365', '7868-01'),
    (27748, '13278', 'TRIAL-20042601', 'PTY0002414', 'M661'),
    (35018, '10930', 'TRIAL-12072506', 'TCY0000117', 'NL'),
    (35218, '13201', 'TRIAL-13042602', 'TTY0000317', '7868-01')
) AS v(pid, flex02, old_code, new_code, shade);

CREATE TEMP TABLE tmp_000627_link ON COMMIT DROP AS
SELECT m.*
FROM tmp_000627_map m
JOIN cost_product_master pm ON pm.cpm_product_sys_id = m.pid
 AND pm.cpm_flex_02 = m.flex02
 AND UPPER(TRIM(pm.cpm_erp_item_code)) = m.old_code
 AND UPPER(TRIM(pm.cpm_shade_code)) = m.shade
 AND pm.cpm_is_active
WHERE NOT EXISTS (
    SELECT 1 FROM cost_product_master o
    WHERE o.cpm_is_active AND o.cpm_product_sys_id <> pm.cpm_product_sys_id
      AND UPPER(TRIM(o.cpm_erp_item_code)) = m.new_code
      AND UPPER(TRIM(o.cpm_shade_code)) = m.shade);

INSERT INTO bak_000627_cost_product_master
    (product_sys_id, erp_item_code, erp_linked_at, erp_linked_by, shade_code, shade_name, is_active)
SELECT pm.cpm_product_sys_id, pm.cpm_erp_item_code, pm.cpm_erp_linked_at, pm.cpm_erp_linked_by,
       pm.cpm_shade_code, pm.cpm_shade_name, pm.cpm_is_active
FROM cost_product_master pm JOIN tmp_000627_link l ON l.pid = pm.cpm_product_sys_id
ON CONFLICT DO NOTHING;

-- 4. ORION_ITEM param: backup then follow the new code (before the link update, so the guard is the link list).
INSERT INTO bak_000627_cost_product_parameter (product_sys_id, param_id, value_text)
SELECT pp.cpp_product_sys_id, pp.cpp_param_id, pp.cpp_value_text
FROM cost_product_parameter pp
JOIN mst_parameter p ON p.id = pp.cpp_param_id AND p.param_code = 'ORION_ITEM'
JOIN tmp_000627_link l ON l.pid = pp.cpp_product_sys_id AND pp.cpp_value_text = l.old_code
ON CONFLICT DO NOTHING;

UPDATE cost_product_parameter pp
SET cpp_value_text = l.new_code, cpp_updated_by = 'migration:000627', cpp_updated_at = NOW()
FROM tmp_000627_link l, mst_parameter p
WHERE p.id = pp.cpp_param_id AND p.param_code = 'ORION_ITEM'
  AND l.pid = pp.cpp_product_sys_id AND pp.cpp_value_text = l.old_code;

UPDATE cost_product_master pm
SET cpm_erp_item_code = l.new_code, cpm_erp_linked_at = NOW(), cpm_erp_linked_by = 'migration:000627',
    cpm_updated_by = 'migration:000627', cpm_updated_at = NOW()
FROM tmp_000627_link l
WHERE pm.cpm_product_sys_id = l.pid;

COMMIT;
