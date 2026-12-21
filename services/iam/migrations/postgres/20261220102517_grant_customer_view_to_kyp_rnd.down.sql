-- Revokes only the K012 grant (finance.master.customer.view) from KYP_RND; role and permission stay.
DELETE FROM role_permissions
WHERE role_id IN (SELECT role_id FROM mst_role WHERE role_code = 'KYP_RND')
  AND permission_id IN (SELECT permission_id FROM mst_permission WHERE permission_code = 'finance.master.customer.view');
