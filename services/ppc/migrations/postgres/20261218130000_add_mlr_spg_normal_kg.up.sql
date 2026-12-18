-- PL012 / PLD-06: SPG progress moves only with transferred kg of NORMAL doffs
-- (PPC_SPG_PRODUCTION.DOFF_CATEGORY = 'NORMAL'); WASTE_RM, STARTUP_BREAK and
-- CHANGEOVER stay out of progress. The doffed and transferred kg of every category
-- are kept as before (msa_qty_doffed_kg / msa_qty_transferred_kg) for the waste /
-- changeover report. Only the MLR path (mlr_spg_actual) changes; wo_production_actual
-- is untouched.
ALTER TABLE mlr_spg_actual ADD COLUMN IF NOT EXISTS msa_qty_normal_kg DECIMAL(18,3);

COMMENT ON COLUMN mlr_spg_actual.msa_qty_normal_kg IS
  'PL012/PLD-06: transferred kg of DOFF_CATEGORY = NORMAL doffs only; drives plan item progress. NULL = kg unknown (or not yet re-read by the ETL).';

-- Rows written before this column carry no per-category split. Re-pull the whole SPG
-- source so the ETL refills every row (upsert, idempotent).
DELETE FROM etl_watermark WHERE ewm_table_name = 'PPC_SPG_PRODUCTION';

-- Same view as PL010 except that the SPG qty (mpa_qty_bobbin) is the NORMAL transferred
-- kg instead of the all-category transferred kg. Columns keep their names and order.
DROP VIEW IF EXISTS v_mlr_actual_allocation;

CREATE VIEW v_mlr_actual_allocation AS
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
       END AS alloc_reason,
       'BOBBIN'::VARCHAR(10) AS actual_source,
       NULL::DECIMAL(18,3) AS qty_doffed_kg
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
) e ON TRUE
UNION ALL
SELECT a.msa_id, a.msa_lot_no,
       CASE WHEN a.msa_mlr_machine_no = '' THEN a.msa_machine_line ELSE a.msa_mlr_machine_no END,
       a.msa_date, NULL::VARCHAR(5), 'SPG'::VARCHAR(10),
       a.msa_qty_normal_kg, a.msa_transferred_bobs,
       e.mes_sys_id,
       CASE WHEN e.mes_match_status IN ('MATCHED', 'PINNED') THEN e.mes_plan_item_id END,
       CASE WHEN e.mes_match_status IN ('MATCHED', 'PINNED') AND e.mes_plan_item_id IS NOT NULL
            THEN 'MATCHED' ELSE 'UNMATCHED' END,
       CASE
           WHEN a.msa_mlr_machine_no = '' THEN 'NO_POSITION_MAP'
           WHEN e.mes_sys_id IS NULL THEN 'NO_MLR'
           WHEN e.mes_match_status IN ('MATCHED', 'PINNED') AND e.mes_plan_item_id IS NOT NULL THEN NULL
           WHEN e.mes_match_status = 'AMBIGUOUS' THEN 'MLR_AMBIGUOUS'
           WHEN e.mes_match_status = 'UNMATCHED' THEN 'MLR_UNMATCHED'
           ELSE 'MLR_PENDING'
       END,
       'SPG'::VARCHAR(10),
       a.msa_qty_doffed_kg
FROM mlr_spg_actual a
LEFT JOIN LATERAL (
    SELECT s.mes_sys_id, s.mes_match_status, s.mes_plan_item_id
    FROM mlr_entry_staging s
    WHERE a.msa_mlr_machine_no <> ''
      AND s.mes_lot_no = a.msa_lot_no
      AND s.mes_machine_no = a.msa_mlr_machine_no
      AND s.mes_status = '5'
      AND s.mes_date <= a.msa_date
    ORDER BY s.mes_date DESC, s.mes_submit_mlr_at DESC NULLS LAST, s.mes_sys_id DESC
    LIMIT 1
) e ON TRUE;

COMMENT ON VIEW v_mlr_actual_allocation IS
  'PL006/PL010/PL012 (PLD-04/05/06): TXT/TWT bobbin + SPG actuals without WO -> last status-5 MLR (lot+machine, mes_date <= actual date) -> plan item. SPG qty = transferred kg of NORMAL doffs only.';
