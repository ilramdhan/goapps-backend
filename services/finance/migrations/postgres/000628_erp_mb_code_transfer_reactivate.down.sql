-- 000628 down — restore products/heads from backup for rows still stamped by this migration, then drop backups.
BEGIN;

DO $$
BEGIN
    IF to_regclass('bak_000628_cost_product_master') IS NOT NULL THEN
        UPDATE cost_product_master pm
        SET cpm_erp_item_code = b.erp_item_code, cpm_erp_linked_at = b.erp_linked_at,
            cpm_erp_linked_by = b.erp_linked_by
        FROM bak_000628_cost_product_master b
        WHERE pm.cpm_product_sys_id = b.product_sys_id
          AND pm.cpm_updated_by = 'migration:000628';
    END IF;
    IF to_regclass('bak_000628_mst_mb_head') IS NOT NULL THEN
        UPDATE mst_mb_head h
        SET mbh_is_active = b.is_active
        FROM bak_000628_mst_mb_head b
        WHERE h.mbh_id = b.mbh_id
          AND h.updated_by = 'migration:000628';
    END IF;
END $$;

DROP TABLE IF EXISTS bak_000628_mst_mb_head;
DROP TABLE IF EXISTS bak_000628_cost_product_master;

COMMIT;
