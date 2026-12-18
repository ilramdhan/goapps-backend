-- Restore the PL006 (TXT/TWT only) allocation view, then drop the SPG tables.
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

DROP TABLE IF EXISTS mlr_spg_actual;
DROP TABLE IF EXISTS spg_position_mlr_line;
