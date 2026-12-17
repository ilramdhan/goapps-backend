-- TQM Sample phase 2 (Q026): lab trial, shipment, attachment permissions; activate the
-- Lab Trial and Pengiriman menus that 20261214020738 seeded inactive.
--
-- Codes match the finance auth_interceptor map:
--   labtrial.{view,create,confirm,update,submit}  create = send, confirm = accept,
--                                                 update = save results, submit = complete
--   shipment.{view,create,update,send}            send = despatch
--   attachment.{view,create,delete}
-- Every action is already allowed by chk_permission_action. Every statement is idempotent.

-- 1. PERMISSIONS (12)
INSERT INTO mst_permission (permission_id, permission_code, permission_name, description, service_name, module_name, action_type, is_active, created_by)
SELECT gen_random_uuid(), 'finance.tqmsample.' || x.ecode || '.' || x.acode,
       x.alabel || ' TQM Sample ' || x.elabel, x.alabel || ' on TQM sample ' || x.elabel,
       'finance', 'tqmsample', x.acode, TRUE, 'seed'
FROM (VALUES
  ('labtrial',   'Lab Trial',  'view',    'View'),
  ('labtrial',   'Lab Trial',  'create',  'Send'),
  ('labtrial',   'Lab Trial',  'confirm', 'Accept'),
  ('labtrial',   'Lab Trial',  'update',  'Record Results'),
  ('labtrial',   'Lab Trial',  'submit',  'Complete'),
  ('shipment',   'Shipment',   'view',    'View'),
  ('shipment',   'Shipment',   'create',  'Create'),
  ('shipment',   'Shipment',   'update',  'Update'),
  ('shipment',   'Shipment',   'send',    'Despatch'),
  ('attachment', 'Attachment', 'view',    'View'),
  ('attachment', 'Attachment', 'create',  'Upload'),
  ('attachment', 'Attachment', 'delete',  'Delete')
) AS x(ecode, elabel, acode, alabel)
ON CONFLICT (permission_code) DO NOTHING;

-- 2. MENUS: activate Lab Trial and Pengiriman; gate them by their own view permission
UPDATE mst_menu SET is_active = TRUE, updated_by = 'seed', updated_at = NOW()
WHERE menu_code IN ('TQM_SAMPLE_LAB_TRIAL', 'TQM_SAMPLE_DESPATCH') AND is_active = FALSE;

DELETE FROM menu_permissions mp
USING mst_menu m, mst_permission p
WHERE mp.menu_id = m.menu_id AND mp.permission_id = p.permission_id
  AND m.menu_code IN ('TQM_SAMPLE_LAB_TRIAL', 'TQM_SAMPLE_DESPATCH')
  AND p.permission_code = 'finance.tqmsample.request.view';

INSERT INTO menu_permissions (menu_id, permission_id, assigned_by)
SELECT m.menu_id, p.permission_id, 'seed'
FROM mst_menu m JOIN mst_permission p ON p.is_active = TRUE
WHERE (m.menu_code, p.permission_code) IN (
  ('TQM_SAMPLE_LAB_TRIAL', 'finance.tqmsample.labtrial.view'),
  ('TQM_SAMPLE_DESPATCH',  'finance.tqmsample.shipment.view')
)
ON CONFLICT (menu_id, permission_id) DO NOTHING;

-- 3. BACKFILL permission.menu_id (attachments live on the request detail page)
UPDATE mst_permission p SET menu_id = m.menu_id, updated_by = 'seed', updated_at = NOW()
FROM mst_menu m
WHERE p.menu_id IS NULL
  AND ((m.menu_code = 'TQM_SAMPLE_LAB_TRIAL' AND p.permission_code LIKE 'finance.tqmsample.labtrial.%')
    OR (m.menu_code = 'TQM_SAMPLE_DESPATCH'  AND p.permission_code LIKE 'finance.tqmsample.shipment.%')
    OR (m.menu_code = 'TQM_SAMPLE_REQUEST'   AND p.permission_code LIKE 'finance.tqmsample.attachment.%'));

-- 4. ROLE DESCRIPTIONS: LAB and DESPATCH are no longer read-only
UPDATE mst_role SET description = 'Lab trial role', updated_by = 'seed', updated_at = NOW()
WHERE role_code = 'TQM_SAMPLE_LAB' AND description = 'Lab trial role (read-only until phase 2)';
UPDATE mst_role SET description = 'Despatch role', updated_by = 'seed', updated_at = NOW()
WHERE role_code = 'TQM_SAMPLE_DESPATCH' AND description = 'Despatch role (read-only until phase 2)';

-- 5. ROLE PERMISSIONS
-- 5a. SUPER_ADMIN and OFFICER: all 12
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r JOIN mst_permission p ON p.is_active = TRUE
WHERE r.is_active = TRUE AND r.role_code IN ('SUPER_ADMIN', 'TQM_SAMPLE_OFFICER')
  AND p.permission_code ~ '^finance\.tqmsample\.(labtrial|shipment|attachment)\.'
ON CONFLICT (role_id, permission_id) DO NOTHING;

-- 5b. per-role grants
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r JOIN mst_permission p ON p.is_active = TRUE
WHERE r.is_active = TRUE AND (r.role_code, p.permission_code) IN (
  ('TQM_SAMPLE_LAB',       'finance.tqmsample.labtrial.view'),
  ('TQM_SAMPLE_LAB',       'finance.tqmsample.labtrial.confirm'),
  ('TQM_SAMPLE_LAB',       'finance.tqmsample.labtrial.update'),
  ('TQM_SAMPLE_LAB',       'finance.tqmsample.labtrial.submit'),
  ('TQM_SAMPLE_LAB',       'finance.tqmsample.attachment.view'),
  ('TQM_SAMPLE_LAB',       'finance.tqmsample.attachment.create'),
  ('TQM_SAMPLE_DESPATCH',  'finance.tqmsample.shipment.view'),
  ('TQM_SAMPLE_DESPATCH',  'finance.tqmsample.shipment.update'),
  ('TQM_SAMPLE_DESPATCH',  'finance.tqmsample.shipment.send'),
  ('TQM_SAMPLE_DESPATCH',  'finance.tqmsample.attachment.view'),
  ('TQM_SAMPLE_REQUESTER', 'finance.tqmsample.labtrial.view'),
  ('TQM_SAMPLE_REQUESTER', 'finance.tqmsample.shipment.view'),
  ('TQM_SAMPLE_REQUESTER', 'finance.tqmsample.attachment.view'),
  ('TQM_SAMPLE_REQUESTER', 'finance.tqmsample.attachment.create'),
  ('TQM_SAMPLE_APPROVER',  'finance.tqmsample.labtrial.view'),
  ('TQM_SAMPLE_APPROVER',  'finance.tqmsample.shipment.view'),
  ('TQM_SAMPLE_APPROVER',  'finance.tqmsample.attachment.view'),
  ('TQM_SAMPLE_APPROVER',  'finance.tqmsample.attachment.create')
)
ON CONFLICT (role_id, permission_id) DO NOTHING;
