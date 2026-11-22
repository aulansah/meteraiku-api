# 03 — Wallet & Konsistensi Saldo

## Yang dibangun
Saldo dalam **satuan e-Meterai** (bukan Rupiah). Operasi: `Credit` (beli), `Reserve` (tahan saat mulai stempel),
`Finalize` (pakai permanen), `Release` (kembalikan saat gagal). Semua dicatat di `wallet_transactions`.

## Keputusan & alasan
- **Server sebagai sumber kebenaran.** Aplikasi tidak pernah mengirim jumlah saldo.
- **Reserve dulu, finalize/release belakangan.** Stempel melibatkan pihak luar yang bisa gagal; saldo tidak boleh
  hilang dan tidak boleh dipakai dua kali.
- **`UPDATE wallets SET balance = balance - 1 … WHERE balance >= 1 RETURNING`** — cek dan potong dalam satu
  pernyataan atomik, ditambah `CHECK (balance >= 0)` di database sebagai jaring pengaman.
- **Callback dalam transaksi pemanggil**: saldo berubah di transaksi yang sama dengan perubahan bisnisnya.

## Bug nyata di proyek ini
- **Satuan tercampur.** `Credit` menambah jumlah lembar, tapi endpoint saldo menghitung `balance / 10000` dan
  aplikasi menampilkan "Rp". Pengguna dengan 5 lembar terlihat "Rp 5". Perbaikan: satu satuan (lembar), field `unit`.
- **Riwayat ganda.** `reserve −1` lalu `finalize −1` membuat riwayat terlihat −2 untuk satu stempel.
  Perbaikan: `finalize` tidak ditampilkan di riwayat; e2e memeriksa jumlah riwayat = saldo.

## Pertanyaan & contoh jawaban
1. **Kenapa tidak langsung potong saldo saat stempel?**
   Kalau penyedia gagal setelah saldo dipotong, harus ada pengembalian yang bisa lupa dijalankan. Dengan reservasi,
   status "sedang ditahan" terlihat jelas (`reserved_balance`) dan setiap jalur gagal wajib memanggil `Release`.
2. **Bagaimana mencegah saldo minus saat dua request bersamaan?**
   Pengecekan dan pengurangan di satu pernyataan `UPDATE … WHERE balance >= $1`. Postgres mengunci barisnya;
   request kedua melihat nilai terbaru. Ditambah `CHECK (balance >= 0)`.
3. **Apa bedanya `balance` dan `reserved_balance`?**
   `balance` adalah yang bebas dipakai. `reserved_balance` adalah yang sedang ditahan untuk proses yang belum selesai.
   Setelah sukses, reservasi dihapus; setelah gagal, dikembalikan ke `balance`.
4. **Bagaimana memastikan riwayat dan saldo selalu cocok?**
   Setiap perubahan saldo menulis baris `wallet_transactions` di transaksi yang sama. Uji e2e menjumlahkan riwayat
   dan membandingkannya dengan saldo; di produksi ini jadi job rekonsiliasi.
5. **Kenapa saldo dalam lembar, bukan Rupiah?**
   Yang dibeli dan dipakai adalah lembar meterai. Harga bisa berubah; menyimpan Rupiah membuat konversi tiap kali
   dan rawan pembulatan. Nominal Rupiah disimpan di pesanan (`orders.total_amount`).
