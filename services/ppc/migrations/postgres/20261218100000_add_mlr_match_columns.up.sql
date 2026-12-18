-- PL005 / PLD-03: matching MLR entries to plan items.
-- mes_shade_code (PTME_SHADE_CODE) is needed because the finance resolver keys on
-- (erp_item_code, shade_code): without the shade only 8 of 524 MLR items resolve.
-- The MLR watermark is reset so the next ETL run re-pulls every entry and fills it.
ALTER TABLE mlr_entry_staging
    ADD COLUMN IF NOT EXISTS mes_shade_code         VARCHAR(30),   -- PTME_SHADE_CODE
    ADD COLUMN IF NOT EXISTS mes_cpm_product_sys_id BIGINT,        -- resolved (item, shade) -> finance CPM
    ADD COLUMN IF NOT EXISTS mes_match_rule         VARCHAR(5),    -- R1 / R2 / R3 when MATCHED
    ADD COLUMN IF NOT EXISTS mes_match_reason       VARCHAR(20),   -- why UNMATCHED
    ADD COLUMN IF NOT EXISTS mes_matched_at         TIMESTAMPTZ,   -- last matcher / pin write
    ADD COLUMN IF NOT EXISTS mes_pinned_by          BIGINT,        -- user who pinned manually
    ADD COLUMN IF NOT EXISTS mes_pinned_at          TIMESTAMPTZ;

ALTER TABLE mlr_entry_staging DROP CONSTRAINT IF EXISTS chk_mes_match_rule;
ALTER TABLE mlr_entry_staging ADD CONSTRAINT chk_mes_match_rule CHECK (
    mes_match_rule IS NULL OR mes_match_rule IN ('R1', 'R2', 'R3'));

ALTER TABLE mlr_entry_staging DROP CONSTRAINT IF EXISTS chk_mes_match_reason;
ALTER TABLE mlr_entry_staging ADD CONSTRAINT chk_mes_match_reason CHECK (
    mes_match_reason IS NULL OR mes_match_reason IN ('NO_PRODUCT', 'NO_DEMAND', 'DEMAND_NO_PLAN', 'NO_PLAN'));

CREATE INDEX IF NOT EXISTS idx_mes_status_date ON mlr_entry_staging (mes_status, mes_date);

DELETE FROM etl_watermark WHERE ewm_table_name = 'PRD_TXT_MLR_ENTRY';
