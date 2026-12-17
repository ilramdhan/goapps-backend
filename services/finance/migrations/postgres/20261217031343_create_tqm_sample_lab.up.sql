-- TQM sample lab trial (Q020): one row per send of a COLOR request to a supplier,
-- the variants the lab records on it, and the FK tqm_sample_request.source_variant_id
-- deferred from phase 1. trial_no / receipt_no come from tqm_sample_doc_counter
-- (TQM_SUPP / TQM_RECV, TQ-03).

CREATE TABLE IF NOT EXISTS tqm_sample_lab_trial (
    trial_id         BIGSERIAL     PRIMARY KEY,
    request_id       BIGINT        NOT NULL REFERENCES tqm_sample_request (request_id),
    trial_no         VARCHAR(30)   NOT NULL,
    receipt_no       VARCHAR(30),
    status           VARCHAR(10)   NOT NULL DEFAULT 'SENT',
    supplier_id      BIGINT        NOT NULL REFERENCES tqm_sample_supplier (supplier_id),
    ref_name         VARCHAR(200)  NOT NULL DEFAULT '',
    ref_code         VARCHAR(60)   NOT NULL DEFAULT '',
    matching_product VARCHAR(200)  NOT NULL DEFAULT '',
    poy_kg           NUMERIC(18,6),
    qty_bobbin       INT           NOT NULL DEFAULT 0,
    sent_at          TIMESTAMPTZ   NOT NULL,
    sent_by          VARCHAR(64)   NOT NULL,
    accepted_at      TIMESTAMPTZ,
    accepted_by      VARCHAR(64),
    completed_at     TIMESTAMPTZ,
    completed_by     VARCHAR(64),
    note             VARCHAR(2000) NOT NULL DEFAULT '',
    CONSTRAINT uq_tqm_sample_lab_trial_no UNIQUE (trial_no),
    CONSTRAINT uq_tqm_sample_lab_trial_receipt_no UNIQUE (receipt_no),
    CONSTRAINT chk_tqm_sample_lab_trial_status CHECK (status IN ('SENT', 'ACCEPTED', 'DONE', 'CANCELLED')),
    CONSTRAINT chk_tqm_sample_lab_trial_qty_bobbin CHECK (qty_bobbin >= 0)
);
CREATE INDEX IF NOT EXISTS idx_tqm_sample_lab_trial_request ON tqm_sample_lab_trial (request_id);
-- One open trial per request (Decision 2).
CREATE UNIQUE INDEX IF NOT EXISTS uix_tqm_sample_lab_trial_open ON tqm_sample_lab_trial (request_id)
    WHERE status IN ('SENT', 'ACCEPTED');

CREATE TABLE IF NOT EXISTS tqm_sample_lab_result (
    variant_id   BIGSERIAL     PRIMARY KEY,
    trial_id     BIGINT        NOT NULL REFERENCES tqm_sample_lab_trial (trial_id) ON DELETE CASCADE,
    dev_no       VARCHAR(30)   NOT NULL,
    dev_name     VARCHAR(200)  NOT NULL DEFAULT '',
    shade_code   VARCHAR(60)   NOT NULL DEFAULT '',
    shade_name   VARCHAR(300)  NOT NULL DEFAULT '',
    dosing_range VARCHAR(100)  NOT NULL DEFAULT '',
    mb_ldr       VARCHAR(100)  NOT NULL DEFAULT '',
    tr_no        VARCHAR(60)   NOT NULL DEFAULT '',
    result       VARCHAR(6),
    notes        VARCHAR(2000) NOT NULL DEFAULT '',
    CONSTRAINT uq_tqm_sample_lab_result_dev_no UNIQUE (trial_id, dev_no) DEFERRABLE INITIALLY DEFERRED,
    CONSTRAINT chk_tqm_sample_lab_result_result CHECK (result IN ('OK', 'NOT_OK'))
);

ALTER TABLE tqm_sample_request DROP CONSTRAINT IF EXISTS fk_tqm_sample_request_source_variant;
ALTER TABLE tqm_sample_request ADD CONSTRAINT fk_tqm_sample_request_source_variant
    FOREIGN KEY (source_variant_id) REFERENCES tqm_sample_lab_result (variant_id);

COMMENT ON COLUMN tqm_sample_request.source_variant_id IS 'Lab variant of source_request_id (K1).';
COMMENT ON COLUMN tqm_sample_lab_trial.trial_no IS 'Letter-to-supplier number TQM/NNN/<roman month>/YYYY (TQM_SUPP), issued on send.';
COMMENT ON COLUMN tqm_sample_lab_trial.receipt_no IS 'Lab receipt number (TQM_RECV), issued on complete.';
COMMENT ON COLUMN tqm_sample_lab_result.shade_code IS 'Typed text; never written to cost_erp_shade (TQ-05).';
COMMENT ON COLUMN tqm_sample_lab_result.result IS 'NULL = not decided yet; a trial completes only when every variant has one.';
