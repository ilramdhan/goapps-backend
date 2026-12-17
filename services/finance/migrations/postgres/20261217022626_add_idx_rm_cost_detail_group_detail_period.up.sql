-- Speeds up RM group Finance-format export join (group_detail_id, period).
CREATE INDEX IF NOT EXISTS idx_rm_cost_detail_group_detail_period
    ON cst_rm_cost_detail (group_detail_id, period);
