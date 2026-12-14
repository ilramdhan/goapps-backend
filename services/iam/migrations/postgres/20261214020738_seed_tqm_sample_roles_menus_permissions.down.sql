-- 000102 down: remove TQM Sample permissions, menus, roles; restore 000094's 43-value constraint.
-- Permissions must be deleted BEFORE the constraint is re-added (no row may carry 'revise').
DELETE FROM role_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission WHERE permission_code LIKE 'finance.tqmsample.%');
DELETE FROM role_permissions WHERE role_id IN (SELECT role_id FROM mst_role WHERE role_code LIKE 'TQM\_SAMPLE\_%');
DELETE FROM user_roles WHERE role_id IN (SELECT role_id FROM mst_role WHERE role_code LIKE 'TQM\_SAMPLE\_%');
DELETE FROM user_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission WHERE permission_code LIKE 'finance.tqmsample.%');
DELETE FROM menu_permissions WHERE permission_id IN (SELECT permission_id FROM mst_permission WHERE permission_code LIKE 'finance.tqmsample.%');
DELETE FROM menu_permissions WHERE menu_id IN (SELECT menu_id FROM mst_menu WHERE menu_code = 'TQM' OR menu_code LIKE 'TQM\_SAMPLE%');
DELETE FROM mst_permission WHERE permission_code LIKE 'finance.tqmsample.%';
DELETE FROM mst_menu WHERE menu_code LIKE 'TQM\_SAMPLE\_%';
DELETE FROM mst_menu WHERE menu_code = 'TQM_SAMPLE';
DELETE FROM mst_menu WHERE menu_code = 'TQM';
DELETE FROM mst_role WHERE role_code LIKE 'TQM\_SAMPLE\_%';

ALTER TABLE mst_permission DROP CONSTRAINT IF EXISTS chk_permission_action;
ALTER TABLE mst_permission ADD CONSTRAINT chk_permission_action
  CHECK (action_type IN (
    'view','create','update','delete','export','import','submit','approve','release','bypass',
    'recalculate','assign','resolve','reject','duplicate','remove','lock','unlock','unlockoverride',
    'reassign','send','read','trigger','cancel','schedule','verify','override','review','reopen','confirm',
    'validate','unapprove','revoke','preview','execute','sync','unrevoke','bulkunvalidate','bulksubmit','bulkvalidate',
    'push','valuate','restore'
  ));
