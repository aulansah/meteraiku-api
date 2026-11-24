# 10 — Dokumentasi API (OpenAPI/Swagger) & CI

## Yang dibangun
- Spesifikasi **OpenAPI 3.0.3** (`internal/webui/openapi.yaml`) ditanam ke binary dengan `go:embed`.
- **Swagger UI** disajikan backend di `/docs`; spec mentah di `/openapi.yaml`.
- **Uji cakupan rute**: `cmd/api/router_test.go` menelusuri router chi (`chi.Walk`) dan gagal bila ada rute yang
  tidak terdokumentasi di spec.
- **GitHub Actions**: gofmt, vet, `go test -race`, build, validasi spec, lalu e2e dengan service container
  Postgres + Redis dan server S3 tiruan (moto) memakai `scripts/run-e2e.sh`.

## Keputusan & alasan
- **Aset Swagger UI di-embed, bukan dari CDN.** Halaman docs tetap jalan di jaringan tertutup, dan
  Content-Security-Policy bisa ketat (`script-src 'self'`).
- **Spec ditulis tangan (design-first) + diuji terhadap router**, bukan digenerate dari anotasi komentar.
  Anotasi mudah basi; uji `chi.Walk` memaksa spec dan kode tetap sinkron.
- **`newRouter` dipisah dari `main()`** supaya rute bisa dibangun di unit test tanpa database.
- **Satu skrip e2e untuk lokal dan CI.** Yang lolos di laptop sama persis dengan yang dijalankan CI.
- **moto sebagai pengganti MinIO di CI**: service container GitHub tidak bisa diberi argumen perintah (`server /data`),
  sedangkan moto cukup `pip install` dan kompatibel S3.

## Bug nyata di proyek ini
- **Swagger UI kosong**: versi awal memuat skrip dari CDN unpkg yang diblokir di lingkungan uji. Perbaikan: aset
  di-embed.
- **Router panik saat start**: dua `r.Route("/auth")` di router chi. Perbaikan: rute terproteksi ditulis dengan path
  lengkap di grup terpisah.

## Pertanyaan & contoh jawaban
1. **Bagaimana memastikan dokumentasi API tidak basi?**
   Ada unit test yang membandingkan semua rute terdaftar dengan `paths` di spec; CI juga memvalidasi spec dengan
   `openapi-spec-validator`. Rute baru tanpa dokumentasi membuat build merah.
2. **Design-first atau code-first?**
   Design-first: spec jadi kontrak untuk klien Flutter dan Vue. Kekurangannya perlu disiplin; uji cakupan rute
   menutup celah itu.
3. **Kenapa e2e dijalankan di CI, bukan hanya unit test?**
   Bug terpenting proyek ini (balapan stempel, saldo tertahan, IDOR, token yang belum dicabut) hanya muncul saat
   database, Redis, dan storage bekerja bersama.
4. **Bagaimana Anda menangani `go.sum` di CI?**
   `go.sum` dikomit setelah `go mod tidy` pertama; langkah CI menjalankan `go mod tidy` hanya bila berkas itu belum ada.
5. **Apa yang akan ditambahkan berikutnya?**
   Build dan push image Docker saat tag dirilis, scan dependensi (govulncheck), dan deploy otomatis ke staging.
