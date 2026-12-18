-- PL010 / PLD-05: SPG actuals of lots without a PPC work order, allocated through
-- the legacy MLR exactly like TXT/TWT (PLD-04 items 2-3).
--
-- PPC_SPG_PRODUCTION.MACHINE_LINE is the parent line (A1, B2, C, ...) while the MLR
-- keys on the sub-line (PTME_MACH_NO A1.1, B2.2, C1, ...). The link is the doffing
-- position (101, 201, 401, ...), one level below the line. The position -> MLR code
-- map is master data: planners can correct it without a code change (rows already
-- written keep the code they were stored with until the ETL re-reads them).
CREATE TABLE IF NOT EXISTS spg_position_mlr_line (
    spml_position_no      INT           PRIMARY KEY,  -- PPC_SPG_PRODUCTION.POSITION_NO
    spml_machine_line     VARCHAR(10)   NOT NULL,     -- parent line (MACHINE_LINE), informational
    spml_mlr_machine_no   VARCHAR(30)   NOT NULL,     -- PTME_MACH_NO of the MLR sub-line
    spml_updated_at       TIMESTAMPTZ   NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE spg_position_mlr_line IS
  'PL010/PLD-05: SPG doffing position -> MLR sub-line code (PTME_MACH_NO); derived from Oracle lot data, confirmed by user.';

-- PLD-05 item 3. MLR code "C" without a digit (old entries) is deliberately not mapped.
INSERT INTO spg_position_mlr_line (spml_position_no, spml_machine_line, spml_mlr_machine_no)
SELECT p, line, code
FROM (VALUES
    (101, 106, 'A1', 'A1.1'), (107, 112, 'A1', 'A1.2'),
    (301, 312, 'A2', 'A2'),
    (201, 212, 'B1', 'B1'),
    (401, 406, 'B2', 'B2.1'), (407, 412, 'B2', 'B2.2'),
    (501, 502, 'C',  'C1'),   (503, 506, 'C',  'C2'),   (507, 510, 'C',  'C3'),
    (701, 701, 'D',  'D1'),   (702, 703, 'D',  'D2'),   (704, 704, 'D',  'D3'),   (705, 705, 'D', 'D4'),
    (601, 604, 'E',  'E1'),   (605, 608, 'E',  'E2'),   (609, 612, 'E',  'E3'),   (613, 616, 'E', 'E4')
) AS m(pos_from, pos_to, line, code)
CROSS JOIN LATERAL generate_series(m.pos_from, m.pos_to) AS p
ON CONFLICT (spml_position_no) DO NOTHING;

-- One row per lot + parent line + MLR sub-line + doff date (SPG has no shift).
-- msa_mlr_machine_no = '' holds the positions without a map (NO_POSITION_MAP), kept
-- per parent line so nothing is dropped. Progress uses the transferred kg (PLD-05
-- item 1); doffed kg is kept for the doffed-vs-transferred report. Both kg are NULL
-- when neither a measured DOFF_WT nor the lot's standard weights are known.
CREATE TABLE IF NOT EXISTS mlr_spg_actual (
    msa_id                  BIGSERIAL     PRIMARY KEY,
    msa_lot_no              VARCHAR(30)   NOT NULL,   -- PPC_SPG_PRODUCTION.LOT_NO
    msa_machine_line        VARCHAR(10)   NOT NULL,   -- MACHINE_LINE (parent line)
    msa_mlr_machine_no      VARCHAR(30)   NOT NULL DEFAULT '',  -- via spg_position_mlr_line; '' = unmapped
    msa_date                DATE          NOT NULL,   -- DOFF_DATE
    msa_gross_bobbins       INT           NOT NULL DEFAULT 0,
    msa_transferred_bobs    INT           NOT NULL DEFAULT 0,
    msa_cut_bobbins         INT           NOT NULL DEFAULT 0,
    msa_not_transfer        INT           NOT NULL DEFAULT 0,
    msa_normal_bobs         INT           NOT NULL DEFAULT 0,
    msa_downgrade_bobs      INT           NOT NULL DEFAULT 0,
    msa_not_checked_bobs    INT           NOT NULL DEFAULT 0,
    msa_qty_doffed_kg       DECIMAL(18,3),
    msa_qty_transferred_kg  DECIMAL(18,3),
    msa_synced_at           TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_msa_lot_line_mlr_date UNIQUE (msa_lot_no, msa_machine_line, msa_mlr_machine_no, msa_date)
);

CREATE INDEX IF NOT EXISTS idx_msa_date ON mlr_spg_actual (msa_date);

COMMENT ON TABLE mlr_spg_actual IS
  'PL010/PLD-05: SPG doff actuals of lots without a PPC work order, keyed by MLR sub-line; allocated via v_mlr_actual_allocation.';

-- The allocation view now covers TXT/TWT bobbin actuals and SPG actuals with the
-- same rule (PLD-04 item 2). Existing columns keep their names and meaning; for SPG
-- rows mpa_machine_no is the MLR sub-line, mpa_qty_bobbin the transferred kg,
-- mpa_total_bobbins the transferred bobbins and mpa_shift NULL. actual_source tells
-- the two tables apart (mpa_id is only unique within one source). Extra reason for
-- SPG: NO_POSITION_MAP (the doffing position has no MLR sub-line).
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
       a.msa_qty_transferred_kg, a.msa_transferred_bobs,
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
  'PL006/PL010 (PLD-04/05): TXT/TWT bobbin + SPG actuals without WO -> last status-5 MLR (lot+machine, mes_date <= actual date) -> plan item. SPG qty = transferred kg.';
