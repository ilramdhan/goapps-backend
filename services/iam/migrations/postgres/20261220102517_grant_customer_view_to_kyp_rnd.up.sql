-- K012 (KD-10): KYP_RND may list customers. The KYP editor's customer picker calls ListCustomers
-- (finance.master.customer.view); without this grant an R&D-only user gets 403. Idempotent.
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r
CROSS JOIN mst_permission p
WHERE r.role_code = 'KYP_RND'
    AND p.permission_code = 'finance.master.customer.view'
    AND r.is_active = true
    AND p.is_active = true
ON CONFLICT (role_id, permission_id) DO NOTHING;
