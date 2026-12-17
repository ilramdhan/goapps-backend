-- TQM sample attachments (Q027): lab photos and PDFs on a request, optionally tied to one lab variant.
-- The file lives in object storage under storage_key; this table holds the metadata.

CREATE TABLE IF NOT EXISTS tqm_sample_attachment (
    attachment_id BIGSERIAL    PRIMARY KEY,
    request_id    BIGINT       NOT NULL REFERENCES tqm_sample_request (request_id) ON DELETE CASCADE,
    -- SET NULL: a retried save replaces variants; the file then stays on the request.
    variant_id    BIGINT       REFERENCES tqm_sample_lab_result (variant_id) ON DELETE SET NULL,
    filename      VARCHAR(255) NOT NULL,
    mime_type     VARCHAR(100) NOT NULL,
    size_bytes    BIGINT       NOT NULL,
    storage_key   VARCHAR(500) NOT NULL,
    uploaded_by   VARCHAR(64)  NOT NULL,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_tqm_sample_attachment_key UNIQUE (storage_key),
    CONSTRAINT chk_tqm_sample_attachment_size CHECK (size_bytes BETWEEN 1 AND 10485760)
);
CREATE INDEX IF NOT EXISTS idx_tqm_sample_attachment_request ON tqm_sample_attachment (request_id);
CREATE INDEX IF NOT EXISTS idx_tqm_sample_attachment_variant ON tqm_sample_attachment (variant_id) WHERE variant_id IS NOT NULL;

COMMENT ON COLUMN tqm_sample_attachment.variant_id IS 'Lab variant the file shows; NULL = request-level.';
