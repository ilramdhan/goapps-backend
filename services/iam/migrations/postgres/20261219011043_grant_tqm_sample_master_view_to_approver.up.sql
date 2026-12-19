-- TQM Sample fix (first-user walkthrough 2026-12-18): APPROVER had no master view grant, so
-- ListTqmSampleLookups (finance.tqmsample.lookup.view) failed for the Head of TQM and the request
-- page showed raw lookup codes (SHADE_CARD, USD) instead of labels. Grant APPROVER the same
-- master view set that 20261214020738 §6c gives REQUESTER/OFFICER/LAB/DESPATCH. This also shows
-- the read-only Master menu (gated by lookup.view), as for those roles. Idempotent.
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r JOIN mst_permission p ON p.is_active = TRUE
WHERE r.is_active = TRUE
  AND r.role_code = 'TQM_SAMPLE_APPROVER'
  AND p.permission_code ~ '^finance\.tqmsample\.(lookup|color|basecolor|supplier)\.'
  AND p.action_type = 'view'
ON CONFLICT (role_id, permission_id) DO NOTHING;
