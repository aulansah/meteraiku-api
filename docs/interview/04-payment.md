# 04 — Pembayaran & Webhook

## Yang dibangun
Buat pesanan (idempoten, harga dihitung server), pilih metode → instruksi pembayaran, penyedia memanggil webhook
bertanda tangan HMAC-SHA256, saldo dikredit. Aplikasi memantau status lewat polling. Pesanan kedaluwarsa 1 jam.

## Keputusan & alasan
- **Backend tidak percaya aplikasi** soal "sudah bayar". Satu-satunya jalur kredit adalah webhook terverifikasi
  (atau simulasi yang hanya ada di `local`).
- **`Idempotency-Key` saat membuat pesanan**: ketukan ganda atau retry jaringan tidak membuat pesanan ganda.
  Kunci dicari per pengguna.
- **`SELECT … FOR UPDATE` saat memproses webhook sukses**: dua webhook bersamaan diproses berurutan; yang kedua
  melihat status `success` dan tidak mengkredit lagi.
- **Kedaluwarsa "malas"**: status diperbarui saat pesanan dibaca, tanpa cron.
- **Webhook sukses terlambat tetap dihormati**: uangnya memang sudah masuk.

## Bug nyata di proyek ini
- **Webhook menerima siapa saja.** Verifikasi tanda tangan tiruan selalu `true`; siapa pun bisa mengkredit saldo.
  Perbaikan: HMAC-SHA256 sungguhan dengan `hmac.Equal` (perbandingan waktu konstan).
- **Kredit ganda lewat bayar ulang.** `/pay` pada pesanan yang sudah `success` mengembalikannya ke `pending`,
  sehingga webhook berikutnya mengkredit lagi. Perbaikan: `UPDATE … WHERE status IN ('created','pending')`.
- **`/pay` tidak mengecek pemilik pesanan.** Perbaikan: pesanan diambil dengan `user_id`.
- **Body webhook dibaca dengan `ContentLength`**: bisa terpotong atau kosong (chunked). Perbaikan: `io.ReadAll` dengan batas.

## Pertanyaan & contoh jawaban
1. **Bagaimana menangani webhook duplikat?**
   Penyedia memang sering mengirim ulang. Proses dibuat idempoten: kunci baris pesanan, cek status, kredit hanya
   jika belum `success`, semua dalam satu transaksi.
2. **Kenapa harus memverifikasi tanda tangan webhook?**
   Endpoint webhook publik. Tanpa tanda tangan, siapa pun bisa mengirim "pembayaran sukses". HMAC dengan secret
   bersama membuktikan pengirimnya penyedia dan body tidak diubah.
3. **Apa beda idempotency key di klien dan unique constraint di database?**
   Constraint mencegah duplikat di level data; idempotency key membuat retry mengembalikan **hasil yang sama**
   (pesanan yang sama), bukan error. Keduanya dipakai.
4. **Bagaimana kalau webhook tidak pernah datang?**
   Pesanan kedaluwarsa setelah 1 jam. Di produksi perlu job rekonsiliasi yang menanyakan status ke penyedia untuk
   pesanan `pending` yang lama.
5. **Kenapa harga tidak dikirim dari aplikasi?**
   Klien bisa dimanipulasi. Harga satuan dan biaya layanan dihitung server, dan `/pay` memakai nominal dari database.
6. **Kenapa status `failed` bisa berubah jadi `success`?**
   Kalau penyedia akhirnya mengonfirmasi dana masuk, mengabaikannya berarti uang pengguna hilang. Sebaliknya,
   `success` tidak pernah turun ke `failed`.
