-- PL004 / PLD-02: staging copy of the legacy MLR (machine lot request) entries from
-- Oracle MGTAPPS.PRD_TXT_MLR_ENTRY, all areas (TXT/SPG/TWT via PTME_TRN_CODE).
-- Bridge between plan items and bobbin actuals while work orders still live in MLR.
-- Rows are upserted by mes_sys_id (PTME_SYS_ID); status moves (5 -> 6 etc.) overwrite.
-- mes_plan_item_id / mes_match_status are owned by the matching step (PL005): the ETL
-- never writes them.
CREATE TABLE IF NOT EXISTS mlr_entry_staging (
    mes_sys_id              VARCHAR(30)   PRIMARY KEY,   -- PTME_SYS_ID
    mes_trans_no            VARCHAR(30)   NOT NULL,      -- PTME_TRANS_NO
    mes_area                VARCHAR(10)   NOT NULL,      -- PTME_TRN_CODE: TXT / SPG / TWT
    mes_date                DATE          NOT NULL,      -- PTME_DATE
    mes_machine_no          VARCHAR(30)   NOT NULL,      -- PTME_MACH_NO
    mes_lot_no              VARCHAR(30),                 -- PTME_LOT_NO
    mes_so_no               VARCHAR(150),                -- PTME_SO_NO (contract no)
    mes_soi_sys_id          BIGINT,                      -- PTME_SOI_SYS_ID
    mes_item_code           VARCHAR(150),                -- PTME_SOI_ITEM_CODE
    mes_item_desc           VARCHAR(150),                -- PTME_SOI_ITEM_DESC
    mes_grade               VARCHAR(150),                -- PTME_GRADE
    mes_qty                 DECIMAL(18,3),               -- PTME_QTY
    mes_status              VARCHAR(10)   NOT NULL,      -- PTME_STATUS (1 draft .. 5 running, 6 cancelled on machine)
    mes_submit_mlr_at       TIMESTAMP,                   -- PTME_SUBMIT_MLR_DATE (sent to machine)
    mes_sys_id_ref          VARCHAR(30),                 -- PTME_SYS_ID_REF (continuation of)
    mes_source_updated_at   TIMESTAMP     NOT NULL,      -- GREATEST(created, modified, submit_mlr) in Oracle
    mes_synced_at           TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    mes_plan_item_id        BIGINT        REFERENCES production_plan_item(ppi_id) ON DELETE SET NULL,
    mes_match_status        VARCHAR(15),
    CONSTRAINT chk_mes_match_status CHECK (
        mes_match_status IS NULL OR mes_match_status IN ('MATCHED', 'UNMATCHED', 'AMBIGUOUS', 'PINNED'))
);

CREATE INDEX IF NOT EXISTS idx_mes_lot_machine ON mlr_entry_staging (mes_lot_no, mes_machine_no);
CREATE INDEX IF NOT EXISTS idx_mes_so_item ON mlr_entry_staging (mes_so_no, mes_item_code);
CREATE INDEX IF NOT EXISTS idx_mes_area_date ON mlr_entry_staging (mes_area, mes_date);
CREATE INDEX IF NOT EXISTS idx_mes_plan_item ON mlr_entry_staging (mes_plan_item_id) WHERE mes_plan_item_id IS NOT NULL;

COMMENT ON TABLE mlr_entry_staging IS
  'PL004/PLD-02: MLR entries from Oracle MGTAPPS.PRD_TXT_MLR_ENTRY. Matching (PL005) uses mes_status = ''5'' only.';
