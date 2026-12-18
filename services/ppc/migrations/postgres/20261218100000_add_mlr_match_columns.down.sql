DROP INDEX IF EXISTS idx_mes_status_date;
ALTER TABLE mlr_entry_staging DROP CONSTRAINT IF EXISTS chk_mes_match_reason;
ALTER TABLE mlr_entry_staging DROP CONSTRAINT IF EXISTS chk_mes_match_rule;
ALTER TABLE mlr_entry_staging
    DROP COLUMN IF EXISTS mes_pinned_at,
    DROP COLUMN IF EXISTS mes_pinned_by,
    DROP COLUMN IF EXISTS mes_matched_at,
    DROP COLUMN IF EXISTS mes_match_reason,
    DROP COLUMN IF EXISTS mes_match_rule,
    DROP COLUMN IF EXISTS mes_cpm_product_sys_id,
    DROP COLUMN IF EXISTS mes_shade_code;
