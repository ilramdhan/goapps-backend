-- COSTADM may edit MB spins (finance.yarnmaster.mbspin.update) but could not run the LDR
-- calculator or list the affected products, both used by the MB Spin form when
-- denier/filament change. Both permissions are read-only. Idempotent.
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r
CROSS JOIN mst_permission p
WHERE r.role_code = 'COSTADM'
    AND p.permission_code IN ('finance.mb.dozing.calculate', 'finance.mb.dozing.preview')
    AND r.is_active = true
    AND p.is_active = true
ON CONFLICT (role_id, permission_id) DO NOTHING;
