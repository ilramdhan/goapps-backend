-- 000621 down — remove only the CAPP rows seeded by 000621 (marker).
BEGIN;

DELETE FROM cost_product_applicable_param
WHERE capp_created_by = 'seed_rp_dozing_capp_000621';

COMMIT;
