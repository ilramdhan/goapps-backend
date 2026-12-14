-- TQM sample development request (Q012): header, COLOR detail, SAMPLE advice
-- header + items, status history. Numbers come from tqm_sample_doc_counter (20261212031114).

CREATE TABLE IF NOT EXISTS tqm_sample_request (
    request_id        BIGSERIAL    PRIMARY KEY,
    type              VARCHAR(10)  NOT NULL,
    request_no        VARCHAR(30),
    status            VARCHAR(20)  NOT NULL DEFAULT 'DRAFT',
    revision          INT          NOT NULL DEFAULT 0,
    customer_code     VARCHAR(50),
    customer_name     VARCHAR(200) NOT NULL,
    is_prospect       BOOLEAN      NOT NULL,
    parent_id         BIGINT       REFERENCES tqm_sample_request (request_id),
    source_request_id BIGINT       REFERENCES tqm_sample_request (request_id),
    source_variant_id BIGINT,
    requester_user_id VARCHAR(64)  NOT NULL,
    requester_name    VARCHAR(200) NOT NULL,
    approver_user_id  VARCHAR(64),
    approver_name     VARCHAR(200),
    submitted_at      TIMESTAMPTZ,
    decided_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by        VARCHAR(100) NOT NULL DEFAULT 'system',
    updated_at        TIMESTAMPTZ,
    updated_by        VARCHAR(100),
    CONSTRAINT uq_tqm_sample_request_no UNIQUE (request_no),
    CONSTRAINT chk_tqm_sample_request_type CHECK (type IN ('COLOR', 'SAMPLE')),
    CONSTRAINT chk_tqm_sample_request_status CHECK (status IN (
        'DRAFT', 'SUBMITTED', 'APPROVED', 'REJECTED', 'LAB_TRIAL', 'RESULT',
        'READY_TO_SEND', 'DESPATCHED', 'FEEDBACK', 'CLOSED', 'CANCELLED')),
    CONSTRAINT chk_tqm_sample_request_revision CHECK (revision >= 0),
    CONSTRAINT chk_tqm_sample_request_source_type CHECK (source_request_id IS NULL OR type = 'SAMPLE'),
    CONSTRAINT chk_tqm_sample_request_prospect CHECK (is_prospect = (customer_code IS NULL))
);
CREATE INDEX IF NOT EXISTS idx_tqm_sample_request_status_type ON tqm_sample_request (status, type);
CREATE INDEX IF NOT EXISTS idx_tqm_sample_request_requester ON tqm_sample_request (requester_user_id);

CREATE TABLE IF NOT EXISTS tqm_sample_request_color (
    request_id             BIGINT        PRIMARY KEY REFERENCES tqm_sample_request (request_id) ON DELETE CASCADE,
    product                VARCHAR(200)  NOT NULL DEFAULT '',
    sample_form            VARCHAR(30)   NOT NULL DEFAULT '',
    customer_polymer       VARCHAR(30)   NOT NULL DEFAULT '',
    mgt_polymer            VARCHAR(30)   NOT NULL DEFAULT '',
    customer_luster        VARCHAR(30)   NOT NULL DEFAULT '',
    mgt_luster             VARCHAR(30)   NOT NULL DEFAULT '',
    customer_cross_section VARCHAR(30)   NOT NULL DEFAULT '',
    mgt_cross_section      VARCHAR(30)   NOT NULL DEFAULT '',
    customer_denier        VARCHAR(50)   NOT NULL DEFAULT '',
    mgt_denier             VARCHAR(50)   NOT NULL DEFAULT '',
    customer_fastness      VARCHAR(30)   NOT NULL DEFAULT '',
    mgt_fastness           VARCHAR(30)   NOT NULL DEFAULT '',
    customer_end_use       VARCHAR(30)   NOT NULL DEFAULT '',
    mgt_end_use            VARCHAR(30)   NOT NULL DEFAULT '',
    customer_matching      VARCHAR(30)   NOT NULL DEFAULT '',
    mgt_matching           VARCHAR(30)   NOT NULL DEFAULT '',
    customer_light_source  VARCHAR(30)   NOT NULL DEFAULT '',
    mgt_light_source       VARCHAR(30)   NOT NULL DEFAULT '',
    customer_dosing        VARCHAR(50)   NOT NULL DEFAULT '',
    mgt_dosing             VARCHAR(50)   NOT NULL DEFAULT '',
    priority               VARCHAR(30)   NOT NULL DEFAULT '',
    reference              VARCHAR(500)  NOT NULL DEFAULT '',
    potential              VARCHAR(500)  NOT NULL DEFAULT '',
    notes                  VARCHAR(4000) NOT NULL DEFAULT '',
    shade_id               BIGINT        REFERENCES cost_erp_shade (ces_shade_id),
    shade_code             VARCHAR(60)   NOT NULL DEFAULT '',
    shade_name             VARCHAR(300)  NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS tqm_sample_request_advice (
    request_id              BIGINT        PRIMARY KEY REFERENCES tqm_sample_request (request_id) ON DELETE CASCADE,
    dept                    VARCHAR(30)   NOT NULL DEFAULT '',
    agent                   VARCHAR(200)  NOT NULL DEFAULT '',
    contact_person          VARCHAR(200)  NOT NULL DEFAULT '',
    country                 VARCHAR(100)  NOT NULL DEFAULT '',
    ship_address            VARCHAR(1000) NOT NULL DEFAULT '',
    send_reason             VARCHAR(30)   NOT NULL DEFAULT '',
    insurance_cost          NUMERIC(18,6),
    domestic_cost           NUMERIC(18,6),
    estimated_selling_price NUMERIC(18,6),
    total_invoice           NUMERIC(18,6) NOT NULL DEFAULT 0,
    remarks                 VARCHAR(4000) NOT NULL DEFAULT '',
    currency_code           VARCHAR(10)   NOT NULL DEFAULT 'USD'
);

CREATE TABLE IF NOT EXISTS tqm_sample_advice_item (
    item_id            BIGSERIAL     PRIMARY KEY,
    request_id         BIGINT        NOT NULL REFERENCES tqm_sample_request (request_id) ON DELETE CASCADE,
    line_no            INT           NOT NULL,
    product_name       VARCHAR(200)  NOT NULL,
    denier             VARCHAR(50)   NOT NULL DEFAULT '',
    filament           VARCHAR(50)   NOT NULL DEFAULT '',
    qty                NUMERIC(18,6),
    qty_uom            VARCHAR(20)   NOT NULL DEFAULT '',
    price              NUMERIC(18,6),
    hs_code            VARCHAR(30)   NOT NULL DEFAULT '',
    net_weight_kg      NUMERIC(18,6),
    shade_id           BIGINT        REFERENCES cost_erp_shade (ces_shade_id),
    shade_code         VARCHAR(60)   NOT NULL DEFAULT '',
    shade_name         VARCHAR(300)  NOT NULL DEFAULT '',
    notes              VARCHAR(2000) NOT NULL DEFAULT '',
    bws                VARCHAR(50)   NOT NULL DEFAULT '',
    contraction        VARCHAR(50)   NOT NULL DEFAULT '',
    elongation         VARCHAR(50)   NOT NULL DEFAULT '',
    entanglement       VARCHAR(50)   NOT NULL DEFAULT '',
    fiber_shrinkage    VARCHAR(50)   NOT NULL DEFAULT '',
    knot_retention_1st VARCHAR(50)   NOT NULL DEFAULT '',
    knot_retention_2nd VARCHAR(50)   NOT NULL DEFAULT '',
    modulus            VARCHAR(50)   NOT NULL DEFAULT '',
    opu                VARCHAR(50)   NOT NULL DEFAULT '',
    paper_tube         VARCHAR(50)   NOT NULL DEFAULT '',
    stability          VARCHAR(50)   NOT NULL DEFAULT '',
    tenacity           VARCHAR(50)   NOT NULL DEFAULT '',
    torque             VARCHAR(50)   NOT NULL DEFAULT '',
    total_recovery     VARCHAR(50)   NOT NULL DEFAULT '',
    twist_direction    VARCHAR(50)   NOT NULL DEFAULT '',
    twist_per_m        VARCHAR(50)   NOT NULL DEFAULT '',
    CONSTRAINT uq_tqm_sample_advice_item_line UNIQUE (request_id, line_no) DEFERRABLE INITIALLY DEFERRED
);

CREATE TABLE IF NOT EXISTS tqm_sample_request_history (
    history_id    BIGSERIAL     PRIMARY KEY,
    request_id    BIGINT        NOT NULL REFERENCES tqm_sample_request (request_id) ON DELETE CASCADE,
    action        VARCHAR(20)   NOT NULL,
    from_status   VARCHAR(20),
    to_status     VARCHAR(20)   NOT NULL,
    revision      INT           NOT NULL,
    actor_user_id VARCHAR(64)   NOT NULL,
    actor_name    VARCHAR(200)  NOT NULL,
    note          VARCHAR(2000) NOT NULL DEFAULT '',
    snapshot      JSONB,
    created_at    TIMESTAMPTZ   NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_tqm_sample_request_history_req ON tqm_sample_request_history (request_id, created_at);

COMMENT ON COLUMN tqm_sample_request.request_no IS 'System-issued on first submit (TQ-03), never reused; kept across revisions.';
COMMENT ON COLUMN tqm_sample_request.source_variant_id IS 'Lab variant of source_request_id (K1). No FK until phase 2.';
COMMENT ON COLUMN tqm_sample_request_advice.total_invoice IS 'Server-computed: sum(qty*price) rounded to the currency decimal_places (Decision 4).';
COMMENT ON COLUMN tqm_sample_request_history.snapshot IS 'REVISE only: JSON of the full request at the revision being closed.';
