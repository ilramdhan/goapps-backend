-- Remove only the APPROVER master view grants the up migration added.
DELETE FROM role_permissions rp
USING mst_role r, mst_permission p
WHERE rp.role_id = r.role_id AND rp.permission_id = p.permission_id
  AND r.role_code = 'TQM_SAMPLE_APPROVER'
  AND p.permission_code ~ '^finance\.tqmsample\.(lookup|color|basecolor|supplier)\.'
  AND p.action_type = 'view';
