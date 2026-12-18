DROP INDEX IF EXISTS idx_de_loss_type_date;
ALTER TABLE downtime_event DROP CONSTRAINT IF EXISTS chk_de_idle_type;
ALTER TABLE downtime_event DROP CONSTRAINT IF EXISTS chk_de_loss_type;
ALTER TABLE downtime_event
    DROP COLUMN IF EXISTS de_idle_type,
    DROP COLUMN IF EXISTS de_loss_type;
