-- IAM 000103: Finance customer master (Q004) menu + finance.master.customer.* permissions.
-- Mirrors 000089 (shade). Idempotent; no DDL (all 5 action types already whitelisted).
-- 'delete' guards DeactivateCustomer (soft deactivate); 'sync' guards the Oracle pull (read-only).

INSERT INTO mst_permission (permission_id, permission_code, permission_name, description, service_name, module_name, action_type, is_active, created_by)
VALUES
    (gen_random_uuid(), 'finance.master.customer.view',   'View Customers',      'View customer master list and details',                'finance', 'master', 'view',   true, 'seed'),
    (gen_random_uuid(), 'finance.master.customer.create', 'Create Customer',     'Create a new customer in the customer master',         'finance', 'master', 'create', true, 'seed'),
    (gen_random_uuid(), 'finance.master.customer.update', 'Update Customer',     'Update an existing customer in the customer master',   'finance', 'master', 'update', true, 'seed'),
    (gen_random_uuid(), 'finance.master.customer.delete', 'Deactivate Customer', 'Deactivate (soft) a customer in the customer master',  'finance', 'master', 'delete', true, 'seed'),
    (gen_random_uuid(), 'finance.master.customer.sync',   'Sync Customers',      'Sync customer master from Oracle MGTDAT (read-only)',  'finance', 'master', 'sync',   true, 'seed')
ON CONFLICT (permission_code) DO NOTHING;

-- Finance > Master (parent 0002-...02), sort 60 = after FINANCE_SUPERBA_COST_SP (55).
INSERT INTO mst_menu (menu_id, parent_id, menu_code, menu_title, menu_url, icon_name, service_name, menu_level, sort_order, is_visible, is_active, created_by)
VALUES
    ('00000000-0000-0000-0003-000000000061', '00000000-0000-0000-0002-000000000002', 'FINANCE_CUSTOMER', 'Customer', '/finance/master/customers', 'Users', 'finance', 3, 60, true, true, 'seed')
ON CONFLICT (menu_code) DO NOTHING;

-- Gate the sidebar entry on .view (a menu with no menu_permissions rows is visible to everyone).
INSERT INTO menu_permissions (menu_id, permission_id, assigned_by)
SELECT m.menu_id, p.permission_id, 'seed'
FROM mst_menu m, mst_permission p
WHERE m.menu_code = 'FINANCE_CUSTOMER' AND p.permission_code = 'finance.master.customer.view' AND p.is_active = true
ON CONFLICT (menu_id, permission_id) DO NOTHING;

UPDATE mst_permission p
SET menu_id = m.menu_id, updated_by = 'seed', updated_at = NOW()
FROM mst_menu m
WHERE m.menu_code = 'FINANCE_CUSTOMER'
  AND p.permission_code LIKE 'finance.master.customer.%'
  AND p.menu_id IS NULL;

INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r
CROSS JOIN mst_permission p
WHERE r.role_code = 'SUPER_ADMIN'
    AND p.permission_code LIKE 'finance.master.customer.%'
    AND r.is_active = true
    AND p.is_active = true
ON CONFLICT (role_id, permission_id) DO NOTHING;

-- TQM request form's customer picker calls ListCustomers (finance.master.customer.view).
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r
CROSS JOIN mst_permission p
WHERE r.role_code IN ('TQM_SAMPLE_REQUESTER', 'TQM_SAMPLE_OFFICER', 'TQM_SAMPLE_APPROVER',
                      'TQM_SAMPLE_ADMIN', 'TQM_SAMPLE_LAB', 'TQM_SAMPLE_DESPATCH')
    AND p.permission_code = 'finance.master.customer.view'
    AND r.is_active = true
    AND p.is_active = true
ON CONFLICT (role_id, permission_id) DO NOTHING;
