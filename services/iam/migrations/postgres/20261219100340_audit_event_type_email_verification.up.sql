-- Allow the email-verification audit events written by the auth service.
-- chk_event_type (000006) rejected EMAIL_VERIFIED / EMAIL_VERIFICATION_SENT, so those
-- audit inserts failed silently (warning only). The other auth events now use existing values.
-- NOT VALID + VALIDATE: the ADD takes only a brief lock; VALIDATE scans with a weaker lock
-- (SHARE UPDATE EXCLUSIVE), so writes to audit_logs are not blocked during the scan.
ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS chk_event_type;
ALTER TABLE audit_logs ADD CONSTRAINT chk_event_type CHECK (event_type IN (
    'LOGIN', 'LOGOUT', 'LOGIN_FAILED', 'PASSWORD_RESET', 'PASSWORD_CHANGE',
    '2FA_ENABLED', '2FA_DISABLED', 'CREATE', 'UPDATE', 'DELETE', 'EXPORT', 'IMPORT',
    'EMAIL_VERIFIED', 'EMAIL_VERIFICATION_SENT'
)) NOT VALID;
ALTER TABLE audit_logs VALIDATE CONSTRAINT chk_event_type;
