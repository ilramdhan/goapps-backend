-- PPC MLR match screen (PL008): view/update permissions, the "MLR Match" menu under the
-- Production Plan root, and grants for SUPER_ADMIN and PPC. Codes match the ppc
-- rpcPermissions map: ListMlrEntries = view; PinMlrEntry / UnpinMlrEntry = update.
-- Both actions are already allowed by chk_permission_action. Every statement is idempotent.

-- 1. PERMISSIONS
INSERT INTO mst_permission (permission_id, permission_code, permission_name, description, service_name, module_name, action_type, is_active, created_by)
VALUES
  (gen_random_uuid(), 'ppc.plan.mlrmatch.view',   'View MLR Match',   'View MLR entries and their plan item match', 'ppc', 'plan', 'view',   TRUE, 'seed'),
  (gen_random_uuid(), 'ppc.plan.mlrmatch.update', 'Update MLR Match', 'Pin or unpin an MLR entry to a plan item',   'ppc', 'plan', 'update', TRUE, 'seed')
ON CONFLICT (permission_code) DO NOTHING;

-- 2. MENU (level 2 under the Production Plan root, after Daily Performance / Dashboards)
INSERT INTO mst_menu (menu_id, parent_id, menu_code, menu_title, menu_url, icon_name, service_name, menu_level, sort_order, is_visible, is_active, created_by)
SELECT gen_random_uuid(), p.menu_id, 'PPC_MLR_MATCH', 'MLR Match', '/production-plan/mlr-match', 'Link2', 'ppc', 2, 25, TRUE, TRUE, 'seed'
FROM mst_menu p WHERE p.menu_code = 'PPC'
ON CONFLICT (menu_code) DO NOTHING;

INSERT INTO menu_permissions (menu_id, permission_id, assigned_by)
SELECT m.menu_id, p.permission_id, 'seed'
FROM mst_menu m JOIN mst_permission p ON p.is_active = TRUE
WHERE m.menu_code = 'PPC_MLR_MATCH' AND p.permission_code = 'ppc.plan.mlrmatch.view'
ON CONFLICT (menu_id, permission_id) DO NOTHING;

-- 3. BACKFILL permission.menu_id
UPDATE mst_permission p SET menu_id = m.menu_id, updated_by = 'seed', updated_at = NOW()
FROM mst_menu m
WHERE m.menu_code = 'PPC_MLR_MATCH' AND p.menu_id IS NULL
  AND p.permission_code LIKE 'ppc.plan.mlrmatch.%';

-- 4. ROLE PERMISSIONS: SUPER_ADMIN and PPC (planning owner)
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r JOIN mst_permission p ON p.is_active = TRUE
WHERE r.is_active = TRUE AND r.role_code IN ('SUPER_ADMIN', 'PPC')
  AND p.permission_code LIKE 'ppc.plan.mlrmatch.%'
ON CONFLICT (role_id, permission_id) DO NOTHING;
