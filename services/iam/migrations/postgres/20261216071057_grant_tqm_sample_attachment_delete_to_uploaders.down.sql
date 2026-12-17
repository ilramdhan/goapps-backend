-- Remove only the grants the up migration added; OFFICER and SUPER_ADMIN keep attachment.delete.
DELETE FROM role_permissions rp
USING mst_role r, mst_permission p
WHERE rp.role_id = r.role_id AND rp.permission_id = p.permission_id
  AND r.role_code IN ('TQM_SAMPLE_LAB', 'TQM_SAMPLE_REQUESTER', 'TQM_SAMPLE_APPROVER')
  AND p.permission_code = 'finance.tqmsample.attachment.delete';
