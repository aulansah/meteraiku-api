package providers

import (
	"context"
	"os"
	"testing"
)

// Uji nyata: bubuhkan tanda ke PDF contoh. Set STAMP_TEST_PDF ke berkas PDF;
// hasil ditulis ke STAMP_TEST_OUT bila diisi (untuk diperiksa/di-scan).
func TestMockStampingProviderStampsPDF(t *testing.T) {
	path := os.Getenv("STAMP_TEST_PDF")
	if path == "" {
		t.Skip("STAMP_TEST_PDF tidak diisi")
	}
	pdf, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := CountPages(pdf); n < 1 {
		t.Fatalf("CountPages = %d", n)
	}
	out, err := NewMockStampingProvider().Submit(context.Background(), StampInput{
		PDF: pdf, PageNumber: 1, X: 0.08, Y: 0.70, Width: 0.22,
		PublicCode: "MKU-7K2P-9QXA-4DMW", VerifyURL: "http://localhost:8080/v/MKU-7K2P-9QXA-4DMW",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.IsFinal || out.Status != "success" || len(out.StampedPDF) <= len(pdf) {
		t.Fatalf("hasil tidak sesuai: final=%v status=%s len=%d", out.IsFinal, out.Status, len(out.StampedPDF))
	}
	if CountPages(out.StampedPDF) != CountPages(pdf) {
		t.Fatal("jumlah halaman berubah")
	}
	if p := os.Getenv("STAMP_TEST_OUT"); p != "" {
		os.WriteFile(p, out.StampedPDF, 0o644)
	}
}

func TestSubmitRejectsBadPage(t *testing.T) {
	path := os.Getenv("STAMP_TEST_PDF")
	if path == "" {
		t.Skip("STAMP_TEST_PDF tidak diisi")
	}
	pdf, _ := os.ReadFile(path)
	if _, err := NewMockStampingProvider().Submit(context.Background(), StampInput{PDF: pdf, PageNumber: 99, PublicCode: "X", VerifyURL: "http://x"}); err == nil {
		t.Fatal("halaman 99 seharusnya ditolak")
	}
	if _, err := NewMockStampingProvider().Submit(context.Background(), StampInput{PDF: []byte("bukan pdf"), PageNumber: 1, PublicCode: "X", VerifyURL: "http://x"}); err == nil {
		t.Fatal("non-PDF seharusnya ditolak")
	}
}

func TestWebhookSignature(t *testing.T) {
	p := NewMockPaymentProcessor("rahasia")
	body := []byte(`{"provider_reference_id":"a","status":"success"}`)
	sig := p.SignWebhook(body)
	if !p.VerifyWebhookSignature(body, sig) {
		t.Fatal("tanda tangan sah ditolak")
	}
	for _, bad := range []string{"", "zz", "00", sig[:len(sig)-2] + "00"} {
		if p.VerifyWebhookSignature(body, bad) {
			t.Fatalf("tanda tangan palsu diterima: %q", bad)
		}
	}
	if NewMockPaymentProcessor("lain").VerifyWebhookSignature(body, sig) {
		t.Fatal("kunci berbeda seharusnya menolak")
	}
}
