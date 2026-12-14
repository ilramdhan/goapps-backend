-- TQM sample master data (Q010): lookups, base colors, color master, suppliers.

CREATE TABLE IF NOT EXISTS tqm_sample_lookup (
    lookup_id      BIGSERIAL    PRIMARY KEY,
    category       VARCHAR(30)  NOT NULL,
    code           VARCHAR(30)  NOT NULL,
    name           VARCHAR(100) NOT NULL,
    sort_order     INT          NOT NULL DEFAULT 0,
    decimal_places SMALLINT,
    is_active      BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by     VARCHAR(100) NOT NULL DEFAULT 'system',
    updated_at     TIMESTAMPTZ,
    updated_by     VARCHAR(100),
    CONSTRAINT uq_tqm_sample_lookup UNIQUE (category, code),
    CONSTRAINT chk_tqm_sample_lookup_category CHECK (category IN (
        'SAMPLE_FORM', 'POLYMER', 'LUSTER', 'CROSS_SECTION', 'FASTNESS', 'END_USE', 'MATCHING',
        'LIGHT_SOURCE', 'SEND_SUBJECT', 'FB_STATUS', 'COMMERCIAL_STATUS', 'COURIER', 'SEND_REASON', 'CURRENCY')),
    CONSTRAINT chk_tqm_sample_lookup_decimals_currency CHECK ((category = 'CURRENCY') = (decimal_places IS NOT NULL)),
    CONSTRAINT chk_tqm_sample_lookup_decimals_range CHECK (decimal_places BETWEEN 0 AND 6)
);

-- Default currency so it exists before the legacy import (Q011).
INSERT INTO tqm_sample_lookup (category, code, name, decimal_places)
VALUES ('CURRENCY', 'USD', 'US Dollar', 2)
ON CONFLICT DO NOTHING;

CREATE TABLE IF NOT EXISTS tqm_sample_base_color (
    base_color_id BIGSERIAL    PRIMARY KEY,
    code          VARCHAR(20)  NOT NULL,
    name          VARCHAR(100) NOT NULL,
    last_seq      INT          NOT NULL DEFAULT 0,
    is_active     BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by    VARCHAR(100) NOT NULL DEFAULT 'system',
    updated_at    TIMESTAMPTZ,
    updated_by    VARCHAR(100),
    CONSTRAINT uq_tqm_sample_base_color_code UNIQUE (code),
    CONSTRAINT chk_tqm_sample_base_color_seq CHECK (last_seq BETWEEN 0 AND 999)
);

CREATE TABLE IF NOT EXISTS tqm_sample_color (
    color_id      BIGSERIAL    PRIMARY KEY,
    base_color_id BIGINT       NOT NULL REFERENCES tqm_sample_base_color (base_color_id),
    color_code    VARCHAR(30)  NOT NULL,
    name          VARCHAR(100) NOT NULL,
    is_active     BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by    VARCHAR(100) NOT NULL DEFAULT 'system',
    updated_at    TIMESTAMPTZ,
    updated_by    VARCHAR(100),
    CONSTRAINT uq_tqm_sample_color_code UNIQUE (color_code)
);
CREATE INDEX IF NOT EXISTS idx_tqm_sample_color_base ON tqm_sample_color (base_color_id);

CREATE TABLE IF NOT EXISTS tqm_sample_supplier (
    supplier_id BIGSERIAL    PRIMARY KEY,
    code        VARCHAR(30)  NOT NULL,
    name        VARCHAR(200) NOT NULL,
    is_internal BOOLEAN      NOT NULL DEFAULT FALSE,
    is_active   BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by  VARCHAR(100) NOT NULL DEFAULT 'system',
    updated_at  TIMESTAMPTZ,
    updated_by  VARCHAR(100),
    CONSTRAINT uq_tqm_sample_supplier_code UNIQUE (code)
);

COMMENT ON COLUMN tqm_sample_base_color.last_seq IS 'Last issued color sequence; CreateNext increments it atomically (never MAX()+1).';
