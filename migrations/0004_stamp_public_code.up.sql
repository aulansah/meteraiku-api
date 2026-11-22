-- Kode publik stempel untuk QR verifikasi. Acak (60 bit), unik, terpisah dari
-- verification_code milik penyedia (yang bisa ditebak / tidak unik).
ALTER TABLE stamping_requests ADD COLUMN IF NOT EXISTS public_code TEXT UNIQUE;
