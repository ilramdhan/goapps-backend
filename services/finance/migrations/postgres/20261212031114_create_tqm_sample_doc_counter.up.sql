-- Document-number counter for the TQM sample module (one row per kind + period).
CREATE TABLE IF NOT EXISTS tqm_sample_doc_counter (
    doc_kind   VARCHAR(20) NOT NULL,
    period_key INT         NOT NULL,
    last_no    INT         NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (doc_kind, period_key),
    CONSTRAINT chk_tqm_sample_doc_counter_kind CHECK (doc_kind IN ('MGT_PD', 'SMA', 'TQM_SUPP', 'TQM_RECV', 'TQM_MKT')),
    CONSTRAINT chk_tqm_sample_doc_counter_last_no CHECK (last_no >= 0)
);
