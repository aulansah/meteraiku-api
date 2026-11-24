# 09 — Panel Admin & Pencabutan Sesi

## Yang dibangun
Modul `admin` di belakang middleware `RequireAdmin`: statistik, tinjauan identitas (setujui/tolak dengan alasan),
cari & filter pengguna, tangguhkan/aktifkan akun, daftar pesanan dan pembubuhan berpaginasi. Mode tinjauan manual
diaktifkan dengan `IDENTITY_AUTO_APPROVE=false`.

## Keputusan & alasan
- **Role disimpan di database dan dicek per request**, bukan di klaim JWT. Kalau role dicabut, efeknya langsung,
  tidak menunggu token kedaluwarsa. Biayanya satu query ringan per request admin — wajar karena trafik admin kecil.
- **Foto KTP dialirkan lewat API**, bukan presigned URL publik. URL bertanda tangan bisa bocor lewat riwayat browser
  atau log; lewat API setiap akses tetap melewati cek role.
- **Paginasi `{data, meta:{total,limit,offset}}` dengan `limit` maksimal 100.** Tanpa batas, satu request bisa
  menarik seluruh tabel.
- **Filter status di-whitelist** → nilai tidak dikenal dibalas 400, bukan diabaikan diam-diam.
- **Admin tidak bisa ditangguhkan** (`CANNOT_SUSPEND_ADMIN`) agar sistem tidak kehilangan semua admin.
- **Penangguhan langsung berlaku.** `Suspend` menghapus refresh token di transaksi yang sama, lalu handler mencatat
  `revoked:user:{id} = waktu sekarang` di Redis dengan TTL 20 menit (≥ umur access token 15 menit). Middleware `Auth`
  menolak token yang `iat`-nya ≤ waktu itu. Setelah TTL habis semua token lama sudah kedaluwarsa sendiri, jadi
  daftar ini tidak pernah tumbuh.
- **Aktivasi menghapus kunci pencabutan.** `iat` berpresisi detik; tanpa ini, login ulang di detik yang sama
  dengan penangguhan ikut tertolak.
- **Redis gagal → fail-open (dicatat di log).** Redis mati tidak boleh mematikan seluruh API; risikonya dibatasi
  umur token 15 menit. Untuk sistem yang lebih sensitif bisa dibalik jadi fail-closed.

## Bug nyata di proyek ini
- **Pengguna yang ditangguhkan tetap bisa memakai API sampai 15 menit.** Awalnya penangguhan hanya menghapus
  refresh token; access token JWT stateless tetap lolos verifikasi tanda tangan. Ketahuan dari uji browser:
  setelah admin menangguhkan, halaman pengguna masih memuat data. Perbaikan: daftar pencabutan di Redis
  (`internal/revocation`) + uji unit middleware + uji e2e "access token lama langsung ditolak".
- **Baseline statistik salah urutan**: uji mengambil jumlah pengguna setelah pengguna baru dibuat sehingga
  asersinya selalu meleset. Perbaikan: asersi memakai `verified_users` yang berubah karena aksi uji itu sendiri.

## Pertanyaan & contoh jawaban
1. **JWT itu stateless. Bagaimana cara mencabutnya sebelum kedaluwarsa?**
   Pilihannya: umur token sangat pendek, cek database per request, atau daftar pencabutan. Saya pakai daftar
   pencabutan di Redis yang hanya berisi pengguna yang baru ditangguhkan, dengan TTL sama dengan umur token.
   Ukurannya kecil, ceknya satu GET Redis, dan datanya hilang sendiri.
2. **Kenapa tidak menyimpan role di klaim JWT saja?**
   Lebih cepat, tapi perubahan role baru berlaku setelah token kedaluwarsa. Untuk hak akses admin, ketepatan lebih
   penting daripada menghemat satu query.
3. **Bagaimana mencegah admin melihat foto KTP lewat URL yang bisa dibagikan?**
   Foto tidak pernah punya URL publik. Endpoint admin membaca dari bucket privat dan mengalirkannya; klien web
   menampilkannya sebagai blob (`URL.createObjectURL`) dengan header Authorization.
4. **Apa yang terjadi pada saldo dan dokumen pengguna yang ditangguhkan?**
   Tetap tersimpan. Penangguhan hanya memblokir akses; aktivasi mengembalikan status sebelumnya
   (`verified` atau `pending_verification`).
5. **Bagaimana kalau Redis mati?**
   Pengecekan gagal terbuka dan dicatat. Itu keputusan sadar: ketersediaan API lebih penting, dan jendela risikonya
   maksimal 15 menit. Rate limiter login/PIN juga bergantung pada Redis, jadi Redis dipantau sebagai dependensi kritis.
6. **Apa yang masih kurang dari panel admin ini untuk produksi?**
   Audit trail aksi admin, pemisahan role (peninjau vs super admin), dan 2FA untuk akun admin.
