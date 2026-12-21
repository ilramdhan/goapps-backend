-- Seeds the KYP masters the real PDFs use beyond the K002 seed (PR #380 review): process types
-- CARPET_TWISTER and ASSEMBLY_WINDER, material type LOW_MELT_YARN. Without them staging/prod reject
-- any KYP that uses them (unknown master reference). Idempotent; existing rows are left alone.

INSERT INTO kyp_process_type (code, name, sort_order, created_by) VALUES
    ('CARPET_TWISTER',  'Carpet Twister',  160, 'seed'),
    ('ASSEMBLY_WINDER', 'Assembly Winder', 170, 'seed')
ON CONFLICT (code) DO NOTHING;

INSERT INTO kyp_material_type (code, name, sort_order, relevant_fields, created_by) VALUES
    ('LOW_MELT_YARN', 'LOW MELT YARN', 50,
     ARRAY['DENIER', 'FILAMENT', 'LUSTER', 'CROSS_SECTION', 'TRIAL_CODE', 'ITEM_CODE'], 'seed')
ON CONFLICT (code) DO NOTHING;
