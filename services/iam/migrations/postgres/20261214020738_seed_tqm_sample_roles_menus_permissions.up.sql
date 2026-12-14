-- IAM Service Database Migrations
-- 000102: TQM Sample module — 6 roles, finance.tqmsample.* permissions, TQM menu tree.
--
-- Permission code {service}.{module}.{entity}.{action}: finance.tqmsample.<entity>.<action>.
-- Entities match the finance auth_interceptor map (lookup, color, basecolor, supplier, request).
-- chk_permission_action widened from 43 (000094) to 44 values: + revise.
-- Menu ids are gen_random_uuid() (parents resolved by menu_code) so they cannot collide
-- with UUID blocks claimed on other branches. Every statement is idempotent.

-- 0. EXTEND chk_permission_action (43 values of 000094 + revise)
ALTER TABLE mst_permission DROP CONSTRAINT IF EXISTS chk_permission_action;
ALTER TABLE mst_permission ADD CONSTRAINT chk_permission_action
  CHECK (action_type IN (
    'view','create','update','delete','export','import','submit','approve','release','bypass',
    'recalculate','assign','resolve','reject','duplicate','remove','lock','unlock','unlockoverride',
    'reassign','send','read','trigger','cancel','schedule','verify','override','review','reopen','confirm',
    'validate','unapprove','revoke','preview','execute','sync','unrevoke','bulkunvalidate','bulksubmit','bulkvalidate',
    'push','valuate','restore',
    'revise'
  ));

-- 1. ROLES
INSERT INTO mst_role (role_id, role_code, role_name, description, is_system, is_active, created_by) VALUES
  (gen_random_uuid(), 'TQM_SAMPLE_REQUESTER', 'TQM Sample Requester', 'Creates, submits, cancels, duplicates and revises own sample requests', FALSE, TRUE, 'seed'),
  (gen_random_uuid(), 'TQM_SAMPLE_OFFICER',   'TQM Sample Officer',   'Requester abilities plus request export', FALSE, TRUE, 'seed'),
  (gen_random_uuid(), 'TQM_SAMPLE_LAB',       'TQM Sample Lab',       'Lab trial role (read-only until phase 2)', FALSE, TRUE, 'seed'),
  (gen_random_uuid(), 'TQM_SAMPLE_APPROVER',  'TQM Sample Approver',  'Approves or rejects submitted sample requests', FALSE, TRUE, 'seed'),
  (gen_random_uuid(), 'TQM_SAMPLE_DESPATCH',  'TQM Sample Despatch',  'Despatch role (read-only until phase 2)', FALSE, TRUE, 'seed'),
  (gen_random_uuid(), 'TQM_SAMPLE_ADMIN',     'TQM Sample Admin',     'Manages TQM sample master data', FALSE, TRUE, 'seed')
ON CONFLICT (role_code) DO NOTHING;

-- 2. PERMISSIONS
-- 2a. masters: 4 entities x 6 actions
INSERT INTO mst_permission (permission_id, permission_code, permission_name, description, service_name, module_name, action_type, is_active, created_by)
SELECT gen_random_uuid(), 'finance.tqmsample.' || e.code || '.' || a.code,
       a.label || ' TQM Sample ' || e.label, a.label || ' on TQM sample ' || e.label,
       'finance', 'tqmsample', a.code, TRUE, 'seed'
FROM (VALUES ('lookup','Lookup'),('color','Color'),('basecolor','Base Color'),('supplier','Supplier')) AS e(code, label)
CROSS JOIN (VALUES ('view','View'),('create','Create'),('update','Update'),('delete','Delete'),('import','Import'),('export','Export')) AS a(code, label)
ON CONFLICT (permission_code) DO NOTHING;

-- 2b. request: 10 actions
INSERT INTO mst_permission (permission_id, permission_code, permission_name, description, service_name, module_name, action_type, is_active, created_by)
SELECT gen_random_uuid(), 'finance.tqmsample.request.' || a.code,
       a.label || ' TQM Sample Request', a.label || ' on TQM sample request',
       'finance', 'tqmsample', a.code, TRUE, 'seed'
FROM (VALUES ('view','View'),('create','Create'),('update','Update'),('submit','Submit'),('approve','Approve'),
             ('reject','Reject'),('revise','Revise'),('cancel','Cancel'),('duplicate','Duplicate'),('export','Export')) AS a(code, label)
ON CONFLICT (permission_code) DO NOTHING;

-- 3. MENUS: TQM (L1) > Sample (L2) > 6 leaves (L3)
INSERT INTO mst_menu (menu_id, parent_id, menu_code, menu_title, menu_url, icon_name, service_name, menu_level, sort_order, is_visible, is_active, created_by)
VALUES (gen_random_uuid(), NULL, 'TQM', 'TQM', NULL, 'FlaskConical', 'finance', 1, 80, TRUE, TRUE, 'seed')
ON CONFLICT (menu_code) DO NOTHING;

INSERT INTO mst_menu (menu_id, parent_id, menu_code, menu_title, menu_url, icon_name, service_name, menu_level, sort_order, is_visible, is_active, created_by)
SELECT gen_random_uuid(), p.menu_id, 'TQM_SAMPLE', 'Sample', NULL, 'TestTubes', 'finance', 2, 10, TRUE, TRUE, 'seed'
FROM mst_menu p WHERE p.menu_code = 'TQM'
ON CONFLICT (menu_code) DO NOTHING;

INSERT INTO mst_menu (menu_id, parent_id, menu_code, menu_title, menu_url, icon_name, service_name, menu_level, sort_order, is_visible, is_active, created_by)
SELECT gen_random_uuid(), p.menu_id, l.code, l.title, l.url, l.icon, 'finance', 3, l.sort_order, TRUE, l.active, 'seed'
FROM mst_menu p
CROSS JOIN (VALUES
  ('TQM_SAMPLE_MASTER',    'Master',     '/tqm/sample/master',    'Database',    10, TRUE),
  ('TQM_SAMPLE_REQUEST',   'Permintaan', '/tqm/sample/requests',  'ClipboardList', 20, TRUE),
  ('TQM_SAMPLE_LAB_TRIAL', 'Lab Trial',  '/tqm/sample/lab-trials','Beaker',      30, FALSE),
  ('TQM_SAMPLE_DESPATCH',  'Pengiriman', '/tqm/sample/despatch',  'Truck',       40, FALSE),
  ('TQM_SAMPLE_FEEDBACK',  'Feedback',   '/tqm/sample/feedback',  'MessageSquare', 50, FALSE),
  ('TQM_SAMPLE_REPORT',    'Laporan',    '/tqm/sample/reports',   'BarChart3',   60, FALSE)
) AS l(code, title, url, icon, sort_order, active)
WHERE p.menu_code = 'TQM_SAMPLE'
ON CONFLICT (menu_code) DO NOTHING;

-- 4. MENU PERMISSIONS (view gates; users without these see no TQM menu)
INSERT INTO menu_permissions (menu_id, permission_id, assigned_by)
SELECT m.menu_id, p.permission_id, 'seed'
FROM mst_menu m JOIN mst_permission p ON p.is_active = TRUE
WHERE (m.menu_code, p.permission_code) IN (
  ('TQM',                 'finance.tqmsample.request.view'),
  ('TQM_SAMPLE',          'finance.tqmsample.request.view'),
  ('TQM_SAMPLE_MASTER',   'finance.tqmsample.lookup.view'),
  ('TQM_SAMPLE_REQUEST',  'finance.tqmsample.request.view'),
  ('TQM_SAMPLE_LAB_TRIAL','finance.tqmsample.request.view'),
  ('TQM_SAMPLE_DESPATCH', 'finance.tqmsample.request.view'),
  ('TQM_SAMPLE_FEEDBACK', 'finance.tqmsample.request.view'),
  ('TQM_SAMPLE_REPORT',   'finance.tqmsample.request.view')
)
ON CONFLICT (menu_id, permission_id) DO NOTHING;

-- 5. BACKFILL permission.menu_id (convention of 000066 / 000094)
UPDATE mst_permission p SET menu_id = m.menu_id, updated_by = 'seed', updated_at = NOW()
FROM mst_menu m
WHERE m.menu_code = 'TQM_SAMPLE_MASTER' AND p.menu_id IS NULL
  AND p.permission_code ~ '^finance\.tqmsample\.(lookup|color|basecolor|supplier)\.';
UPDATE mst_permission p SET menu_id = m.menu_id, updated_by = 'seed', updated_at = NOW()
FROM mst_menu m
WHERE m.menu_code = 'TQM_SAMPLE_REQUEST' AND p.menu_id IS NULL
  AND p.permission_code LIKE 'finance.tqmsample.request.%';

-- 6. ROLE PERMISSIONS
-- 6a. SUPER_ADMIN: everything (000090 convention)
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r JOIN mst_permission p ON TRUE
WHERE r.role_code = 'SUPER_ADMIN' AND r.is_active = TRUE AND p.is_active = TRUE
  AND p.permission_code LIKE 'finance.tqmsample.%'
ON CONFLICT (role_id, permission_id) DO NOTHING;

-- 6b. request.* grants per role
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r JOIN mst_permission p ON p.is_active = TRUE
WHERE r.is_active = TRUE AND (r.role_code, p.permission_code) IN (
  ('TQM_SAMPLE_ADMIN',    'finance.tqmsample.request.view'),
  ('TQM_SAMPLE_LAB',      'finance.tqmsample.request.view'),
  ('TQM_SAMPLE_DESPATCH', 'finance.tqmsample.request.view'),
  ('TQM_SAMPLE_APPROVER', 'finance.tqmsample.request.view'),
  ('TQM_SAMPLE_APPROVER', 'finance.tqmsample.request.approve'),
  ('TQM_SAMPLE_APPROVER', 'finance.tqmsample.request.reject'),
  ('TQM_SAMPLE_REQUESTER','finance.tqmsample.request.view'),
  ('TQM_SAMPLE_REQUESTER','finance.tqmsample.request.create'),
  ('TQM_SAMPLE_REQUESTER','finance.tqmsample.request.update'),
  ('TQM_SAMPLE_REQUESTER','finance.tqmsample.request.submit'),
  ('TQM_SAMPLE_REQUESTER','finance.tqmsample.request.cancel'),
  ('TQM_SAMPLE_REQUESTER','finance.tqmsample.request.duplicate'),
  ('TQM_SAMPLE_REQUESTER','finance.tqmsample.request.revise'),
  ('TQM_SAMPLE_OFFICER',  'finance.tqmsample.request.view'),
  ('TQM_SAMPLE_OFFICER',  'finance.tqmsample.request.create'),
  ('TQM_SAMPLE_OFFICER',  'finance.tqmsample.request.update'),
  ('TQM_SAMPLE_OFFICER',  'finance.tqmsample.request.submit'),
  ('TQM_SAMPLE_OFFICER',  'finance.tqmsample.request.cancel'),
  ('TQM_SAMPLE_OFFICER',  'finance.tqmsample.request.duplicate'),
  ('TQM_SAMPLE_OFFICER',  'finance.tqmsample.request.revise'),
  ('TQM_SAMPLE_OFFICER',  'finance.tqmsample.request.export')
)
ON CONFLICT (role_id, permission_id) DO NOTHING;

-- 6c. master grants: ADMIN all actions; REQUESTER/OFFICER/LAB/DESPATCH view only
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r JOIN mst_permission p ON p.is_active = TRUE
WHERE r.is_active = TRUE
  AND p.permission_code ~ '^finance\.tqmsample\.(lookup|color|basecolor|supplier)\.'
  AND (r.role_code = 'TQM_SAMPLE_ADMIN'
       OR (r.role_code IN ('TQM_SAMPLE_REQUESTER','TQM_SAMPLE_OFFICER','TQM_SAMPLE_LAB','TQM_SAMPLE_DESPATCH')
           AND p.action_type = 'view'))
ON CONFLICT (role_id, permission_id) DO NOTHING;
