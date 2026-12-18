-- PPC MLR match (PL008) down: remove grants, menu links, the menu and the permissions (FK order).
DELETE FROM role_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission
  WHERE permission_code LIKE 'ppc.plan.mlrmatch.%');
DELETE FROM user_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission
  WHERE permission_code LIKE 'ppc.plan.mlrmatch.%');
DELETE FROM menu_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission
  WHERE permission_code LIKE 'ppc.plan.mlrmatch.%');
DELETE FROM mst_permission WHERE permission_code LIKE 'ppc.plan.mlrmatch.%';
DELETE FROM mst_menu WHERE menu_code = 'PPC_MLR_MATCH';
