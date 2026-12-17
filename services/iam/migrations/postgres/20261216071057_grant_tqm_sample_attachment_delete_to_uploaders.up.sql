-- TQM Sample phase 2 fix (walkthrough F3): the finance rule is "uploader or OFFICER may delete an
-- attachment", but 20261215085128 granted attachment.delete only to OFFICER. Grant it to every
-- other TQM_SAMPLE_* role that can upload (LAB, REQUESTER, APPROVER). DESPATCH cannot upload, so
-- it gets nothing. The backend still rejects deleting someone else's file. Idempotent.
INSERT INTO role_permissions (role_id, permission_id, assigned_by)
SELECT r.role_id, p.permission_id, 'seed'
FROM mst_role r JOIN mst_permission p ON p.is_active = TRUE
WHERE r.is_active = TRUE
  AND r.role_code IN ('TQM_SAMPLE_LAB', 'TQM_SAMPLE_REQUESTER', 'TQM_SAMPLE_APPROVER')
  AND p.permission_code = 'finance.tqmsample.attachment.delete'
ON CONFLICT (role_id, permission_id) DO NOTHING;
