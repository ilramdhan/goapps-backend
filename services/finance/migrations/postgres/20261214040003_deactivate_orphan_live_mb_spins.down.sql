-- 20261214040003 down — reactivate spins still stamped by this migration (a spin changed since keeps its
-- current state), then drop the backup. Can collide on uix_mbs_shade_fg_live only if a live spin took the
-- same shade+FG meanwhile; the backup holds no FG change, so that needs a manual check, not a blind restore.
BEGIN;

DO $$
BEGIN
    IF to_regclass('bak_20261214040003_mst_mb_spin') IS NOT NULL THEN
        UPDATE mst_mb_spin s
           SET mbs_is_active = b.is_active, updated_at = b.updated_at, updated_by = b.updated_by
          FROM bak_20261214040003_mst_mb_spin b
         WHERE s.mbs_id = b.mbs_id AND s.updated_by = 'migration:20261214040003';
    END IF;
END $$;

DROP TABLE IF EXISTS bak_20261214040003_mst_mb_spin;

COMMIT;
