-- TQM sample shipment and despatch (Q022): the shipment of a request and its items.
-- shipment_no (TQM_MKT, TQ-03) is issued for COLOR only; courier, package and
-- weight columns stay NULL until the shipment is despatched.

CREATE TABLE IF NOT EXISTS tqm_sample_shipment (
    shipment_id       BIGSERIAL     PRIMARY KEY,
    -- ponytail: one shipment per request (Decision 4). A second send (shade card first,
    -- bobbin later) is a new request or a phase-3 change; drop this UNIQUE to allow several.
    request_id        BIGINT        NOT NULL REFERENCES tqm_sample_request (request_id),
    shipment_no       VARCHAR(30),
    status            VARCHAR(10)   NOT NULL DEFAULT 'READY',
    subject           VARCHAR(30)   NOT NULL DEFAULT '',
    recipient_user_id VARCHAR(64)   NOT NULL DEFAULT '',
    recipient_name    VARCHAR(200)  NOT NULL DEFAULT '',
    notes             VARCHAR(2000) NOT NULL DEFAULT '',
    courier           VARCHAR(30)   NOT NULL DEFAULT '',
    ship_address      VARCHAR(1000) NOT NULL DEFAULT '',
    package_count     INT,
    dimensions        VARCHAR(100)  NOT NULL DEFAULT '',
    gross_weight_kg   NUMERIC(18,6),
    rate_per_kg       NUMERIC(18,6),
    currency_code     VARCHAR(10)   NOT NULL DEFAULT 'IDR',
    despatch_date     DATE,
    despatched_by     VARCHAR(64),
    created_at        TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    created_by        VARCHAR(100)  NOT NULL DEFAULT 'system',
    updated_at        TIMESTAMPTZ,
    updated_by        VARCHAR(100),
    CONSTRAINT uq_tqm_sample_shipment_request UNIQUE (request_id),
    CONSTRAINT uq_tqm_sample_shipment_no UNIQUE (shipment_no),
    CONSTRAINT chk_tqm_sample_shipment_status CHECK (status IN ('READY', 'DESPATCHED')),
    CONSTRAINT chk_tqm_sample_shipment_package_count CHECK (package_count > 0),
    CONSTRAINT chk_tqm_sample_shipment_gross_weight CHECK (gross_weight_kg > 0),
    CONSTRAINT chk_tqm_sample_shipment_rate CHECK (rate_per_kg >= 0)
);
CREATE INDEX IF NOT EXISTS idx_tqm_sample_shipment_status ON tqm_sample_shipment (status);

-- Phase 3 feedback hangs off the item (Decision 5); item ids stay stable across edits.
CREATE TABLE IF NOT EXISTS tqm_sample_shipment_item (
    item_id        BIGSERIAL PRIMARY KEY,
    shipment_id    BIGINT    NOT NULL REFERENCES tqm_sample_shipment (shipment_id) ON DELETE CASCADE,
    variant_id     BIGINT    REFERENCES tqm_sample_lab_result (variant_id),
    advice_item_id BIGINT    REFERENCES tqm_sample_advice_item (item_id),
    CONSTRAINT chk_tqm_sample_shipment_item_ref CHECK (num_nonnulls(variant_id, advice_item_id) = 1),
    CONSTRAINT uq_tqm_sample_shipment_item_variant UNIQUE (shipment_id, variant_id),
    CONSTRAINT uq_tqm_sample_shipment_item_advice UNIQUE (shipment_id, advice_item_id)
);

COMMENT ON COLUMN tqm_sample_shipment.shipment_no IS 'Marketing number TQM/NNN/<roman month>/YYYY (TQM_MKT), COLOR only; NULL for SAMPLE.';
COMMENT ON COLUMN tqm_sample_shipment.rate_per_kg IS 'Despatch rate in currency_code; the despatch cost is not computed (Decision 8).';
COMMENT ON COLUMN tqm_sample_shipment_item.variant_id IS 'Lab variant (COLOR); exactly one of variant_id / advice_item_id is set.';
