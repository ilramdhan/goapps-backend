-- PL006 / PLD-04: bobbin actuals of lots that run through the legacy MLR (no PPC
-- work order). The TXT ETL writes here whenever (lot, machine) has no WO, so a lot
-- without an MLR is still recorded (UNMATCHED) instead of being dropped.
-- Rows carry no plan item: the link is resolved at read time by
-- v_mlr_actual_allocation, so a re-match or pin/unpin (PL005) moves the actual
-- with it and nothing goes stale.
CREATE TABLE IF NOT EXISTS mlr_production_actual (
    mpa_id              BIGSERIAL     PRIMARY KEY,
    mpa_lot_no          VARCHAR(30)   NOT NULL,   -- PPC_TXT_PRODUCTION.LOT_NO
    mpa_machine_no      VARCHAR(30)   NOT NULL,   -- MACHINE_NO (same numbering as PTME_MACH_NO)
    mpa_date            DATE          NOT NULL,   -- TRN_DATE
    mpa_shift           VARCHAR(5)    NOT NULL,   -- TRN_SHIFT
    mpa_area            VARCHAR(10)   NOT NULL,   -- AREA: TXT / TWT
    mpa_total_bobbins   INT           NOT NULL DEFAULT 0,
    mpa_full_bobbins    INT           NOT NULL DEFAULT 0,
    mpa_unfull_bobbins  INT           NOT NULL DEFAULT 0,
    mpa_normal_bobs     INT           NOT NULL DEFAULT 0,
    mpa_downgrade_bobs  INT           NOT NULL DEFAULT 0,
    mpa_pending_bobs    INT           NOT NULL DEFAULT 0,
    mpa_pack_cek_bobs   INT           NOT NULL DEFAULT 0,
    mpa_qty_bobbin      DECIMAL(18,3),            -- kg from lot_master std weights; NULL = lot weights unknown
    mpa_synced_at       TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_mpa_lot_machine_date_shift UNIQUE (mpa_lot_no, mpa_machine_no, mpa_date, mpa_shift)
);

CREATE INDEX IF NOT EXISTS idx_mpa_date ON mlr_production_actual (mpa_date);

COMMENT ON TABLE mlr_production_actual IS
  'PL006/PLD-04: TXT/TWT bobbin actuals of lots without a PPC work order; plan item resolved via v_mlr_actual_allocation.';

-- Allocation (PLD-04): an actual on day D belongs to the last status-5 MLR entry on
-- the same lot + machine with mes_date <= D, and through it to that entry's plan
-- item when the entry is MATCHED or PINNED. Anything else is UNMATCHED with a reason:
--   NO_MLR           no status-5 MLR for lot + machine on or before D
--   MLR_UNMATCHED    the MLR entry found no plan item (see mes_match_reason)
--   MLR_AMBIGUOUS    the MLR entry has several candidate plan items
--   MLR_PENDING      the matcher has not evaluated the entry yet
CREATE OR REPLACE VIEW v_mlr_actual_allocation AS
SELECT a.mpa_id, a.mpa_lot_no, a.mpa_machine_no, a.mpa_date, a.mpa_shift, a.mpa_area,
       a.mpa_qty_bobbin, a.mpa_total_bobbins,
       e.mes_sys_id,
       CASE WHEN e.mes_match_status IN ('MATCHED', 'PINNED') THEN e.mes_plan_item_id END AS plan_item_id,
       CASE WHEN e.mes_match_status IN ('MATCHED', 'PINNED') AND e.mes_plan_item_id IS NOT NULL
            THEN 'MATCHED' ELSE 'UNMATCHED' END AS alloc_status,
       CASE
           WHEN e.mes_sys_id IS NULL THEN 'NO_MLR'
           WHEN e.mes_match_status IN ('MATCHED', 'PINNED') AND e.mes_plan_item_id IS NOT NULL THEN NULL
           WHEN e.mes_match_status = 'AMBIGUOUS' THEN 'MLR_AMBIGUOUS'
           WHEN e.mes_match_status = 'UNMATCHED' THEN 'MLR_UNMATCHED'
           ELSE 'MLR_PENDING'
       END AS alloc_reason
FROM mlr_production_actual a
LEFT JOIN LATERAL (
    SELECT s.mes_sys_id, s.mes_match_status, s.mes_plan_item_id
    FROM mlr_entry_staging s
    WHERE s.mes_lot_no = a.mpa_lot_no
      AND s.mes_machine_no = a.mpa_machine_no
      AND s.mes_status = '5'
      AND s.mes_date <= a.mpa_date
    ORDER BY s.mes_date DESC, s.mes_submit_mlr_at DESC NULLS LAST, s.mes_sys_id DESC
    LIMIT 1
) e ON TRUE;

COMMENT ON VIEW v_mlr_actual_allocation IS
  'PL006/PLD-04: mlr_production_actual -> last status-5 MLR (lot+machine, mes_date <= actual date) -> plan item.';
