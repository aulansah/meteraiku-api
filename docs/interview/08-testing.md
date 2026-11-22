# 08 — Testing

## Yang dibangun
- **Unit test Go**: format & keunikan kode publik, penyamaran nama berkas, verifikasi HMAC, pembubuhan PDF nyata
  (halaman tidak berubah, halaman di luar jangkauan ditolak, non-PDF ditolak).
- **End-to-end (Python)** terhadap API yang berjalan dengan Postgres, Redis, MinIO: 98 pemeriksaan untuk seluruh alur,
  termasuk **memindai QR dari PDF yang dirender** dan mencocokkan SHA-256. Uji terpisah untuk jalur penyedia gagal.

## Keputusan & alasan
- **E2E dengan dependensi sungguhan** karena bug terpenting proyek ini (panik saat start, saldo tertahan, kredit ganda,
  IDOR) hanya muncul saat semua bagian berjalan bersama.
- **Uji keamanan sebagai kasus normal**: pengguna B mencoba setiap rute milik pengguna A dan harus mendapat 404.
- **Uji konkurensi**: 4 request stempel paralel → tepat 1 sukses.
- **Uji invarian**: jumlah riwayat wallet = saldo; tidak ada `reserved_balance` tersisa.
- **Nomor telepon acak** sehingga uji bisa diulang tanpa membersihkan database.

## Bug yang ditemukan oleh uji
Semua bug di berkas 00–07 ditemukan atau dikonfirmasi lewat uji ini, termasuk server yang tidak bisa start.

## Pertanyaan & contoh jawaban
1. **Kenapa e2e ditulis di Python, bukan Go?**
   Butuh merender PDF dan mendekode QR; ekosistem Python (PyMuPDF, OpenCV) paling praktis. Ia menguji lewat HTTP,
   jadi bahasa servernya tidak berpengaruh.
2. **Bagaimana menguji race condition?**
   Kirim beberapa request identik di thread paralel, lalu periksa hasil dan invariannya (satu sukses, saldo turun satu).
   Uji ini menemukan bug nyata sebelum diperbaiki dengan update bersyarat.
3. **Apa yang belum diuji?**
   Penyedia asinkron, beban tinggi, unit test per repository dengan database terisolasi, dan aplikasi Flutter.
   Langkah berikutnya: testcontainers untuk repository, CI yang menjalankan e2e.
4. **Bagaimana menguji jalur gagal penyedia?**
   `STAMPING_PROVIDER=mock-fail` membuat penyedia selalu gagal; uji memastikan saldo kembali, kode publik kosong,
   notifikasi terkirim, lalu dengan penyedia normal dokumen yang sama bisa distempel ulang.
5. **Kenapa uji keamanan memeriksa 404, bukan sekadar "bukan 200"?**
   Kode status yang tepat adalah bagian kontrak: 403 membocorkan keberadaan, 500 menandakan input tidak divalidasi.
