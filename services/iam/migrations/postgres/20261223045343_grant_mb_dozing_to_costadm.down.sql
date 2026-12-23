-- Revokes only the two MB dozing grants from COSTADM; role and permissions stay.
DELETE FROM role_permissions
WHERE role_id IN (SELECT role_id FROM mst_role WHERE role_code = 'COSTADM')
  AND permission_id IN (SELECT permission_id FROM mst_permission
                        WHERE permission_code IN ('finance.mb.dozing.calculate', 'finance.mb.dozing.preview'));
