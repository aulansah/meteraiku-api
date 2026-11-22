-- Refresh token sekali pakai: sesi yang sudah ditukar / logout ditandai dicabut.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS revoked_at TIMESTAMPTZ;
