#!/usr/bin/env python3
"""Uji end-to-end MeteraiKu terhadap backend yang sedang berjalan.

    pip install requests pymupdf opencv-contrib-python-headless
    BASE=http://localhost:8080 WEBHOOK_SECRET=dev-webhook-secret python3 tests/e2e.py

Butuh ENVIRONMENT=local (OTP dikembalikan di response) dan Redis kosong dari
kunci percobaan sebelumnya (skrip memakai nomor telepon acak).
"""
import hashlib, hmac, io, json, os, random, sys, threading, uuid
import requests

BASE = os.environ.get("BASE", "http://localhost:8080")
API = BASE + "/api/v1"
SECRET = os.environ.get("WEBHOOK_SECRET", "dev-webhook-secret").encode()
passed = failed = 0


def check(name, cond, detail=""):
    global passed, failed
    if cond:
        passed += 1
        print(f"  ok   {name}")
    else:
        failed += 1
        print(f"  FAIL {name}  {detail}")


def code(r):
    try:
        return r.json().get("error", {}).get("code")
    except Exception:
        return None


def data(r):
    return r.json()["data"]


def make_pdf(pages=3):
    import fitz
    d = fitz.open()
    for i in range(pages):
        p = d.new_page(width=595, height=842)
        p.insert_text((72, 100), f"SURAT PERJANJIAN - halaman {i+1}", fontsize=16)
        for k in range(10):
            p.insert_text((72, 150 + k * 22), "Isi perjanjian contoh untuk pengujian otomatis.", fontsize=11)
    return d.tobytes()


def decode_qr(pdf_bytes, page=0):
    import cv2, fitz, numpy as np
    pix = fitz.open(stream=pdf_bytes, filetype="pdf")[page].get_pixmap(dpi=150)
    img = cv2.imdecode(np.frombuffer(pix.tobytes("png"), np.uint8), cv2.IMREAD_COLOR)
    try:
        out = cv2.wechat_qrcode_WeChatQRCode().detectAndDecode(img)[0]
        if out:
            return out[0]
    except Exception:
        pass
    return cv2.QRCodeDetector().detectAndDecode(img)[0]


class User:
    def __init__(self):
        self.phone = "08" + "".join(random.choice("0123456789") for _ in range(10))
        self.pw = "rahasia-" + uuid.uuid4().hex[:6]
        self.pin = "246810"
        self.access = self.refresh = None

    @property
    def h(self):
        return {"Authorization": "Bearer " + self.access}

    def register_and_login(self):
        r = requests.post(API + "/auth/register", json={"phone_number": self.phone, "password": self.pw})
        assert r.status_code == 201, r.text
        otp = data(r)["dev_otp_code"]
        r = requests.post(API + "/auth/otp/verify", json={"phone_number": self.phone, "otp_code": otp})
        assert r.status_code == 200, r.text
        self.login()

    def login(self, pw=None):
        r = requests.post(API + "/auth/login", json={"phone_number": self.phone, "password": pw or self.pw})
        if r.status_code == 200:
            self.access, self.refresh = data(r)["access_token"], data(r)["refresh_token"]
        return r

    def verify_identity_and_pin(self):
        jpg = b"\xff\xd8\xff\xe0" + b"0" * 200
        r = requests.post(API + "/identity/verify", headers=self.h,
                          files={"ktp_image": ("ktp.jpg", jpg, "image/jpeg"), "selfie_image": ("s.jpg", jpg, "image/jpeg")})
        assert r.status_code == 201, r.text
        r = requests.post(API + "/auth/pin/setup", headers=self.h, json={"pin": self.pin})
        assert r.status_code == 200, r.text

    def balance(self):
        d = data(requests.get(API + "/wallet/balance", headers=self.h))
        return d["balance"], d["reserved_balance"]

    def upload(self, pdf):
        r = requests.post(API + "/documents/", headers=self.h, files={"file": ("kontrak-sewa.pdf", pdf, "application/pdf")})
        assert r.status_code == 201, r.text
        return data(r)["id"]

    def position(self, doc, page=1, x=0.08, y=0.70):
        r = requests.post(f"{API}/documents/{doc}/stamp-position", headers=self.h,
                          json={"page_number": page, "x": x, "y": y, "width": 0.22, "height": 0.2})
        assert r.status_code == 200, r.text
        return data(r)["stamp_position_id"]

    def stamp(self, doc, pos, pin=None, key=None):
        return requests.post(f"{API}/documents/{doc}/stamp", headers={**self.h, "Idempotency-Key": key or "stamp-" + uuid.uuid4().hex},
                             json={"stamp_position_id": pos, "pin": pin or self.pin})

    def buy(self, qty):
        r = requests.post(API + "/orders/", headers={**self.h, "Idempotency-Key": "order-" + uuid.uuid4().hex}, json={"quantity": qty})
        assert r.status_code == 201, r.text
        oid = data(r)["id"]
        r = requests.post(f"{API}/orders/{oid}/pay", headers=self.h, json={"payment_method": "virtual_account"})
        assert r.status_code == 200, r.text
        return oid


def webhook(order_id, status="success", sig=None):
    body = json.dumps({"provider_reference_id": "mock-ref-" + order_id, "status": status}).encode()
    if sig is None:
        sig = hmac.new(SECRET, body, hashlib.sha256).hexdigest()
    return requests.post(API + "/webhooks/payment-callback", data=body, headers={"X-Signature": sig, "Content-Type": "application/json"})


def main():
    pdf = make_pdf()
    print("== Kesehatan & pendaftaran")
    check("healthz", requests.get(BASE + "/healthz").status_code == 200)
    a = User()
    check("nomor telepon tidak valid ditolak", requests.post(API + "/auth/register", json={"phone_number": "abc", "password": "12345678"}).status_code == 400)
    check("password pendek ditolak", requests.post(API + "/auth/register", json={"phone_number": a.phone, "password": "123"}).status_code == 400)
    r = requests.post(API + "/auth/register", json={"phone_number": a.phone, "password": a.pw})
    check("daftar", r.status_code == 201 and "dev_otp_code" in data(r), r.text)
    otp = data(r)["dev_otp_code"]
    check("daftar ganda ditolak", code(requests.post(API + "/auth/register", json={"phone_number": a.phone, "password": a.pw})) == "PHONE_ALREADY_REGISTERED")
    wrong = "000000" if otp != "000000" else "111111"
    check("OTP salah ditolak", code(requests.post(API + "/auth/otp/verify", json={"phone_number": a.phone, "otp_code": wrong})) == "OTP_INVALID")
    check("OTP benar", requests.post(API + "/auth/otp/verify", json={"phone_number": a.phone, "otp_code": otp}).status_code == 200)
    check("OTP tidak bisa dipakai ulang", requests.post(API + "/auth/otp/verify", json={"phone_number": a.phone, "otp_code": otp}).status_code == 400)

    print("== Sesi")
    check("login password salah", code(a.login("salah-salah")) == "INVALID_CREDENTIALS")
    check("login", a.login().status_code == 200)
    me = data(requests.get(API + "/me", headers=a.h))
    check("/me", me["status"] == "pending_verification" and me["pin_set"] is False, str(me))
    check("tanpa token ditolak", requests.get(API + "/me").status_code == 401)
    check("refresh token bukan access token", requests.get(API + "/me", headers={"Authorization": "Bearer " + a.refresh}).status_code == 401)
    old_refresh = a.refresh
    r = requests.post(API + "/auth/refresh", json={"refresh_token": old_refresh})
    check("refresh", r.status_code == 200, r.text)
    a.access, a.refresh = data(r)["access_token"], data(r)["refresh_token"]
    check("refresh token lama hangus", code(requests.post(API + "/auth/refresh", json={"refresh_token": old_refresh})) == "SESSION_EXPIRED")
    check("token baru berlaku", requests.get(API + "/me", headers=a.h).status_code == 200)

    print("== Identitas & PIN")
    check("PIN sebelum verifikasi ditolak", code(requests.post(API + "/auth/pin/setup", headers=a.h, json={"pin": a.pin})) == "IDENTITY_NOT_VERIFIED")
    jpg = b"\xff\xd8\xff\xe0" + b"0" * 200
    r = requests.post(API + "/identity/verify", headers=a.h, files={"ktp_image": ("k.jpg", jpg), "selfie_image": ("s.jpg", jpg)})
    check("kirim verifikasi identitas", r.status_code == 201, r.text)
    check("status verified", data(requests.get(API + "/identity/status", headers=a.h))["status"] == "verified")
    check("PIN non-angka ditolak", requests.post(API + "/auth/pin/setup", headers=a.h, json={"pin": "abc123"}).status_code == 400)
    check("atur PIN", requests.post(API + "/auth/pin/setup", headers=a.h, json={"pin": a.pin}).status_code == 200)
    check("saldo awal 0", a.balance() == (0, 0))

    print("== Dokumen")
    check("non-PDF ditolak", code(requests.post(API + "/documents/", headers=a.h, files={"file": ("a.pdf", b"bukan pdf sama sekali")})) == "UNSUPPORTED_FORMAT")
    check("PDF rusak ditolak", code(requests.post(API + "/documents/", headers=a.h, files={"file": ("a.pdf", b"%PDF-1.4 rusak")})) == "CORRUPT_PDF")
    doc = a.upload(pdf)
    d = data(requests.get(f"{API}/documents/{doc}", headers=a.h))
    check("unggah + jumlah halaman dihitung", d["page_count"] == 3 and d["status"] == "uploaded" and d["is_stamped"] is False, str(d))
    check("daftar dokumen", any(x["id"] == doc for x in data(requests.get(API + "/documents/", headers=a.h))))
    check("berkas hasil belum ada", requests.get(f"{API}/documents/{doc}/file", headers=a.h).status_code == 404)
    check("unduh asli identik", requests.get(f"{API}/documents/{doc}/file?variant=original", headers=a.h).content == pdf)

    print("== Posisi stempel")
    P = lambda body: requests.post(f"{API}/documents/{doc}/stamp-position", headers=a.h, json=body)
    check("halaman tak ada ditolak", P({"page_number": 9, "x": .1, "y": .1, "width": .2, "height": .2}).status_code == 422)
    check("di luar halaman ditolak", P({"page_number": 1, "x": .9, "y": .1, "width": .2, "height": .2}).status_code == 422)
    r = P({"page_number": 1, "x": .7, "y": .75, "width": .2, "height": .2})
    check("menimpa tanda tangan ditolak", code(r) == "POSITION_OVERLAPS_SIGNATURE", r.text)
    bad_pos = None
    pos = a.position(doc)

    print("== Saldo tidak cukup")
    r = a.stamp(doc, pos)
    check("stempel tanpa saldo → 402", code(r) == "INSUFFICIENT_BALANCE", r.text)
    check("saldo & dokumen tidak berubah", a.balance() == (0, 0) and data(requests.get(f"{API}/documents/{doc}", headers=a.h))["status"] == "uploaded")

    print("== Pembelian & pembayaran")
    check("tanpa Idempotency-Key ditolak", code(requests.post(API + "/orders/", headers=a.h, json={"quantity": 1})) == "IDEMPOTENCY_KEY_REQUIRED")
    check("jumlah 0 ditolak", requests.post(API + "/orders/", headers={**a.h, "Idempotency-Key": "k-" + uuid.uuid4().hex}, json={"quantity": 0}).status_code == 400)
    key = "order-" + uuid.uuid4().hex
    r = requests.post(API + "/orders/", headers={**a.h, "Idempotency-Key": key}, json={"quantity": 2})
    order = data(r)
    check("buat pesanan", r.status_code == 201 and order["total_amount"] == 2 * 10000 + 2000, r.text)
    r2 = requests.post(API + "/orders/", headers={**a.h, "Idempotency-Key": key}, json={"quantity": 2})
    check("kunci sama → pesanan sama", r2.status_code == 200 and data(r2)["id"] == order["id"])
    oid = order["id"]
    check("metode tak dikenal ditolak", requests.post(f"{API}/orders/{oid}/pay", headers=a.h, json={"payment_method": "x"}).status_code == 400)
    r = requests.post(f"{API}/orders/{oid}/pay", headers=a.h, json={"payment_method": "virtual_account"})
    check("bayar → pending + nominal dari server", r.status_code == 200 and data(r)["total_amount"] == 22000, r.text)
    check("webhook tanpa tanda tangan ditolak", webhook(oid, sig="").status_code == 401)
    check("webhook tanda tangan palsu ditolak", webhook(oid, sig="ab" * 32).status_code == 401)
    check("saldo belum bertambah", a.balance() == (0, 0))
    check("webhook sah diterima", webhook(oid).status_code == 200)
    check("saldo +2", a.balance() == (2, 0), str(a.balance()))
    webhook(oid); webhook(oid)
    check("webhook ganda tidak mengkredit lagi", a.balance() == (2, 0), str(a.balance()))
    check("pesanan lunas tak bisa dibayar ulang", code(requests.post(f"{API}/orders/{oid}/pay", headers=a.h, json={"payment_method": "qris"})) == "ORDER_NOT_PAYABLE")
    webhook(oid)
    check("tetap 2 setelah percobaan bayar ulang", a.balance() == (2, 0) and data(requests.get(f"{API}/orders/{oid}/status", headers=a.h))["status"] == "success")
    oid2 = a.buy(5)
    r = requests.post(f"{API}/orders/{oid2}/dev-simulate-payment", headers=a.h, json={"result": "failed"})
    check("simulasi gagal → failed, saldo tetap", r.status_code == 200 and data(r)["status"] == "failed" and a.balance() == (2, 0), r.text)
    webhook(oid2, "failed")
    check("webhook sukses datang terlambat tetap dihormati", webhook(oid2).status_code == 200 and a.balance() == (7, 0), str(a.balance()))

    print("== Pembubuhan")
    r = a.stamp(doc, pos, pin="999999")
    check("PIN salah ditolak, saldo utuh", code(r) == "PIN_INCORRECT" and a.balance() == (7, 0), r.text)
    check("tanpa Idempotency-Key ditolak", requests.post(f"{API}/documents/{doc}/stamp", headers=a.h, json={"stamp_position_id": pos, "pin": a.pin}).status_code == 400)
    key = "stamp-" + uuid.uuid4().hex
    r = a.stamp(doc, pos, key=key)
    res = data(r) if r.status_code == 200 else {}
    check("stempel sukses", r.status_code == 200 and res.get("status") == "success" and res.get("public_code", "").startswith("MKU-"), r.text)
    check("saldo −1, tidak ada yang tertahan", a.balance() == (6, 0), str(a.balance()))
    r2 = a.stamp(doc, pos, key=key)
    check("kunci sama → hasil sama, saldo tetap", r2.status_code == 200 and data(r2)["public_code"] == res["public_code"] and a.balance() == (6, 0))
    r3 = a.stamp(doc, pos)
    check("stempel ulang dokumen selesai ditolak", code(r3) == "DOCUMENT_ALREADY_STAMPED" and a.balance() == (6, 0), r3.text)
    st = data(requests.get(f"{API}/documents/{doc}/stamp-status", headers=a.h))
    check("stamp-status", st["status"] == "success" and st["verify_url"] == res["verify_url"])

    print("== Unduh, pindai QR, verifikasi")
    f = requests.get(f"{API}/documents/{doc}/file", headers=a.h)
    stamped = f.content
    check("unduh berkas bertanda", f.status_code == 200 and stamped[:5] == b"%PDF-" and stamped != pdf and "bermeterai" in f.headers.get("Content-Disposition", ""))
    scanned = decode_qr(stamped, 0)
    check("QR di PDF terbaca dan = verify_url", scanned == res["verify_url"], f"scan={scanned!r} want={res['verify_url']!r}")
    pg = requests.get(scanned) if scanned else None
    check("halaman hasil scan terbuka", pg is not None and pg.status_code == 200 and "Verifikasi Stempel" in pg.text)
    v = requests.get(f"{API}/verify/{res['public_code']}")
    vd = data(v) if v.status_code == 200 else {}
    check("verifikasi: terdaftar", vd.get("valid") is True and vd.get("page_number") == 1 and vd.get("file_hint") == "kon***.pdf", v.text)
    check("sidik jari cocok dengan berkas", vd.get("sha256") == hashlib.sha256(stamped).hexdigest())
    check("verifikasi tidak membocorkan pemilik", not ({"user_id", "phone_number", "file_name", "file_url"} & set(vd)))
    check("kode ngawur → 404", requests.get(API + "/verify/MKU-AAAA-BBBB-CCCC").status_code == 404 and requests.get(API + "/verify/MOCK-1-80").status_code == 404)
    check("kode huruf kecil diterima", requests.get(f"{API}/verify/{res['public_code'].lower()}").status_code == 200)
    dd = data(requests.get(f"{API}/documents/{doc}", headers=a.h))
    check("detail dokumen memuat kode publik", dd["status"] == "completed" and dd["is_stamped"] and dd["public_code"] == res["public_code"])

    print("== Balapan dua permintaan stempel")
    doc2 = a.upload(pdf); pos2 = a.position(doc2, page=2)
    before = a.balance()
    out = []
    ts = [threading.Thread(target=lambda: out.append(a.stamp(doc2, pos2))) for _ in range(4)]
    [t.start() for t in ts]; [t.join() for t in ts]
    oks = [r for r in out if r.status_code == 200]
    check("tepat satu yang lolos", len(oks) == 1 and all(code(r) == "DOCUMENT_ALREADY_STAMPED" for r in out if r.status_code != 200), str([r.status_code for r in out]))
    check("saldo hanya berkurang 1", a.balance() == (before[0] - 1, 0), str(a.balance()))
    check("QR halaman 2 terbaca", decode_qr(requests.get(f"{API}/documents/{doc2}/file", headers=a.h).content, 1) == data(oks[0])["verify_url"] if oks else False)

    print("== Isolasi antar pengguna")
    b = User(); b.register_and_login(); b.verify_identity_and_pin()
    for name, r in [
        ("detail", requests.get(f"{API}/documents/{doc}", headers=b.h)),
        ("berkas", requests.get(f"{API}/documents/{doc}/file", headers=b.h)),
        ("berkas asli", requests.get(f"{API}/documents/{doc}/file?variant=original", headers=b.h)),
        ("pratinjau", requests.get(f"{API}/documents/{doc}/preview", headers=b.h)),
        ("stamp-status", requests.get(f"{API}/documents/{doc}/stamp-status", headers=b.h)),
        ("stamp-position", requests.post(f"{API}/documents/{doc}/stamp-position", headers=b.h, json={"page_number": 1, "x": .1, "y": .1, "width": .2, "height": .2})),
        ("stamp", b.stamp(doc, pos)),
        ("status pesanan", requests.get(f"{API}/orders/{oid}/status", headers=b.h)),
        ("bayar pesanan", requests.post(f"{API}/orders/{oid}/pay", headers=b.h, json={"payment_method": "qris"})),
        ("simulasi pesanan", requests.post(f"{API}/orders/{oid}/dev-simulate-payment", headers=b.h, json={})),
    ]:
        check(f"B → {name} milik A = 404", r.status_code == 404, f"{r.status_code} {r.text[:80]}")
    check("dokumen B kosong", data(requests.get(API + "/documents/", headers=b.h)) == [])
    docb = b.upload(pdf)
    check("posisi dokumen A tak bisa dipakai di dokumen B", b.stamp(docb, pos).status_code == 422)
    check("ID bukan UUID → 404, bukan 500", requests.get(API + "/documents/abc", headers=a.h).status_code == 404 and requests.get(API + "/orders/abc/status", headers=a.h).status_code == 404)

    print("== Notifikasi & riwayat")
    n = requests.get(API + "/notifications/", headers=a.h).json()
    titles = [x["title"] for x in n["data"]]
    check("notifikasi pembayaran & stempel ada", "Pembayaran berhasil" in titles and "Dokumen berhasil dibubuhi" in titles and n["meta"]["unread_count"] >= 2, str(titles))
    check("POST read-all tidak ada (harus PATCH)", requests.post(API + "/notifications/read-all", headers=a.h).status_code == 405)
    check("PATCH read-all", requests.patch(API + "/notifications/read-all", headers=a.h).status_code == 200 and requests.get(API + "/notifications/", headers=a.h).json()["meta"]["unread_count"] == 0)
    hist = data(requests.get(API + "/wallet/history", headers=a.h))
    kinds = sorted((t["type"], t["amount"]) for t in hist)
    check("riwayat: beli +2, +5, pakai −1, −1; tanpa baris ganda", kinds == [("purchase", 2), ("purchase", 5), ("reserve", -1), ("reserve", -1)], str(kinds))
    check("jumlah riwayat = saldo", sum(t["amount"] for t in hist) == a.balance()[0])

    print("== Kunci PIN")
    posb = b.position(docb)
    codes = [code(b.stamp(docb, posb, pin="111111")) for _ in range(5)]
    check("5 PIN salah → terkunci", codes[:4] == ["PIN_INCORRECT"] * 4 and codes[4] == "PIN_LOCKED", str(codes))
    check("PIN benar pun ditolak saat terkunci", code(b.stamp(docb, posb)) == "PIN_LOCKED")

    print("== Keluar & reset password")
    check("logout", requests.post(API + "/auth/logout", headers=a.h, json={"refresh_token": a.refresh}).status_code == 200)
    check("refresh setelah logout ditolak", requests.post(API + "/auth/refresh", json={"refresh_token": a.refresh}).status_code == 401)
    a.login(); kept = a.refresh
    r = requests.post(API + "/auth/password/forgot", json={"phone_number": a.phone})
    check("lupa password → OTP", r.status_code == 200 and "dev_otp_code" in data(r), r.text)
    newpw = "baru-" + uuid.uuid4().hex[:8]
    check("OTP reset tak berlaku untuk verifikasi daftar", requests.post(API + "/auth/otp/verify", json={"phone_number": a.phone, "otp_code": data(r)["dev_otp_code"]}).status_code == 400)
    check("reset password", requests.post(API + "/auth/password/reset", json={"phone_number": a.phone, "otp_code": data(r)["dev_otp_code"], "new_password": newpw}).status_code == 200)
    check("password lama ditolak, baru diterima", a.login().status_code == 401 and a.login(newpw).status_code == 200)
    check("sesi lama dicabut saat reset", requests.post(API + "/auth/refresh", json={"refresh_token": kept}).status_code == 401)
    check("nomor tak terdaftar tidak dibedakan", requests.post(API + "/auth/password/forgot", json={"phone_number": "0899" + "".join(random.choice("0123456789") for _ in range(8))}).status_code == 200)

    print("== Kunci login")
    c = User(); c.register_and_login()
    codes = [c.login("salah-terus").status_code for _ in range(6)]
    check("5 gagal → 423", codes[:5] == [401] * 5 and codes[5] == 423, str(codes))
    check("password benar pun ditolak saat terkunci", c.login().status_code == 423)

    print(f"\n{passed} lulus, {failed} gagal")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
