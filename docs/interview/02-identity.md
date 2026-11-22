# 02 — Verifikasi Identitas

## Yang dibangun
Unggah foto KTP + selfie (multipart) ke bucket terpisah `identity-documents`, kirim ke penyedia e-KYC lewat
interface `IdentityVerifier`, status akun naik `pending_verification` → `verified`. Stempel dan PIN hanya untuk akun `verified`.

## Keputusan & alasan
- **Bucket terpisah** untuk data identitas: kebijakan akses dan retensi bisa dibuat lebih ketat dari dokumen biasa.
- **Interface penyedia**: penyedia tiruan langsung menyetujui; penyedia nyata kemungkinan asinkron (webhook),
  dan alur status sudah disiapkan untuk itu.
- **Status dicek di server** sebelum PIN dibuat dan sebelum stempel, bukan dipercaya dari aplikasi.

## Alternatif
- Simpan gambar di Postgres (bytea): membengkakkan database dan backup.
- Verifikasi manual oleh admin: realistis untuk awal, tapi butuh panel admin.

## Bug & catatan
- Penyedia tiruan selalu menyetujui. Ini disengaja untuk pengembangan, tapi harus dijelaskan saat demo supaya tidak
  dianggap verifikasi sungguhan.
- Belum ada validasi jenis gambar (JPEG/PNG) dari isi berkas, beda dengan PDF yang sudah divalidasi.

## Pertanyaan & contoh jawaban
1. **Bagaimana kalau penyedia e-KYC butuh waktu berjam-jam?**
   Status tetap `pending_verification`, penyedia memanggil webhook saat selesai, lalu status diperbarui dan pengguna
   diberi notifikasi. Aplikasi membaca status dari `/me` setiap dibuka, jadi alurnya otomatis berlanjut.
2. **Kenapa data identitas dipisah bucket-nya?**
   Data pribadi sensitif. Bucket terpisah memudahkan akses minimum (hanya proses verifikasi), enkripsi khusus,
   dan aturan penghapusan sesuai regulasi.
3. **Di mana pengecekan "harus terverifikasi" dilakukan?**
   Di server, di `SetupPIN` dan di awal alur stempel. Aplikasi hanya menampilkan layar yang sesuai, bukan sumber kebenaran.
4. **Apa risiko menyimpan foto KTP?**
   Kebocoran data pribadi. Mitigasi: bucket privat, URL bertanda tangan berumur pendek bila perlu ditampilkan,
   retensi terbatas, dan audit akses.
5. **Bagaimana mengganti penyedia tiruan dengan yang asli?**
   Implementasikan `IdentityVerifier` (Submit, CheckStatus) untuk vendor, tambah endpoint webhook-nya, lalu ganti
   konstruktor di `main.go`. Modul `identity` tidak berubah.
