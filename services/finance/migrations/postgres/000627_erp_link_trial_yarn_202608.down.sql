-- 000627 down — restore products/params from backup for rows still stamped by this migration, then drop backups.
BEGIN;

DO $$
BEGIN
    IF to_regclass('bak_000627_cost_product_master') IS NOT NULL THEN
        UPDATE cost_product_master pm
        SET cpm_erp_item_code = b.erp_item_code, cpm_erp_linked_at = b.erp_linked_at,
            cpm_erp_linked_by = b.erp_linked_by, cpm_shade_code = b.shade_code,
            cpm_shade_name = b.shade_name, cpm_is_active = b.is_active
        FROM bak_000627_cost_product_master b
        WHERE pm.cpm_product_sys_id = b.product_sys_id
          AND pm.cpm_updated_by = 'migration:000627';
    END IF;
    IF to_regclass('bak_000627_cost_product_parameter') IS NOT NULL THEN
        UPDATE cost_product_parameter pp
        SET cpp_value_text = b.value_text
        FROM bak_000627_cost_product_parameter b
        WHERE pp.cpp_product_sys_id = b.product_sys_id AND pp.cpp_param_id = b.param_id
          AND pp.cpp_updated_by = 'migration:000627';
    END IF;
END $$;

DROP TABLE IF EXISTS bak_000627_cost_product_parameter;
DROP TABLE IF EXISTS bak_000627_cost_product_master;

COMMIT;
