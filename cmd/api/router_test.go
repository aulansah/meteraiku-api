package main

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"meteraiku-backend/internal/config"
	"meteraiku-backend/internal/modules/admin"
	"meteraiku-backend/internal/modules/auth"
	"meteraiku-backend/internal/modules/document"
	"meteraiku-backend/internal/modules/identity"
	"meteraiku-backend/internal/modules/notification"
	"meteraiku-backend/internal/modules/payment"
	"meteraiku-backend/internal/modules/stamping"
	"meteraiku-backend/internal/modules/wallet"
	"meteraiku-backend/internal/webui"
)

// Rute di luar /api/v1 yang memang tidak masuk spesifikasi API.
var nonAPI = map[string]bool{"/healthz": true, "/v/{code}": true, "/docs": true, "/docs/assets": true, "/openapi.yaml": true}

var regexParam = regexp.MustCompile(`\{(\w+):([^}]+)\}`)

// codeRoutes menelusuri router sungguhan (dependensi nil cukup: tidak ada request yang dijalankan).
func codeRoutes(t *testing.T) []string {
	cfg := config.Config{Environment: "local", JWTSecret: "x"}
	h := handlers{
		auth:         auth.NewHandler(nil, nil, nil, "x", true),
		wallet:       wallet.NewHandler(nil),
		stamping:     stamping.NewHandler(nil, nil, nil, nil, nil, nil, nil, ""),
		document:     document.NewHandler(nil),
		payment:      payment.NewHandler(nil, nil, nil, true), // devMode: rute simulasi ikut terdaftar
		identity:     identity.NewHandler(nil),
		notification: notification.NewHandler(nil),
		admin:        admin.NewHandler(nil, nil, nil, nil),
	}
	router := newRouter(cfg, h, func(context.Context) error { return nil }).(chi.Routes)

	var out []string
	err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.TrimSuffix(strings.ReplaceAll(route, "/*", ""), "/")
		if nonAPI[route] {
			return nil
		}
		if !strings.HasPrefix(route, "/api/v1") {
			t.Errorf("rute di luar /api/v1 belum diklasifikasikan: %s %s", method, route)
			return nil
		}
		route = strings.TrimPrefix(route, "/api/v1")
		// {image:ktp|selfie} → dua path eksplisit seperti di spesifikasi.
		if m := regexParam.FindStringSubmatch(route); m != nil {
			for _, alt := range strings.Split(m[2], "|") {
				out = append(out, method+" "+strings.Replace(route, m[0], alt, 1))
			}
			return nil
		}
		out = append(out, method+" "+route)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// specRoutes membaca bagian `paths:` openapi.yaml (format berkas ini dijaga konsisten).
func specRoutes(t *testing.T) []string {
	pathRe := regexp.MustCompile(`^  (/\S*):\s*$`)
	methodRe := regexp.MustCompile(`^    (get|post|put|patch|delete):\s*$`)
	var out []string
	current, inPaths := "", false
	sc := bufio.NewScanner(bytes.NewReader(webui.OpenAPI()))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "paths:":
			inPaths = true
		case inPaths && len(line) > 0 && line[0] != ' ' && line[0] != '#':
			inPaths = false
		case inPaths:
			if m := pathRe.FindStringSubmatch(line); m != nil {
				current = m[1]
			} else if m := methodRe.FindStringSubmatch(line); m != nil {
				out = append(out, strings.ToUpper(m[1])+" "+current)
			}
		}
	}
	sort.Strings(out)
	return out
}

func TestOpenAPICoversEveryRoute(t *testing.T) {
	code, spec := codeRoutes(t), specRoutes(t)
	if len(code) < 40 {
		t.Fatalf("hanya %d rute terbaca dari router — penelusuran bermasalah", len(code))
	}
	inSpec := map[string]bool{}
	for _, s := range spec {
		inSpec[s] = true
	}
	inCode := map[string]bool{}
	for _, c := range code {
		inCode[c] = true
		if !inSpec[c] {
			t.Errorf("rute belum didokumentasikan di openapi.yaml: %s", c)
		}
	}
	for _, s := range spec {
		if !inCode[s] {
			t.Errorf("openapi.yaml mendokumentasikan rute yang tidak ada: %s", s)
		}
	}
	t.Logf("%d rute API cocok dengan spesifikasi", len(code))
}
