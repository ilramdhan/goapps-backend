-- Auth audit entries (LOGIN, LOGOUT, password/2FA/email events) stored the event description
-- ("User logged in", ...) in audit_logs.full_name, so the audit table showed it as the user's
-- name. The service now writes the real full name; this backfills existing rows.
-- Row selection: table_name = 'mst_user' AND full_name is one of the 9 exact description strings
-- the auth service used to write. Fixed rows no longer match, so re-running is a no-op.
-- Single UPDATE (no batching): auth audit volume is login-scale (thousands, not millions);
-- idx_audit_table narrows the scan to mst_user rows.

-- 1) Users with a detail row → detail full name (fallback username when blank).
UPDATE audit_logs a
SET full_name = COALESCE(NULLIF(d.full_name, ''), NULLIF(a.username, ''))
FROM mst_user_detail d
WHERE d.user_id = a.user_id
  AND a.table_name = 'mst_user'
  AND a.full_name IN (
    'User logged in', 'User logged out', 'Password reset requested', 'Password reset completed',
    'Password changed', 'Two-factor authentication enabled', 'Two-factor authentication disabled',
    'User verified email address', 'Email verification code sent'
  );

-- 2) Remaining rows (no detail row) → username, or NULL when username is empty.
UPDATE audit_logs a
SET full_name = NULLIF(a.username, '')
WHERE a.table_name = 'mst_user'
  AND a.full_name IN (
    'User logged in', 'User logged out', 'Password reset requested', 'Password reset completed',
    'Password changed', 'Two-factor authentication enabled', 'Two-factor authentication disabled',
    'User verified email address', 'Email verification code sent'
  );
