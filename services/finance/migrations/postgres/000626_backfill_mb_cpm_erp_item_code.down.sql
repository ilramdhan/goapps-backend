-- 000626 down — restore cpm_erp_item_code from backup for rows still stamped by this migration, then drop backup.
BEGIN;

DO $$
BEGIN
    IF to_regclass('bak_000626_cpm_erp_item_code') IS NOT NULL THEN
        UPDATE cost_product_master pm
        SET cpm_erp_item_code = b.old_value
        FROM bak_000626_cpm_erp_item_code b
        WHERE pm.cpm_product_sys_id = b.product_sys_id
          AND pm.cpm_updated_by = 'migration:000626';
    END IF;
END $$;

DROP TABLE IF EXISTS bak_000626_cpm_erp_item_code;

COMMIT;
