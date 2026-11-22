#!/usr/bin/env python3
"""Uji jalur gagal. Tahap 1 dijalankan terhadap backend dengan
STAMPING_PROVIDER=mock-fail; tahap 2 terhadap backend normal.

    python3 tests/e2e_failure.py fail  state.json   # server mock-fail
    python3 tests/e2e_failure.py retry state.json   # server normal
"""
import json, sys, uuid
import requests
import e2e
from e2e import API, User, check, code, data, make_pdf, webhook

stage, path = sys.argv[1], sys.argv[2]
if stage == "fail":
    u = User(); u.register_and_login(); u.verify_identity_and_pin()
    webhook(u.buy(1))
    doc = u.upload(make_pdf(1)); pos = u.position(doc)
    check("saldo awal 1", u.balance() == (1, 0))
    r = u.stamp(doc, pos)
    check("penyedia gagal → 503 retryable", r.status_code == 503 and code(r) == "PROVIDER_UNAVAILABLE" and r.json()["error"]["retryable"] is True, r.text)
    check("saldo dikembalikan penuh", u.balance() == (1, 0), str(u.balance()))
    st = data(requests.get(f"{API}/documents/{doc}/stamp-status", headers=u.h))
    check("status failed, tanpa kode publik", st["status"] == "failed" and st["public_code"] is None and st["failure_reason"], str(st))
    check("dokumen failed, belum bertanda", data(requests.get(f"{API}/documents/{doc}", headers=u.h))["status"] == "failed")
    check("berkas hasil tidak ada", requests.get(f"{API}/documents/{doc}/file", headers=u.h).status_code == 404)
    hist = sorted((t["type"], t["amount"]) for t in data(requests.get(API + "/wallet/history", headers=u.h)))
    check("riwayat: beli +1, pakai −1, kembali +1", hist == [("purchase", 1), ("release", 1), ("reserve", -1)], str(hist))
    titles = [n["title"] for n in requests.get(API + "/notifications", headers=u.h).json()["data"]]
    check("notifikasi gagal terkirim", "Pembubuhan gagal" in titles, str(titles))
    json.dump({"phone": u.phone, "pw": u.pw, "doc": doc, "pos": pos}, open(path, "w"))
else:
    s = json.load(open(path))
    u = User(); u.phone, u.pw = s["phone"], s["pw"]; u.login()
    r = u.stamp(s["doc"], s["pos"])
    check("coba lagi setelah gagal → sukses", r.status_code == 200 and data(r)["status"] == "success", r.text)
    check("saldo terpakai 1", u.balance() == (0, 0), str(u.balance()))
    pdf = requests.get(f"{API}/documents/{s['doc']}/file", headers=u.h).content
    check("QR terbaca", e2e.decode_qr(pdf, 0) == data(r)["verify_url"])
print(f"{e2e.passed} lulus, {e2e.failed} gagal")
sys.exit(1 if e2e.failed else 0)
