-- Peran admin dan jejak tinjauan verifikasi identitas.
DO $$ BEGIN
    CREATE TYPE user_role AS ENUM ('user', 'admin');
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;
ALTER TABLE users ADD COLUMN IF NOT EXISTS role user_role NOT NULL DEFAULT 'user';

ALTER TABLE identity_verifications ADD COLUMN IF NOT EXISTS rejection_reason TEXT;
ALTER TABLE identity_verifications ADD COLUMN IF NOT EXISTS reviewed_by UUID REFERENCES users(id);
ALTER TABLE identity_verifications ADD COLUMN IF NOT EXISTS reviewed_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_identity_status ON identity_verifications(status, created_at);
