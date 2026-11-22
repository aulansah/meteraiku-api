package stamping

import (
	"crypto/rand"
	"regexp"
)

// Alfabet tanpa karakter ambigu (0/O, 1/I/L). 32 simbol => 5 bit/karakter;
// 12 karakter => 60 bit entropi, tidak dapat ditebak lewat enumerasi.
const publicCodeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

var publicCodeRe = regexp.MustCompile(`^MKU-[2-9A-HJKMNP-Z]{4}-[2-9A-HJKMNP-Z]{4}-[2-9A-HJKMNP-Z]{4}$`)

// GeneratePublicCode menghasilkan kode berformat MKU-XXXX-XXXX-XXXX.
func GeneratePublicCode() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, 0, 17)
	out = append(out, "MKU-"...)
	for i, b := range buf {
		if i > 0 && i%4 == 0 {
			out = append(out, '-')
		}
		out = append(out, publicCodeAlphabet[int(b)%len(publicCodeAlphabet)])
	}
	return string(out), nil
}

// IsValidPublicCode memvalidasi format sebelum menyentuh database.
func IsValidPublicCode(code string) bool { return publicCodeRe.MatchString(code) }
