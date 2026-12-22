-- Seeds the KYP process types ATY and DTY (texturing steps). All 10 real PDFs use them, but K002 only
-- seeded ATY/DTY as material types, so without this staging/prod reject those KYP (unknown master
-- reference). Idempotent; existing rows (e.g. created through the master UI) are left alone.

INSERT INTO kyp_process_type (code, name, sort_order, created_by) VALUES
    ('ATY', 'ATY (Air Texturing)', 180, 'seed'),
    ('DTY', 'DTY (Texturing)',     190, 'seed')
ON CONFLICT (code) DO NOTHING;
