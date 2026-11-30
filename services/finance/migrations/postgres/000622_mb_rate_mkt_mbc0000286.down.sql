-- 000622 down — remove only what 000622 wrote (marker 'seed_mb_rate_mkt_000622').
BEGIN;

-- Values inserted by 000622 and not edited since. A pre-existing empty row that 000622 filled
-- is put back to empty text (cpp_one_value_chk needs exactly one non-NULL value column).
DELETE FROM cost_product_parameter
WHERE cpp_created_by = 'seed_mb_rate_mkt_000622'
  AND cpp_filled_by = 'seed_mb_rate_mkt_000622'
  AND cpp_value_numeric = 25.5355;

UPDATE cost_product_parameter
SET cpp_value_numeric = NULL, cpp_value_text = '', cpp_updated_at = NOW(), cpp_updated_by = 'revert_000622'
WHERE cpp_created_by <> 'seed_mb_rate_mkt_000622'
  AND cpp_filled_by = 'seed_mb_rate_mkt_000622'
  AND cpp_updated_by = 'seed_mb_rate_mkt_000622'
  AND cpp_value_numeric = 25.5355;

DELETE FROM cost_product_applicable_param
WHERE capp_created_by = 'seed_mb_rate_mkt_000622';

UPDATE mst_mb_spin
SET mbs_cost_rate_mkt = NULL, updated_at = NOW(), updated_by = 'revert_000622'
WHERE mbs_id = 'cd6d1913-e77d-4faa-bae1-5e8c474da77c'
  AND updated_by = 'seed_mb_rate_mkt_000622'
  AND mbs_cost_rate_mkt = 25.5355;

COMMIT;
