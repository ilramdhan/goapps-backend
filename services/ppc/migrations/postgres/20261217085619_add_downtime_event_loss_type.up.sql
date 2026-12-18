-- PRD 13 v1.2: downtime_event carries the two legacy loss kinds
-- (PTMA_IDLE_POSITION_KGS vs PTMA_IDLE_TIME_KGS) plus the 24 / N24 idle type.
-- de_loss_type is derived from the reason category at write time
-- (IDLE_POSITION -> POSITION, anything else -> TIME); de_idle_type stays NULL
-- until shift entry captures it.
ALTER TABLE downtime_event
    ADD COLUMN IF NOT EXISTS de_loss_type VARCHAR(10),
    ADD COLUMN IF NOT EXISTS de_idle_type VARCHAR(5);

ALTER TABLE downtime_event DROP CONSTRAINT IF EXISTS chk_de_loss_type;
ALTER TABLE downtime_event
    ADD CONSTRAINT chk_de_loss_type CHECK (de_loss_type IS NULL OR de_loss_type IN ('POSITION', 'TIME'));

ALTER TABLE downtime_event DROP CONSTRAINT IF EXISTS chk_de_idle_type;
ALTER TABLE downtime_event
    ADD CONSTRAINT chk_de_idle_type CHECK (de_idle_type IS NULL OR de_idle_type IN ('24', 'N24'));

UPDATE downtime_event de
SET de_loss_type = CASE WHEN drm.drm_category = 'IDLE_POSITION' THEN 'POSITION' ELSE 'TIME' END
FROM downtime_reason_master drm
WHERE drm.drm_id = de.de_reason_id
  AND de.de_loss_type IS NULL;

CREATE INDEX IF NOT EXISTS idx_de_loss_type_date ON downtime_event (de_loss_type, de_date);
