-- Finance customer master (Q004). SYNC-SOURCED from Oracle MGTDAT.OM_CUSTOMER (read-only SELECT).
-- Columns ported from ppc 000036; constraint/index names prefixed to be unique in finance_db.
-- String columns are TEXT on purpose: Oracle values have overflowed VARCHAR before.
CREATE TABLE IF NOT EXISTS mst_customer (
    customer_id          BIGSERIAL    PRIMARY KEY,
    customer_code        TEXT         NOT NULL,   -- OM_CUSTOMER.CUST_CODE (natural key)
    customer_name        TEXT         NOT NULL,   -- OM_CUSTOMER.CUST_NAME
    customer_short_name  TEXT,                    -- OM_CUSTOMER.CUST_SHORT_NAME
    customer_tax_no      TEXT,                    -- OM_CUSTOMER.CUST_TAX_REGN_NO (NPWP)
    customer_parent_code TEXT,                    -- OM_CUSTOMER.CUST_PARENT_CODE (group head)
    customer_is_active   BOOLEAN      NOT NULL DEFAULT TRUE,  -- NOT CUST_FRZ_FLAG_NUM
    customer_source      VARCHAR(10)  NOT NULL DEFAULT 'ORACLE', -- ORACLE / MANUAL
    source_created_at    TIMESTAMPTZ,             -- OM_CUSTOMER.CUST_CR_DT
    source_updated_at    TIMESTAMPTZ,             -- OM_CUSTOMER.CUST_UPD_DT
    synced_at            TIMESTAMPTZ,             -- last successful Oracle sync
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by           VARCHAR(100) NOT NULL DEFAULT 'system',
    updated_at           TIMESTAMPTZ,
    updated_by           VARCHAR(100),
    CONSTRAINT uq_mst_customer_code UNIQUE (customer_code),
    CONSTRAINT chk_mst_customer_source CHECK (customer_source IN ('ORACLE', 'MANUAL'))
);

CREATE INDEX IF NOT EXISTS idx_mst_customer_code_lower ON mst_customer (LOWER(customer_code));
CREATE INDEX IF NOT EXISTS idx_mst_customer_name_lower ON mst_customer (LOWER(customer_name));
CREATE INDEX IF NOT EXISTS idx_mst_customer_is_active ON mst_customer (customer_is_active);

COMMENT ON TABLE mst_customer IS 'Finance customer master, synced read-only from Oracle MGTDAT.OM_CUSTOMER.';
COMMENT ON COLUMN mst_customer.customer_source IS 'ORACLE = created by sync; MANUAL = hand-created and never overwritten by sync.';
COMMENT ON COLUMN mst_customer.customer_is_active IS 'Derived from OM_CUSTOMER.CUST_FRZ_FLAG_NUM (1 = frozen -> inactive).';
