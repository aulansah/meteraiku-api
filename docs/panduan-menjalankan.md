# Panduan Menjalankan (Windows)

Butuh: Docker Desktop, Go 1.22+, Python 3 (opsional, untuk uji end-to-end).

## 1. Infrastruktur

```bash
docker compose up -d
```

- Postgres dipetakan ke port **5433** di komputer, karena 5432 sering sudah dipakai Postgres yang terinstal langsung di Windows.
- MinIO memakai image Chainguard (`minio/minio` sudah tidak bisa di-pull).
- Konsol MinIO: http://localhost:9001 (minioadmin / minioadmin).

## 2. API

```bash
go mod tidy          # sekali saja: mengunduh dependensi & memperbarui go.sum
go run ./cmd/api
```

Migrasi berjalan otomatis. Cek `http://localhost:8080/healthz` → `ok`.

- Dokumentasi API interaktif (Swagger UI): http://localhost:8080/docs
- Akun admin lokal: `080000000000` / `admin12345` (dibuat otomatis saat API start).
- Verifikasi identitas ditinjau admin (bukan otomatis):

```powershell
$env:IDENTITY_AUTO_APPROVE="false"; go run ./cmd/api
```

Agar QR di PDF bisa dipindai dari ponsel, jalankan dengan IP komputer:

```powershell
$env:PUBLIC_BASE_URL="http://192.168.1.10:8080"; go run ./cmd/api
```

## 3. Uji otomatis

```bash
go test ./...
pip install requests pymupdf opencv-contrib-python-headless
python tests/e2e.py
```

Jalur gagal (saldo dikembalikan):

```powershell
$env:STAMPING_PROVIDER="mock-fail"; go run ./cmd/api      # terminal 1
python tests/e2e_failure.py fail state.json               # terminal 2
# hentikan API, jalankan lagi tanpa STAMPING_PROVIDER
python tests/e2e_failure.py retry state.json
```

Semua suite sekaligus (sama dengan CI, butuh Git Bash/WSL karena skripnya bash):

```bash
make e2e-all
```

## 4. Web (pengguna + admin)

Lihat repo `meteraiku-web`: `npm install` lalu `npm run dev` → http://localhost:5173.
Tutorial lengkap dari VS Code sampai push: buka `docs/tutorial.html` di repo ini.

## 5. Semua di dalam container

```bash
docker compose --profile app up -d --build
```

## Masalah umum

| Gejala | Penyebab | Solusi |
|---|---|---|
| `gagal konek database` | Postgres belum siap / port beda | `docker compose ps`; pastikan `DATABASE_URL` memakai port 5433 |
| `missing go.sum entry` | Dependensi belum diunduh | `go mod tidy` |
| QR terbuka `localhost` di ponsel | `PUBLIC_BASE_URL` belum diisi | Isi dengan IP komputer, lalu bubuhkan ulang dokumen baru |
| Login 423 | 5 kali salah password | Tunggu 15 menit atau `docker compose exec redis redis-cli flushall` (lokal saja) |
