# 00 — Arsitektur & Fondasi

## Yang dibangun
Satu binary Go (modular monolith) dengan modul `auth`, `identity`, `wallet`, `payment`, `document`, `stamping`,
`notification`. Vendor luar (stempel, pembayaran, e-KYC, storage) ada di balik interface di `internal/providers`.
PostgreSQL untuk data, Redis untuk data sementara (OTP, hitungan percobaan), S3/MinIO untuk berkas.

## Keputusan & alasan
- **Modular monolith, bukan microservices.** Tim kecil, satu database, dan operasi kritis butuh transaksi lintas modul
  (reservasi saldo + buat permintaan stempel). Di monolith cukup satu transaksi Postgres; di microservices butuh saga.
- **Kontrak antarmodul lewat fungsi, bukan tabel.** `stamping` tidak menulis tabel `wallets`; ia memanggil
  `walletRepo.Reserve(ctx, tx, …)` di dalam transaksi miliknya lewat callback. Batas modul tetap jelas, konsistensi tetap kuat.
- **chi + pgx + SQL mentah, bukan framework + ORM.** Query yang penting (penguncian, `UPDATE … WHERE status = …`,
  `FOR UPDATE`) terlihat jelas dan mudah diaudit.
- **Amplop error seragam** `{code, message, correlation_id, retryable}`. Klien bercabang berdasarkan `code`, bukan teks.
  `retryable` memberi tahu klien apakah aman mencoba lagi.
- **Migrasi otomatis saat start**, tercatat di `schema_migrations`, idempoten (`IF NOT EXISTS`).

## Alternatif yang ditolak
- Microservices: overhead deployment dan konsistensi tanpa kebutuhan skala.
- ORM (GORM): nyaman untuk CRUD, tapi pola penguncian dan update bersyarat jadi tersembunyi.
- Message broker (Kafka/RabbitMQ): belum ada kebutuhan asinkron yang tidak bisa ditangani transaksi + polling.

## Bug nyata di proyek ini
- **Server panik saat start**: `chi` menolak dua `r.Route("/auth", …)` (publik dan terproteksi).
  Kode lama tidak pernah dijalankan sehingga tidak ketahuan. Perbaikan: rute terproteksi ditulis dengan path lengkap.
  Pelajaran: kode yang belum pernah dijalankan belum selesai, walau sudah dikompilasi.
- **`timestamptz` di-scan ke `string`** → pgx error. Perbaikan: pakai `time.Time`.

## Pertanyaan & contoh jawaban
1. **Kenapa modular monolith?**
   Karena butuh transaksi kuat lintas domain (saldo + stempel) dan tim kecil. Batas modul sudah disiapkan lewat
   interface, jadi modul seperti `payment` bisa dipisah nanti kalau ada alasan nyata (skala, tim terpisah).
2. **Bagaimana mencegah modul saling "nyelonong" ke tabel lain?**
   Aturan: tiap tabel punya satu modul pemilik. Modul lain memanggil fungsi repository pemilik. Untuk operasi
   satu transaksi, pemanggil membuka `tx` lalu meneruskan callback yang menjalankan fungsi modul lain di `tx` itu.
3. **Apa gunanya correlation ID?**
   Satu ID per request, dikembalikan di error dan dicatat di log. Saat pengguna melapor error, ID itu langsung
   menunjuk baris log yang tepat tanpa membocorkan detail internal ke klien.
4. **Kenapa tidak pakai ORM?**
   Bagian kritis justru bergantung pada SQL spesifik: `UPDATE … WHERE balance >= $1 RETURNING`, `FOR UPDATE`,
   update bersyarat untuk mengunci dokumen. Dengan SQL mentah perilakunya eksplisit dan bisa direview.
5. **Bagaimana konfigurasi dijaga aman di produksi?**
   Semua dari environment variable. `Validate()` menolak start bila `ENVIRONMENT` bukan `local` tapi `JWT_SECRET`
   atau secret webhook masih nilai bawaan. Fitur bantu dev (OTP di response, simulasi bayar, CORS) hanya aktif di `local`.
6. **Bagaimana migrasi dijalankan dengan aman?**
   Tiap berkas `.up.sql` dijalankan dalam transaksi dan dicatat di `schema_migrations`. Migrasi baru ditulis
   idempoten supaya aman di database yang skemanya sebagian sudah ada.
