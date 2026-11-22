# 05 — Dokumen & Object Storage

## Yang dibangun
Unggah PDF (multipart, maks 10 MB, maks 200 halaman), validasi isi, simpan ke bucket privat dengan kunci UUID,
metadata di Postgres. Daftar, detail, unduh asli/bertanda lewat backend, dan URL bertanda tangan 10 menit.

## Keputusan & alasan
- **Validasi dari isi, bukan ekstensi**: harus diawali `%PDF-` dan bisa dibaca pdfcpu (jumlah halaman > 0).
  PDF rusak/terkunci ditolak di awal, bukan saat stempel.
- **Berkas dulu, metadata kemudian**: kalau unggah gagal, tidak ada baris "yatim" di database.
- **Kunci objek UUID**, bukan nama berkas pengguna: mencegah path traversal dan bentrok nama.
- **Unduh lewat backend** (`/documents/{id}/file`) dengan Bearer token, sehingga aplikasi tidak perlu menjangkau
  MinIO langsung dan kepemilikan selalu dicek.
- **404 untuk dokumen orang lain**, bukan 403, supaya keberadaannya tidak bocor.

## Bug nyata di proyek ini
- **Jumlah halaman di-hardcode 1.** Stempel di halaman 2 tidak mungkin. Perbaikan: hitung dengan pdfcpu.
- **Nama berkas pengguna masuk ke kunci objek.** Perbaikan: UUID; nama hanya untuk tampilan dan dibersihkan.
- **ID bukan UUID menghasilkan 500** (cast gagal di Postgres). Perbaikan: validasi UUID → 404.
- **Daftar kosong dikirim sebagai `null`.** Perbaikan: inisialisasi slice kosong → `[]`.

## Pertanyaan & contoh jawaban
1. **Kenapa berkas tidak disimpan di Postgres?**
   Berkas besar membengkakkan database, memperlambat backup, dan tidak bisa di-stream efisien. Object storage murah,
   tahan lama, dan punya URL bertanda tangan.
2. **Bagaimana mencegah orang mengunduh dokumen orang lain?**
   Setiap query menyertakan `user_id` pemilik. Bucket privat; akses hanya lewat backend atau URL bertanda tangan
   berumur pendek yang dibuat setelah cek kepemilikan.
3. **Kenapa 404, bukan 403?**
   403 memberi tahu bahwa dokumen itu ada. Untuk ID yang bisa ditebak atau bocor, itu informasi yang tidak perlu.
4. **Bagaimana menangani unggahan besar?**
   `http.MaxBytesReader` membatasi body di level server sebelum dibaca semua. Batas juga dicek setelah dibaca.
   Untuk berkas sangat besar, alternatifnya unggah langsung ke storage lewat presigned PUT URL.
5. **Apa itu path traversal dan bagaimana dicegah di sini?**
   Nama berkas seperti `../../x.pdf` bisa menulis ke lokasi lain. Di sini nama pengguna tidak dipakai sebagai path;
   kunci objek dibuat dari `userID/uuid.pdf`.
