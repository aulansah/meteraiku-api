package providers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	qrcode "github.com/skip2/go-qrcode"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// StampInput — semua yang dibutuhkan penyedia untuk membubuhkan stempel.
// Posisi dinormalisasi 0..1 terhadap halaman, titik asal kiri-atas.
type StampInput struct {
	PDF        []byte
	PageNumber int
	X, Y       float64
	Width      float64
	PublicCode string // kode publik MeteraiKu, mis. MKU-7K2P-9QXA-4DMW
	VerifyURL  string // isi QR
}

type StampOutput struct {
	ProviderRef      string
	IsFinal          bool   // false => hasil menyusul lewat webhook (provider nyata)
	Status           string // "success" | "failed" (jika IsFinal)
	VerificationCode string // kode milik penyedia
	StampedPDF       []byte
}

// StampingProvider — abstraksi vendor Distributor e-Meterai berlisensi
// PERURI (Phase 6.6, 6.17). Vendor belum dipilih (gap kritis sejak
// Phase 0) — modul `stamping` hanya bergantung pada interface ini.
type StampingProvider interface {
	Submit(ctx context.Context, in StampInput) (StampOutput, error)
}

// MockStampingProvider membubuhkan "Bukti Pembubuhan" MeteraiKu — tanda
// orisinal berisi QR verifikasi — ke halaman dan posisi yang dipilih.
//
// PENTING: ini BUKAN e-Meterai resmi dan tidak memiliki kekuatan hukum
// bea meterai. Penyedia nyata (distributor berlisensi) yang akan
// membubuhkan meterai resmi; tanda QR MeteraiKu tetap dipakai untuk
// verifikasi catatan.
type MockStampingProvider struct{}

func NewMockStampingProvider() *MockStampingProvider { return &MockStampingProvider{} }

const (
	stampMinWidthPt = 90.0 // ±3,2 cm — di bawah ini QR sulit dipindai dari cetakan
	stampMaxWidthPt = 220.0
)

func (m *MockStampingProvider) Submit(ctx context.Context, in StampInput) (StampOutput, error) {
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed

	dims, err := api.PageDims(bytes.NewReader(in.PDF), conf)
	if err != nil {
		return StampOutput{}, fmt.Errorf("pdf tidak dapat dibaca: %w", err)
	}
	if in.PageNumber < 1 || in.PageNumber > len(dims) {
		return StampOutput{}, errors.New("nomor halaman di luar jangkauan")
	}
	page := dims[in.PageNumber-1]

	mark, err := RenderStampMark(in.PublicCode, in.VerifyURL)
	if err != nil {
		return StampOutput{}, err
	}
	b := mark.Bounds()
	wPt := clamp(in.Width*page.Width, stampMinWidthPt, stampMaxWidthPt)
	hPt := wPt * float64(b.Dy()) / float64(b.Dx())
	// Jaga agar tanda tetap di dalam halaman.
	xPt := clamp(in.X*page.Width, 0, page.Width-wPt)
	yTop := clamp(in.Y*page.Height, 0, page.Height-hPt)
	yPt := page.Height - yTop - hPt // PDF: titik asal kiri-bawah

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, mark); err != nil {
		return StampOutput{}, err
	}
	desc := fmt.Sprintf("pos:bl, off:%.2f %.2f, scale:%.5f abs, rot:0, op:1", xPt, yPt, wPt/float64(b.Dx()))
	wm, err := api.ImageWatermarkForReader(&pngBuf, desc, true, false, types.POINTS)
	if err != nil {
		return StampOutput{}, err
	}
	var out bytes.Buffer
	if err := api.AddWatermarks(bytes.NewReader(in.PDF), &out, []string{fmt.Sprint(in.PageNumber)}, wm, conf); err != nil {
		return StampOutput{}, fmt.Errorf("gagal membubuhkan tanda: %w", err)
	}
	return StampOutput{
		ProviderRef:      "mock-" + in.PublicCode,
		IsFinal:          true,
		Status:           "success",
		VerificationCode: "MOCK-" + in.PublicCode,
		StampedPDF:       out.Bytes(),
	}, nil
}

// FailingStampingProvider selalu gagal — untuk menguji/mendemokan jalur
// "pembubuhan gagal, saldo dikembalikan" (ERR-STAMP-02). Hanya dipilih
// lewat STAMPING_PROVIDER=mock-fail di lingkungan local.
type FailingStampingProvider struct{}

func (FailingStampingProvider) Submit(ctx context.Context, in StampInput) (StampOutput, error) {
	return StampOutput{}, errors.New("penyedia tidak tersedia (simulasi)")
}

func clamp(v, lo, hi float64) float64 {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

var (
	markGreen = color.RGBA{0x12, 0x35, 0x29, 0xff}
	markGold  = color.RGBA{0xC9, 0xA2, 0x4B, 0xff}
	markWhite = color.RGBA{0xff, 0xff, 0xff, 0xff}
)

// RenderStampMark menggambar tanda MeteraiKu (desain orisinal, tanpa
// lambang negara): latar hijau, bingkai emas, QR, dan kode publik.
func RenderStampMark(publicCode, verifyURL string) (image.Image, error) {
	const W, H, pad, qrSize = 480, 600, 30, 420

	qr, err := qrcode.New(verifyURL, qrcode.Medium)
	if err != nil {
		return nil, err
	}
	qr.ForegroundColor = markGreen
	qr.BackgroundColor = markWhite

	img := image.NewRGBA(image.Rect(0, 0, W, H))
	draw.Draw(img, img.Bounds(), &image.Uniform{markGold}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(8, 8, W-8, H-8), &image.Uniform{markGreen}, image.Point{}, draw.Src)

	drawTextCentered(img, "METERAIKU", W/2, 22, 4, markGold)
	qrImg := qr.Image(qrSize) // sudah termasuk quiet zone 4 modul
	draw.Draw(img, image.Rect(pad, 86, pad+qrSize, 86+qrSize), qrImg, image.Point{}, draw.Src)
	drawTextCentered(img, publicCode, W/2, 518, 3, markWhite)
	drawTextCentered(img, "Pindai untuk verifikasi", W/2, 562, 2, markGold)
	return img, nil
}

// drawTextCentered menulis teks dengan font bitmap bawaan yang diperbesar
// `scale` kali (tanpa berkas font eksternal).
func drawTextCentered(dst *image.RGBA, text string, cx, top, scale int, c color.Color) {
	face := basicfont.Face7x13
	w := font.MeasureString(face, text).Ceil()
	src := image.NewRGBA(image.Rect(0, 0, w, 13))
	d := font.Drawer{Dst: src, Src: &image.Uniform{c}, Face: face, Dot: fixed.P(0, 11)}
	d.DrawString(text)
	r := image.Rect(cx-w*scale/2, top, cx-w*scale/2+w*scale, top+13*scale)
	xdraw.NearestNeighbor.Scale(dst, r, src, src.Bounds(), xdraw.Over, nil)
}
