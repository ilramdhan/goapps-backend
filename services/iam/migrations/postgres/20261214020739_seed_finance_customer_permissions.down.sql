-- IAM 000103 rollback: finance customer menu + permissions.
-- Order matters: mst_permission.menu_id REFERENCES mst_menu (no ON DELETE action, 000065),
-- so the permissions must go before the menu.
DELETE FROM role_permissions
WHERE permission_id IN (SELECT permission_id FROM mst_permission WHERE permission_code LIKE 'finance.master.customer.%');
DELETE FROM menu_permissions WHERE menu_id = '00000000-0000-0000-0003-000000000061';
DELETE FROM mst_permission WHERE permission_code LIKE 'finance.master.customer.%';
DELETE FROM mst_menu WHERE menu_code = 'FINANCE_CUSTOMER';
