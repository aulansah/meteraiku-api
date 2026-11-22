-- Hasil pembubuhan: lokasi berkas PDF bertanda + sidik jari SHA-256 untuk verifikasi.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS stamped_file_url TEXT;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS stamped_sha256 TEXT;
