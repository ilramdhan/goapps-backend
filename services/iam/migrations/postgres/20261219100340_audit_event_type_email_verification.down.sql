-- Restore the original 12-value chk_event_type. No audit rows are deleted.
-- NOT VALID: existing EMAIL_VERIFIED / EMAIL_VERIFICATION_SENT rows are kept and not checked
-- (a plain ADD would fail if they exist); new inserts are checked against the old list again.
ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS chk_event_type;
ALTER TABLE audit_logs ADD CONSTRAINT chk_event_type CHECK (event_type IN (
    'LOGIN', 'LOGOUT', 'LOGIN_FAILED', 'PASSWORD_RESET', 'PASSWORD_CHANGE',
    '2FA_ENABLED', '2FA_DISABLED', 'CREATE', 'UPDATE', 'DELETE', 'EXPORT', 'IMPORT'
)) NOT VALID;
