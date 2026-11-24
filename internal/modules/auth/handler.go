package auth

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"

	"meteraiku-backend/internal/apierror"
	"meteraiku-backend/internal/middleware"
)

const accessTTL = 15 * time.Minute // [OPEN TECHNICAL QUESTION — Phase 6.42 #5] nilai kerja

var (
	phoneRe = regexp.MustCompile(`^\+?[0-9]{10,15}$`)
	pinRe   = regexp.MustCompile(`^[0-9]{6}$`)
)

type Handler struct {
	repo         *Repository
	otpRepo      *OTPRepository
	loginLimiter *AttemptLimiter
	jwtSecret    string
	// devMode: kode OTP ikut dikembalikan di response karena belum ada
	// SMS gateway (vendor belum dipilih, Phase 6.42 #11). HANYA untuk
	// ENVIRONMENT=local; di lingkungan lain kode hanya dicatat di log server.
	devMode bool
}

func NewHandler(repo *Repository, otpRepo *OTPRepository, loginLimiter *AttemptLimiter, jwtSecret string, devMode bool) *Handler {
	return &Handler{repo: repo, otpRepo: otpRepo, loginLimiter: loginLimiter, jwtSecret: jwtSecret, devMode: devMode}
}

func RegisterRoutes(r chi.Router, h *Handler) {
	r.Route("/auth", func(r chi.Router) {
		r.Post("/register", h.register)              // FR-001
		r.Post("/login", h.login)                    // FR-002
		r.Post("/refresh", h.refresh)                // FR-005
		r.Post("/otp/send", h.sendOTP)               // FR-004
		r.Post("/otp/verify", h.verifyOTP)           // FR-004
		r.Post("/password/forgot", h.forgotPassword) // FR-006
		r.Post("/password/reset", h.resetPassword)   // FR-006
	})
}

// RegisterProtectedRoutes — endpoint yang butuh Bearer token.
func RegisterProtectedRoutes(r chi.Router, h *Handler) {
	// Path ditulis lengkap: chi tidak mengizinkan dua Route("/auth").
	r.Get("/me", h.me)
	r.Post("/auth/pin/setup", h.setupPIN) // FR-007
	r.Post("/auth/logout", h.logout)      // FR-003
}

func (h *Handler) otpPayload(base map[string]any, phone, code string) map[string]any {
	if h.devMode {
		base["dev_otp_code"] = code
	} else {
		// Pengganti sementara SMS gateway. Jangan pernah mengirim kode ke klien.
		log.Printf("[OTP] kode untuk %s: %s (pasang NotificationProvider untuk mengirim SMS)", phone, code)
	}
	return base
}

type credentials struct {
	PhoneNumber string `json:"phone_number"`
	Password    string `json:"password"`
}

// POST /api/v1/auth/register — kontrak Phase 7.5
func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())

	var req credentials
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Body tidak valid", cid, false)
		return
	}
	if !phoneRe.MatchString(req.PhoneNumber) {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Nomor telepon harus 10–15 digit", cid, false)
		return
	}
	if len(req.Password) < 8 || len(req.Password) > 72 {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Password harus 8–72 karakter", cid, false)
		return
	}

	userID, err := h.repo.Register(r.Context(), req.PhoneNumber, req.Password)
	if err != nil {
		if errors.Is(err, ErrPhoneAlreadyRegistered) {
			apierror.Write(w, http.StatusConflict, "PHONE_ALREADY_REGISTERED", "Nomor telepon sudah terdaftar", cid, false)
			return
		}
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal mendaftarkan akun", cid, true)
		return
	}

	code, err := h.otpRepo.Generate(r.Context(), req.PhoneNumber, "register")
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal mengirim OTP", cid, true)
		return
	}
	writeData(w, http.StatusCreated, h.otpPayload(map[string]any{"user_id": userID, "status": "unverified"}, req.PhoneNumber, code))
}

func (h *Handler) issueTokens(w http.ResponseWriter, r *http.Request, userID, refreshToken string) {
	cid := middleware.GetCorrelationID(r.Context())
	accessToken, err := generateAccessToken(userID, h.jwtSecret)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal membuat sesi", cid, true)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"access_token":  accessToken,
		"refresh_token": refreshToken,
		"expires_in":    int(accessTTL.Seconds()),
	})
}

// POST /api/v1/auth/login — kontrak Phase 7.5
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())

	var req credentials
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Body tidak valid", cid, false)
		return
	}
	limitKey := "login:" + req.PhoneNumber
	if h.loginLimiter.Locked(r.Context(), limitKey) {
		apierror.Write(w, http.StatusLocked, apierror.CodeAccountLocked, "Terlalu banyak percobaan gagal. Coba lagi dalam 15 menit", cid, false)
		return
	}

	userID, err := h.repo.Login(r.Context(), req.PhoneNumber, req.Password)
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			h.loginLimiter.Fail(r.Context(), limitKey)
			apierror.Write(w, http.StatusUnauthorized, apierror.CodeInvalidCredentials, "Nomor telepon atau password salah", cid, false)
			return
		}
		if errors.Is(err, ErrSuspended) {
			apierror.Write(w, http.StatusForbidden, "ACCOUNT_SUSPENDED", "Akun Anda ditangguhkan. Silakan hubungi layanan pelanggan", cid, false)
			return
		}
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return
	}
	h.loginLimiter.Reset(r.Context(), limitKey)

	refreshToken, err := h.repo.CreateSession(r.Context(), userID, r.UserAgent())
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal membuat sesi", cid, true)
		return
	}
	h.issueTokens(w, r, userID, refreshToken)
}

// POST /api/v1/auth/refresh — tukar refresh token (sekali pakai) dengan pasangan baru.
func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RefreshToken == "" {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "refresh_token wajib diisi", cid, false)
		return
	}
	userID, newToken, err := h.repo.RotateSession(r.Context(), req.RefreshToken, r.UserAgent())
	if err != nil {
		if errors.Is(err, ErrSessionInvalid) {
			apierror.Write(w, http.StatusUnauthorized, "SESSION_EXPIRED", "Sesi berakhir, silakan masuk kembali", cid, false)
			return
		}
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return
	}
	h.issueTokens(w, r, userID, newToken)
}

// POST /api/v1/auth/logout — mencabut refresh token perangkat ini.
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	cid := middleware.GetCorrelationID(r.Context())
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	var err error
	if req.RefreshToken != "" {
		err = h.repo.RevokeSession(r.Context(), userID, req.RefreshToken)
	} else {
		err = h.repo.RevokeAllSessions(r.Context(), userID)
	}
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return
	}
	writeData(w, http.StatusOK, map[string]any{"logged_out": true})
}

// GET /api/v1/me
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	p, err := h.repo.GetProfile(r.Context(), middleware.GetUserID(r.Context()))
	if err != nil {
		apierror.Write(w, http.StatusUnauthorized, "UNAUTHORIZED", "Akun tidak ditemukan", middleware.GetCorrelationID(r.Context()), false)
		return
	}
	writeData(w, http.StatusOK, p)
}

func generateAccessToken(userID, secret string) (string, error) {
	now := time.Now()
	claims := jwt.MapClaims{"sub": userID, "typ": "access", "exp": now.Add(accessTTL).Unix(), "iat": now.Unix()}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"data": data})
}

// POST /api/v1/auth/pin/setup — hanya setelah verified (BR-003).
func (h *Handler) setupPIN(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	cid := middleware.GetCorrelationID(r.Context())

	var req struct {
		Pin string `json:"pin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !pinRe.MatchString(req.Pin) {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "PIN harus 6 digit angka", cid, false)
		return
	}
	if err := h.repo.SetupPIN(r.Context(), userID, req.Pin); err != nil {
		if errors.Is(err, ErrNotVerified) {
			apierror.Write(w, http.StatusForbidden, apierror.CodeIdentityNotVerified, "Identitas Anda belum terverifikasi", cid, false)
			return
		}
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal menyimpan PIN", cid, true)
		return
	}
	writeData(w, http.StatusOK, map[string]any{"pin_set": true})
}

type otpRequest struct {
	PhoneNumber string `json:"phone_number"`
	OTPCode     string `json:"otp_code"`
	Purpose     string `json:"purpose"` // "register" | "password_reset"
	NewPassword string `json:"new_password"`
}

// POST /api/v1/auth/otp/send — kontrak Phase 7.5
func (h *Handler) sendOTP(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	var req otpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !phoneRe.MatchString(req.PhoneNumber) {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Nomor telepon tidak valid", cid, false)
		return
	}
	if req.Purpose == "" {
		req.Purpose = "register"
	}
	if req.Purpose != "register" && req.Purpose != "password_reset" {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Tujuan OTP tidak dikenal", cid, false)
		return
	}
	if !h.otpRepo.AllowSend(r.Context(), req.PhoneNumber) {
		apierror.Write(w, http.StatusTooManyRequests, "OTP_RATE_LIMITED", "Tunggu sebentar sebelum meminta kode lagi", cid, true)
		return
	}
	code, err := h.otpRepo.Generate(r.Context(), req.PhoneNumber, req.Purpose)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal mengirim OTP", cid, true)
		return
	}
	writeData(w, http.StatusOK, h.otpPayload(map[string]any{"sent": true}, req.PhoneNumber, code))
}

func (h *Handler) writeOTPError(w http.ResponseWriter, err error, cid string) {
	switch {
	case errors.Is(err, ErrOTPExpired):
		apierror.Write(w, http.StatusBadRequest, "OTP_EXPIRED", "Kode OTP sudah kedaluwarsa, silakan kirim ulang", cid, false)
	case errors.Is(err, ErrOTPMaxAttempts):
		apierror.Write(w, http.StatusTooManyRequests, "OTP_MAX_ATTEMPTS", "Terlalu banyak percobaan, silakan kirim ulang kode", cid, false)
	case errors.Is(err, ErrOTPInvalid):
		apierror.Write(w, http.StatusBadRequest, "OTP_INVALID", "Kode OTP tidak sesuai", cid, true)
	default:
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
	}
}

// POST /api/v1/auth/otp/verify — sukses → status 'pending_verification'.
func (h *Handler) verifyOTP(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	var req otpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Body tidak valid", cid, false)
		return
	}
	// Endpoint ini hanya untuk verifikasi pendaftaran; reset password
	// memverifikasi OTP-nya sendiri di /password/reset.
	if err := h.otpRepo.Verify(r.Context(), req.PhoneNumber, "register", req.OTPCode); err != nil {
		h.writeOTPError(w, err, cid)
		return
	}
	if err := h.repo.MarkPhoneVerified(r.Context(), req.PhoneNumber); err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return
	}
	writeData(w, http.StatusOK, map[string]any{"verified": true})
}

// POST /api/v1/auth/password/forgot — selalu 200 agar tidak membocorkan
// apakah sebuah nomor terdaftar.
func (h *Handler) forgotPassword(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	var req otpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !phoneRe.MatchString(req.PhoneNumber) {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Nomor telepon tidak valid", cid, false)
		return
	}
	if !h.otpRepo.AllowSend(r.Context(), req.PhoneNumber) {
		apierror.Write(w, http.StatusTooManyRequests, "OTP_RATE_LIMITED", "Tunggu sebentar sebelum meminta kode lagi", cid, true)
		return
	}
	code, err := h.otpRepo.Generate(r.Context(), req.PhoneNumber, "password_reset")
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal mengirim OTP", cid, true)
		return
	}
	writeData(w, http.StatusOK, h.otpPayload(map[string]any{"sent": true}, req.PhoneNumber, code))
}

// POST /api/v1/auth/password/reset
func (h *Handler) resetPassword(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	var req otpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Body tidak valid", cid, false)
		return
	}
	if len(req.NewPassword) < 8 || len(req.NewPassword) > 72 {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Password harus 8–72 karakter", cid, false)
		return
	}
	if err := h.otpRepo.Verify(r.Context(), req.PhoneNumber, "password_reset", req.OTPCode); err != nil {
		h.writeOTPError(w, err, cid)
		return
	}
	if _, err := h.repo.ResetPassword(r.Context(), req.PhoneNumber, req.NewPassword); err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return
	}
	h.loginLimiter.Reset(r.Context(), "login:"+req.PhoneNumber)
	writeData(w, http.StatusOK, map[string]any{"reset": true})
}
