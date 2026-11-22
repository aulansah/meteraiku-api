# 07 — Verifikasi Publik via QR

## Yang dibangun
Setiap stempel sukses punya kode `MKU-XXXX-XXXX-XXXX` (60 bit acak). QR di PDF berisi `{PUBLIC_BASE_URL}/v/{kode}`.
Halaman itu memanggil `GET /api/v1/verify/{kode}` dan menampilkan waktu, halaman, nama berkas tersamar
(`kon***.pdf`), dan SHA-256 berkas bertanda.

## Keputusan & alasan
- **Kode sendiri, bukan kode penyedia.** Kode tiruan penyedia (`MOCK-1-600`) bisa ditebak dan tidak unik.
  60 bit dari `crypto/rand` dengan alfabet tanpa karakter ambigu (0/O, 1/I/L).
- **Data minimal**: tanpa pemilik, nomor telepon, nama berkas lengkap, atau URL berkas.
- **404 seragam** untuk kode salah format, tidak ada, atau stempel gagal.
- **SHA-256** memungkinkan siapa pun yang memegang PDF memastikan berkasnya belum diubah.
- **Rate limit per IP** (30/menit) dan halaman dengan CSP ketat; data ditampilkan dengan escape.

## Alternatif
- Tanda tangan digital PDF (PAdES): lebih kuat secara kriptografis, tapi butuh sertifikat dan pustaka khusus.
  QR + catatan server dipilih untuk MVP.
- Kode berurutan/pendek: mudah dienumerasi.

## Bug & catatan
- QR pada desain awal meniru meterai resmi negara — ditolak; desain tanda dibuat orisinal.
- SVG QR di mockup terpotong karena tanpa `viewBox` → tidak bisa dipindai. Pelajaran: uji QR dengan decoder sungguhan.
- Rate limit masih di memori proses; di beberapa instance perlu Redis.

## Pertanyaan & contoh jawaban
1. **Kenapa kodenya 60 bit, dan apakah cukup?**
   2^60 kemungkinan; dengan rate limit 30/menit per IP, enumerasi tidak realistis. Ditambah pemeriksaan format sebelum
   menyentuh database.
2. **Apa yang dibuktikan oleh halaman verifikasi, dan apa yang tidak?**
   Membuktikan dokumen dengan sidik jari itu tercatat dibubuhi lewat MeteraiKu pada waktu tertentu. Tidak membuktikan
   keabsahan hukum bea meterai — itu wewenang sistem resmi.
3. **Bagaimana mendeteksi PDF yang diubah setelah distempel?**
   Hitung SHA-256 berkas dan bandingkan dengan nilai di halaman verifikasi. Satu byte berubah → hash berbeda.
4. **Kenapa kode gagal tidak bisa diverifikasi?**
   `public_code` dikosongkan saat gagal, supaya kode yang pernah ditampilkan untuk proses gagal tidak terlihat sah.
5. **Apa risiko keamanan halaman publik ini dan mitigasinya?**
   XSS dari data (di-escape, CSP `default-src 'none'`), enumerasi (kode acak + rate limit), kebocoran data pribadi
   (field minimal, nama tersamar), caching (`no-store`).
