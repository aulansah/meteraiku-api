DROP INDEX IF EXISTS idx_identity_status;
ALTER TABLE identity_verifications DROP COLUMN IF EXISTS reviewed_at;
ALTER TABLE identity_verifications DROP COLUMN IF EXISTS reviewed_by;
ALTER TABLE identity_verifications DROP COLUMN IF EXISTS rejection_reason;
ALTER TABLE users DROP COLUMN IF EXISTS role;
DROP TYPE IF EXISTS user_role;
