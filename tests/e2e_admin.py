#!/usr/bin/env python3
"""Uji end-to-end panel admin.

Jalankan API dengan ENVIRONMENT=local dan IDENTITY_AUTO_APPROVE=false
(pengajuan identitas menunggu tinjauan admin), lalu:

    python tests/e2e_admin.py

Admin lokal bawaan: 080000000000 / admin12345 (ADMIN_PHONE / ADMIN_PASSWORD).
"""
import os, sys, uuid
import requests
import e2e
from e2e import API, User, check, code, data, make_pdf, webhook

ADMIN_PHONE = os.environ.get("ADMIN_PHONE", "080000000000")
ADMIN_PASSWORD = os.environ.get("ADMIN_PASSWORD", "admin12345")
JPG = b"\xff\xd8\xff\xe0" + b"\x00\x10JFIF" + b"0" * 300
PNG = b"\x89PNG\r\n\x1a\n" + b"0" * 300


def submit(u, ktp=JPG, selfie=JPG):
    return requests.post(API + "/identity/verify", headers=u.h,
                         files={"ktp_image": ("ktp.jpg", ktp), "selfie_image": ("selfie.jpg", selfie)})


def main():
    print("== Akses admin")
    adm = User(); adm.phone, adm.pw = ADMIN_PHONE, ADMIN_PASSWORD
    check("admin login", adm.login().status_code == 200)
    me = data(requests.get(API + "/me", headers=adm.h))
    check("/me role admin", me["role"] == "admin" and me["status"] == "verified", str(me))
    A = lambda method, path, **kw: requests.request(method, API + "/admin" + path, headers=adm.h, **kw)

    u = User(); u.register_and_login()
    check("tanpa token → 401", requests.get(API + "/admin/stats").status_code == 401)
    check("pengguna biasa → 403", code(requests.get(API + "/admin/stats", headers=u.h)) == "FORBIDDEN")
    check("/me role user", data(requests.get(API + "/me", headers=u.h))["role"] == "user")
    before = data(A("GET", "/stats"))

    print("== Verifikasi identitas: validasi & antre tinjauan")
    check("bukan gambar ditolak", requests.post(API + "/identity/verify", headers=u.h,
          files={"ktp_image": ("k.jpg", b"%PDF-1.4 bukan foto"), "selfie_image": ("s.jpg", JPG)}).status_code == 400)
    r = submit(u, ktp=PNG)
    check("kirim (PNG + JPEG) → in_review", r.status_code == 201 and data(r)["status"] == "in_review", r.text)
    st = data(requests.get(API + "/identity/status", headers=u.h))
    check("akun masih pending_verification", st["status"] == "pending_verification" and st["verification_status"] == "in_review", str(st))
    check("PIN ditolak sebelum disetujui", code(requests.post(API + "/auth/pin/setup", headers=u.h, json={"pin": u.pin})) == "IDENTITY_NOT_VERIFIED")
    check("kirim ulang saat ditinjau → 409", code(submit(u)) == "REVIEW_PENDING")
    pend = A("GET", "/identity-verifications?status=pending").json()
    mine = [v for v in pend["data"] if v["phone_number"] == u.phone]
    check("muncul di antrean admin", len(mine) == 1 and pend["meta"]["total"] >= 1, str(pend)[:200])
    vid = mine[0]["id"] if mine else str(uuid.uuid4())
    img = A("GET", f"/identity-verifications/{vid}/ktp")
    check("admin melihat foto KTP (PNG asli)", img.status_code == 200 and img.content == PNG and img.headers["Content-Type"] == "image/png")
    check("foto selfie", A("GET", f"/identity-verifications/{vid}/selfie").content == JPG)
    check("pengguna biasa tak bisa lihat foto", requests.get(f"{API}/admin/identity-verifications/{vid}/ktp", headers=u.h).status_code == 403)
    check("stats: pending_reviews bertambah", data(A("GET", "/stats"))["pending_reviews"] >= before["pending_reviews"] + 1)

    print("== Tolak lalu setujui")
    check("alasan terlalu pendek → 400", A("POST", f"/identity-verifications/{vid}/reject", json={"reason": "x"}).status_code == 400)
    reason = "Foto KTP buram, mohon unggah ulang"
    check("tolak", A("POST", f"/identity-verifications/{vid}/reject", json={"reason": reason}).status_code == 200)
    st = data(requests.get(API + "/identity/status", headers=u.h))
    check("pengguna melihat alasan penolakan", st["verification_status"] == "rejected" and st["rejection_reason"] == reason and st["status"] == "pending_verification", str(st))
    check("tinjau ulang yang sudah final → 409", code(A("POST", f"/identity-verifications/{vid}/approve")) == "INVALID_STATE")
    titles = [n["title"] for n in requests.get(API + "/notifications", headers=u.h).json()["data"]]
    check("notifikasi penolakan", "Verifikasi identitas ditolak" in titles, str(titles))
    r = submit(u)
    check("ajukan ulang", r.status_code == 201, r.text)
    vid2 = data(r)["verification_id"]
    check("setujui", A("POST", f"/identity-verifications/{vid2}/approve").status_code == 200)
    st = data(requests.get(API + "/identity/status", headers=u.h))
    check("akun verified", st["status"] == "verified" and st["verification_status"] == "approved", str(st))
    check("kirim lagi setelah verified → 409", code(submit(u)) == "ALREADY_VERIFIED")
    check("PIN kini bisa diatur", requests.post(API + "/auth/pin/setup", headers=u.h, json={"pin": u.pin}).status_code == 200)

    print("== Pesanan & pembubuhan terlihat di admin")
    oid = u.buy(3)
    r = requests.post(f"{API}/orders/{oid}/dev-simulate-payment", headers=u.h, json={"result": "success"})
    check("bayar (simulasi)", r.status_code == 200 and data(r)["status"] == "success", r.text)
    doc = u.upload(make_pdf(2)); pos = u.position(doc, page=2)
    r = u.stamp(doc, pos)
    check("stempel", r.status_code == 200, r.text)
    code_pub = data(r)["public_code"] if r.status_code == 200 else None
    orders = A("GET", "/orders?status=success&limit=100").json()["data"]
    check("pesanan sukses di daftar admin", any(o["id"] == oid and o["phone_number"] == u.phone and o["total_amount"] == 32000 for o in orders))
    stamps = A("GET", "/stamps?status=success&limit=100").json()["data"]
    s = next((x for x in stamps if x["document_id"] == doc), None)
    check("stempel di daftar admin", s is not None and s["public_code"] == code_pub and s["page_number"] == 2 and s["file_name"] == "kontrak-sewa.pdf", str(s))
    after = data(A("GET", "/stats"))
    check("stats: pesanan, pendapatan, stempel bertambah",
          after["paid_orders"] == before["paid_orders"] + 1 and after["revenue"] == before["revenue"] + 32000
          and after["stamps_succeeded"] == before["stamps_succeeded"] + 1 and after["verified_users"] == before["verified_users"] + 1, f"{before} → {after}")
    users = A("GET", f"/users?q={u.phone}").json()
    check("cari pengguna", users["meta"]["total"] == 1 and users["data"][0]["balance"] == 2 and users["data"][0]["documents"] == 1, str(users))
    check("filter tidak dikenal → 400", A("GET", "/users?status=hacker").status_code == 400 and A("GET", "/orders?status=x").status_code == 400)
    check("paginasi dibatasi", A("GET", "/users?limit=1000").json()["meta"]["limit"] == 20)

    print("== Tangguhkan & aktifkan")
    uid = users["data"][0]["id"]
    kept = u.refresh
    old_headers = dict(u.h)
    check("access token masih berlaku sebelum ditangguhkan", requests.get(API + "/me", headers=old_headers).status_code == 200)
    check("tangguhkan", A("POST", f"/users/{uid}/suspend").status_code == 200)
    check("access token lama langsung ditolak", requests.get(API + "/wallet/balance", headers=old_headers).status_code == 401)
    check("login ditolak: ACCOUNT_SUSPENDED", code(u.login()) == "ACCOUNT_SUSPENDED")
    check("sesi dicabut", requests.post(API + "/auth/refresh", json={"refresh_token": kept}).status_code == 401)
    check("password salah tidak membocorkan status", code(u.login("salah-sekali")) == "INVALID_CREDENTIALS")
    check("aktifkan", A("POST", f"/users/{uid}/activate").status_code == 200)
    check("aktifkan lagi → 409", code(A("POST", f"/users/{uid}/activate")) == "INVALID_STATE")
    check("bisa login lagi, kembali verified", u.login().status_code == 200 and data(requests.get(API + "/me", headers=u.h))["status"] == "verified")
    check("admin tak bisa ditangguhkan", code(A("POST", f"/users/{me['id']}/suspend")) == "CANNOT_SUSPEND_ADMIN")
    check("ID ngawur → 404", A("POST", "/users/abc/suspend").status_code == 404 and A("POST", f"/users/{uuid.uuid4()}/suspend").status_code == 404)
    check("verifikasi tak ada → 404", A("POST", f"/identity-verifications/{uuid.uuid4()}/approve").status_code == 404)

    print(f"\n{e2e.passed} lulus, {e2e.failed} gagal")
    sys.exit(1 if e2e.failed else 0)


if __name__ == "__main__":
    main()
