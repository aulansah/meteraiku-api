# 06 — Pembubuhan (Stamping)

## Yang dibangun
Pengguna memilih halaman dan posisi (koordinat 0..1 dari kiri-atas), backend menolak posisi yang menimpa area
tanda tangan, lalu `POST /stamp` dengan PIN dan `Idempotency-Key`. Penyedia menanam tanda berisi QR ke PDF,
berkas hasil disimpan beserta SHA-256-nya, saldo difinalisasi.

## Keputusan & alasan
- **Validasi murah sebelum reservasi**: pemilik, kunci idempotensi, verifikasi identitas, PIN, posisi, unduh berkas asli.
  Request yang ditolak tidak pernah menyentuh saldo.
- **Satu transaksi untuk "kunci dokumen + reservasi + buat request"**: `UPDATE documents SET status='stamping_in_progress'
  WHERE status NOT IN ('stamping_in_progress','completed')` — hanya satu dari banyak request paralel yang berhasil.
- **Setelah reservasi, semua jalur gagal melepas saldo** dengan `context.WithoutCancel`, sehingga klien yang
  memutus koneksi tidak meninggalkan saldo tertahan.
- **Idempotency-Key**: kunci yang sama mengembalikan hasil asli. Kunci yang dipakai untuk dokumen lain → 409.
- **Koordinat ternormalisasi**: tidak bergantung ukuran layar; dikonversi ke point PDF di penyedia.

## Bug nyata di proyek ini
- **IDOR**: `stamp-position`, `stamp`, `stamp-status` tidak mengecek pemilik dokumen; stempel bisa memotong saldo
  sendiri atas dokumen orang lain. Perbaikan: semua lewat `GetOwnedDocument`.
- **Posisi milik dokumen lain bisa dipakai.** Perbaikan: posisi dicari dengan `id AND document_id` dan `is_valid`.
- **Saldo bisa tertahan**: lookup gagal setelah reservasi langsung `return` tanpa `Release`.
  Perbaikan: pindahkan validasi ke depan + helper `fail()`.
- **Balapan**: dua request paralel untuk dokumen yang sama sama-sama lolos. Perbaikan: update bersyarat di atas
  (uji e2e: 4 request paralel → tepat 1 sukses, saldo berkurang 1).

## Pertanyaan & contoh jawaban
1. **Bagaimana memastikan saldo tidak terpotong dua kali saat pengguna menekan tombol dua kali?**
   Dua lapis: `Idempotency-Key` yang sama mengembalikan hasil asli, dan dokumen dikunci sehingga request kedua dengan
   kunci berbeda mendapat 409. Di aplikasi, kunci dibuat sekali per niat, bukan per ketukan.
2. **Apa yang terjadi kalau penyedia gagal di tengah jalan?**
   `MarkFailed` melepas reservasi dan menandai gagal dalam satu transaksi, kode publik dikosongkan, pengguna diberi
   notifikasi. Dokumen kembali bisa dicoba.
3. **Bagaimana kalau koneksi klien putus saat stempel sedang diproses?**
   Proses memakai context yang tidak ikut batal. Saat klien mencoba lagi dengan kunci yang sama, ia mendapat hasil
   aslinya. Karena itu aplikasi mempertahankan kunci saat timeout/network error dan hanya membuat kunci baru
   setelah server memastikan request ditolak.
4. **Kenapa validasi posisi juga di server, padahal aplikasi sudah memblokir?**
   Aplikasi bisa dimodifikasi. Aturan bisnis (tidak menimpa tanda tangan, di dalam halaman, halaman ada) wajib di server.
5. **Bagaimana mendukung penyedia yang asinkron?**
   `StampOutput.IsFinal=false` → status `processing`, saldo tetap direservasi, hasil datang lewat webhook yang
   memanggil `FinalizeSuccess` atau `MarkFailed`. Penerima webhook itu belum dibuat (tercatat di checklist).
6. **Apakah tanda yang dibubuhkan ini e-Meterai resmi?**
   Bukan. Ini bukti pembubuhan MeteraiKu dengan QR. e-Meterai resmi hanya bisa dari distributor berlisensi PERURI;
   arsitekturnya sudah menyiapkan interface `StampingProvider` untuk itu.
