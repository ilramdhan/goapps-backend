-- KYP (Know Your Product) module (K002, KD-09): role KYP_RND, finance.kyp.{document,master}.* permissions,
-- and the KYP menu under Finance.
--
-- PRD K9 / KD-09: only R&D (KYP_RND) creates, updates and deletes KYP documents and master data.
-- Every other active role gets view only (document + master). SUPER_ADMIN gets everything.
-- Release uses `update` (KD-03); print uses `view`. Menu ids are gen_random_uuid() (parents resolved
-- by menu_code). Every statement is idempotent.

-- 1. ROLE
INSERT INTO mst_role (role_id, role_code, role_name, description, is_system, is_active, created_by) VALUES
  (gen_random_uuid(), 'KYP_RND', 'KYP R&D', 'Creates, updates, releases and deletes KYP documents and KYP master data', FALSE, TRUE, 'seed')
ON CONFLICT (role_code) DO NOTHING;

-- 2. PERMISSIONS: 2 entities x 4 actions
INSERT INTO mst_permission (permission_id, permission_code, permission_name, description, service_name, module_name, action_type, is_active, created_by)
SELECT gen_random_uuid(), 'finance.kyp.' || e.code || '.' || a.code,
       a.label || ' KYP ' || e.label, a.label || ' on KYP ' || e.label,
       'finance', 'kyp', a.code, TRUE, 'seed'
FROM (VALUES ('document','Document'),('master','Master')) AS e(code, label)
CROSS JOIN (VALUES ('view','View'),('create','Create'),('update','Update'),('delete','Delete')) AS a(code, label)
ON CONFLICT (permission_code) DO NOTHING;

-- 3. MENUS: Finance > KYP (L2) > Dokumen, Master (L3)
INSERT INTO mst_menu (menu_id, parent_id, menu_code, menu_title, menu_url, icon_name, service_name, menu_level, sort_order, is_visible, is_active, created_by)
SELECT gen_random_uuid(), p.menu_id, 'FINANCE_KYP', 'KYP', NULL, 'FileText', 'finance', 2, 100, TRUE, TRUE, 'seed'
FROM mst_menu p WHERE p.menu_code = 'FINANCE'
ON CONFLICT (menu_code) DO NOTHING;

INSERT INTO mst_menu (menu_id, parent_id, menu_code, menu_title, menu_url, icon_name, service_name, menu_level, sort_order, is_visible, is_active, created_by)
SELECT gen_random_uuid(), p.menu_id, l.code, l.title, l.url, l.icon, 'finance', 3, l.sort_order, TRUE, TRUE, 'seed'
FROM mst_menu p
CROSS JOIN (VALUES
  ('FINANCE_KYP_DOCUMENT', 'KYP',    '/finance/kyp',        'ClipboardList', 10),
  ('FINANCE_KYP_MASTER',   'Master', '/finance/kyp/master', 'Database',      20)
) AS l(code, title, url, icon, sort_order)
WHERE p.menu_code = 'FINANCE_KYP'
ON CONFLICT (menu_code) DO NOTHING;

-- 4. MENU PERMISSIONS (view gates)
INSERT INTO menu_permissions (menu_id, permission_id, assigned_by)
SELECT m.menu_id, p.permission_id, 'seed'
FROM mst_menu m JOIN mst_permission p ON p.is_active = TRUE
WHERE (m.menu_code, p.permission_code) IN (
  ('FINANCE_KYP',          'finance.kyp.document.view'),
  ('FINANCE_KYP_DOCUMENT', 'finance.kyp.document.view'),
  ('FINANCE_KYP_MASTER',   'finance.kyp.master.view')
)
ON CONFLICT (menu_id, permission_id) DO NOTHING;

-- 5. BACKFILL permission.menu_id
UPDATE mst_permission p SET menu_id = m.menu_id, updated_by = 'seed', updated_at = NOW()
FROM mst_menu m
WHERE m.menu_code = 'FINANCE_KYP_DOCUMENT' AND p.menu_id IS NULL
  AND p.permission_code LIKE 'finance.kyp.document.%';
UPDATE mst_permission p SET menu_id = m.menu_id, updated_by = 'seed', updated_at = NOW()
FROM mst_menu m
WHERE m.menu_code = 'FINANCE_KYP_MASTER' AND p.menu_id IS NULL
  AND p.permission_code LIKE 'finance.kyp.master.%';

-- 6. ROLE PERMISSIONS
-- 6a. SUPER_ADMIN and KYP_RND: all KYP permissions
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r JOIN mst_permission p ON TRUE
WHERE r.role_code IN ('SUPER_ADMIN', 'KYP_RND') AND r.is_active = TRUE AND p.is_active = TRUE
  AND p.permission_code LIKE 'finance.kyp.%'
ON CONFLICT (role_id, permission_id) DO NOTHING;

-- 6b. every other active role: view only (document + master)
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r JOIN mst_permission p ON p.is_active = TRUE
WHERE r.is_active = TRUE AND r.role_code NOT IN ('SUPER_ADMIN', 'KYP_RND')
  AND p.permission_code IN ('finance.kyp.document.view', 'finance.kyp.master.view')
ON CONFLICT (role_id, permission_id) DO NOTHING;
