-- TQM Sample phase 2 down: remove the 12 labtrial/shipment/attachment permissions
-- (FK order: grants, then menu links, then permissions) and restore the
-- 20261214020738 state of the Lab Trial and Pengiriman menus and role descriptions.
DELETE FROM role_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission
  WHERE permission_code ~ '^finance\.tqmsample\.(labtrial|shipment|attachment)\.');
DELETE FROM user_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission
  WHERE permission_code ~ '^finance\.tqmsample\.(labtrial|shipment|attachment)\.');
DELETE FROM menu_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission
  WHERE permission_code ~ '^finance\.tqmsample\.(labtrial|shipment|attachment)\.');
DELETE FROM mst_permission WHERE permission_code ~ '^finance\.tqmsample\.(labtrial|shipment|attachment)\.';

UPDATE mst_menu SET is_active = FALSE, updated_by = 'seed', updated_at = NOW()
WHERE menu_code IN ('TQM_SAMPLE_LAB_TRIAL', 'TQM_SAMPLE_DESPATCH') AND is_active = TRUE;

INSERT INTO menu_permissions (menu_id, permission_id, assigned_by)
SELECT m.menu_id, p.permission_id, 'seed'
FROM mst_menu m JOIN mst_permission p ON p.permission_code = 'finance.tqmsample.request.view'
WHERE m.menu_code IN ('TQM_SAMPLE_LAB_TRIAL', 'TQM_SAMPLE_DESPATCH')
ON CONFLICT (menu_id, permission_id) DO NOTHING;

UPDATE mst_role SET description = 'Lab trial role (read-only until phase 2)', updated_by = 'seed', updated_at = NOW()
WHERE role_code = 'TQM_SAMPLE_LAB' AND description = 'Lab trial role';
UPDATE mst_role SET description = 'Despatch role (read-only until phase 2)', updated_by = 'seed', updated_at = NOW()
WHERE role_code = 'TQM_SAMPLE_DESPATCH' AND description = 'Despatch role';
