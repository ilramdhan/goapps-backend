-- Removes the KYP permissions, menus and role of 20261220102516 (FK order: grants, menu links, permissions, menus, role).
DELETE FROM role_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission WHERE permission_code LIKE 'finance.kyp.%');
DELETE FROM role_permissions WHERE role_id IN (SELECT role_id FROM mst_role WHERE role_code = 'KYP_RND');
DELETE FROM user_roles WHERE role_id IN (SELECT role_id FROM mst_role WHERE role_code = 'KYP_RND');
DELETE FROM user_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission WHERE permission_code LIKE 'finance.kyp.%');
DELETE FROM menu_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission WHERE permission_code LIKE 'finance.kyp.%');
DELETE FROM menu_permissions WHERE menu_id IN (SELECT menu_id FROM mst_menu WHERE menu_code IN ('FINANCE_KYP', 'FINANCE_KYP_DOCUMENT', 'FINANCE_KYP_MASTER'));
DELETE FROM mst_permission WHERE permission_code LIKE 'finance.kyp.%';
DELETE FROM mst_menu WHERE menu_code IN ('FINANCE_KYP_DOCUMENT', 'FINANCE_KYP_MASTER');
DELETE FROM mst_menu WHERE menu_code = 'FINANCE_KYP';
DELETE FROM mst_role WHERE role_code = 'KYP_RND';
