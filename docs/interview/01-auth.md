# 01 — Auth, Sesi, OTP, PIN

## Yang dibangun
Daftar dengan nomor telepon + password (bcrypt), OTP 6 digit di Redis, login dengan JWT access token 15 menit,
refresh token acak 30 hari yang **sekali pakai**, logout, reset password via OTP, PIN transaksi, dan kunci sementara
setelah 5 kali gagal (login dan PIN).

## Keputusan & alasan
- **Refresh token opaque, bukan JWT.** Disimpan sebagai SHA-256 di tabel `sessions` supaya bisa dicabut.
  Kebocoran database tidak langsung membocorkan token yang bisa dipakai.
- **Rotasi:** setiap `/auth/refresh` mencabut token lama dan menerbitkan yang baru dalam satu transaksi.
- **Klaim `typ=access`** dan hanya `HS256` yang diterima, sehingga token jenis lain tidak bisa dipakai untuk memanggil API.
- **OTP di Redis** dengan TTL 5 menit, dihapus setelah sukses, maksimal 3 percobaan, cooldown kirim ulang 30 detik,
  dan dibedakan per tujuan (`register` vs `password_reset`).
- **Lupa password selalu 200** supaya penyerang tidak bisa menebak nomor mana yang terdaftar.
- **Reset password mencabut semua sesi.**

## Alternatif
- JWT tanpa sesi: tidak bisa logout/cabut sebelum kedaluwarsa.
- Simpan OTP di Postgres: data sementara, Redis dengan TTL lebih cocok.
- Kunci akun permanen: rawan disalahgunakan untuk mengunci akun orang lain; dipilih kunci 15 menit.

## Bug nyata di proyek ini
- **Refresh token bisa dipakai sebagai access token.** Keduanya JWT dengan secret yang sama. Perbaikan: refresh
  token jadi opaque + klaim `typ`.
- **OTP reset password bisa dipakai untuk verifikasi pendaftaran** (endpoint menerima `purpose` dari klien).
  Perbaikan: `/otp/verify` selalu memakai tujuan `register`; reset memverifikasi OTP-nya sendiri.
- Pemeriksaan unique violation memakai pencarian teks "unique" di pesan error. Perbaikan: cek kode `23505` dari `pgconn.PgError`.

## Pertanyaan & contoh jawaban
1. **Kenapa access token pendek dan refresh token panjang?**
   Access token tidak dicek ke database setiap request (cepat), jadi umurnya dibuat pendek untuk membatasi
   dampak bocor. Refresh token dicek ke database dan bisa dicabut, jadi aman berumur panjang.
2. **Apa itu refresh token rotation dan masalah apa yang diselesaikan?**
   Tiap refresh menghasilkan token baru dan mencabut yang lama. Token curian hanya berlaku sampai dipakai salah satu
   pihak. Di klien, permintaan refresh harus tunggal: kalau dua request 401 bersamaan masing-masing refresh,
   yang kedua akan gagal karena tokennya sudah dicabut. Di app saya pakai satu `Future` bersama.
3. **Kenapa menyimpan hash refresh token, bukan tokennya?**
   Sama seperti password: kalau database bocor, isinya tidak langsung bisa dipakai. SHA-256 cukup karena tokennya
   32 byte acak (tidak perlu bcrypt yang lambat; tidak ada risiko tebakan kamus).
4. **Bagaimana mencegah brute force OTP dan PIN?**
   OTP: maksimal 3 percobaan per kode lalu harus minta ulang, dan kode kedaluwarsa 5 menit. PIN: penghitung di Redis,
   5 gagal → terkunci 15 menit, bahkan PIN benar pun ditolak selama terkunci.
5. **Kenapa endpoint lupa password selalu 200?**
   Mencegah enumerasi akun. Respon yang berbeda untuk nomor terdaftar dan tidak terdaftar membocorkan siapa pengguna aplikasi.
6. **Apa yang terjadi pada sesi saat password direset?**
   Semua sesi dicabut. Asumsinya reset dilakukan karena akun mungkin diambil alih, jadi perangkat lain harus login ulang.
