ALTER TABLE tqm_sample_request DROP CONSTRAINT IF EXISTS fk_tqm_sample_request_source_variant;
DROP TABLE IF EXISTS tqm_sample_lab_result;
DROP TABLE IF EXISTS tqm_sample_lab_trial;
COMMENT ON COLUMN tqm_sample_request.source_variant_id IS 'Lab variant of source_request_id (K1). No FK until phase 2.';
