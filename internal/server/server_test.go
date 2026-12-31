package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Luck9Star/mhtml-server/internal/mhtmlbin"
	"github.com/Luck9Star/mhtml-server/internal/renderer"
	"github.com/Luck9Star/mhtml-server/internal/themes"
)

func newTestServer(t *testing.T, cfg Config) *Server {
	t.Helper()
	cache := t.TempDir()
	bin, err := mhtmlbin.Extract(cache)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	tm, err := themes.NewManager(cache, "")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	rend := renderer.New(bin, tm, renderer.Config{})
	return New(bin, tm, rend, cfg)
}

func TestHealthAndMetaEndpoints(t *testing.T) {
	srv := newTestServer(t, Config{ServerVersion: "0.1.0-test"})

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != 200 || rec.Body.String() != "ok" {
		t.Fatalf("/healthz = %d %q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", nil))
	if rec.Code != 405 {
		t.Fatalf("POST /healthz = %d, want 405", rec.Code)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != 200 || rec.Body.String() != "ok" {
		t.Fatalf("/readyz = %d %q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/version", nil))
	if rec.Code != 200 {
		t.Fatalf("/v1/version = %d", rec.Code)
	}
	var ver map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &ver); err != nil {
		t.Fatal(err)
	}
	if ver["server_version"] != "0.1.0-test" || ver["api_version"] != "v1" || ver["mhtml_version"] != "0.8.0" || len(ver["mhtml_sha256"]) != 64 {
		t.Fatalf("unexpected version payload: %+v", ver)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/themes", nil))
	if rec.Code != 200 {
		t.Fatalf("/v1/themes = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"enterprise"`) {
		t.Fatalf("expected enterprise theme in list: %s", rec.Body.String())
	}
}

func TestRenderAllThreeContentTypes(t *testing.T) {
	srv := newTestServer(t, Config{})

	// 1. application/json -> HTML
	body := `{"markdown":"# JSON Test\n\nHello","options":{"theme":"enterprise","toc":true,"toc_title":"目录","filename":"out.html"}}`
	req := httptest.NewRequest(http.MethodPost, "/v1/render", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("JSON render = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("expected text/html, got %q", rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), `filename="out.html"`) {
		t.Fatalf("expected Content-Disposition, got %q", rec.Header().Get("Content-Disposition"))
	}
	if !strings.Contains(rec.Body.String(), `data-theme="enterprise"`) {
		t.Fatalf("expected enterprise theme marker")
	}

	// 2. application/json -> output=json
	bodyJSON := `{"markdown":"# JSON Out","options":{"theme":"enterprise","output":"json"}}`
	req = httptest.NewRequest(http.MethodPost, "/v1/render", strings.NewReader(bodyJSON))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("JSON wrapper render = %d: %s", rec.Code, rec.Body.String())
	}
	var wrap struct {
		HTML     string         `json:"html"`
		Warnings []any          `json:"warnings"`
		Meta     map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wrap); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wrap.HTML, `data-theme="enterprise"`) || wrap.Meta["theme"] != "enterprise" {
		t.Fatalf("unexpected wrapper: meta=%+v", wrap.Meta)
	}

	// 3. multipart/form-data
	var mbuf bytes.Buffer
	mw := multipart.NewWriter(&mbuf)
	fw, _ := mw.CreateFormFile("file", "doc.md")
	_, _ = fw.Write([]byte("# Multipart Test\n\nBody"))
	_ = mw.WriteField("theme", "enterprise")
	_ = mw.WriteField("theme_css", ":root { --mhtml-accent: #0f766e; }")
	_ = mw.Close()
	req = httptest.NewRequest(http.MethodPost, "/v1/render", &mbuf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("multipart render = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "#0f766e") {
		t.Fatalf("expected inline CSS to be embedded")
	}

	// 4. text/markdown raw body with query params
	req = httptest.NewRequest(http.MethodPost, "/v1/render?theme=enterprise&lang=zh-CN", strings.NewReader("# Raw Markdown"))
	req.Header.Set("Content-Type", "text/markdown; charset=utf-8")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("text/markdown render = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `lang="zh-CN"`) {
		t.Fatalf("expected lang=zh-CN")
	}

	// 5. Unsupported Content-Type -> 415
	req = httptest.NewRequest(http.MethodPost, "/v1/render", strings.NewReader("<xml/>"))
	req.Header.Set("Content-Type", "application/xml")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 415 || !strings.Contains(rec.Header().Get("Content-Type"), "application/problem+json") {
		t.Fatalf("expected 415 problem+json, got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestSecurityValidationAndLimits(t *testing.T) {
	srv := newTestServer(t, Config{
		AuthToken:        "secret-token-123",
		MaxMarkdownBytes: 128,
		RateLimitRPS:     1,
		RateLimitBurst:   2,
	})

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != 200 {
		t.Fatalf("expected 200 for /healthz without token, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/themes", nil))
	if rec.Code != 401 {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/themes", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("expected 401 with wrong token, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/themes", nil)
	req.Header.Set("Authorization", "Bearer secret-token-123")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("expected 200 with valid token, got %d", rec.Code)
	}

	// Oversize body -> 413
	req = httptest.NewRequest(http.MethodPost, "/v1/render", strings.NewReader(strings.Repeat("x", 200)))
	req.Header.Set("Authorization", "Bearer secret-token-123")
	req.Header.Set("Content-Type", "text/markdown")
	req.RemoteAddr = "10.0.0.1:1234"
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatalf("expected 413 oversize, got %d: %s", rec.Code, rec.Body.String())
	}

	// Rejected inline CSS -> 422
	req = httptest.NewRequest(http.MethodPost, "/v1/render", strings.NewReader(`{"markdown":"# hi","options":{"theme_css":"@import 'http://evil';"}}`))
	req.Header.Set("Authorization", "Bearer secret-token-123")
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "10.0.0.2:1234"
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 422 {
		t.Fatalf("expected 422 bad css, got %d: %s", rec.Code, rec.Body.String())
	}

	// Bad theme traversal -> 422
	req = httptest.NewRequest(http.MethodPost, "/v1/render?theme=../etc", strings.NewReader("# hi"))
	req.Header.Set("Authorization", "Bearer secret-token-123")
	req.Header.Set("Content-Type", "text/markdown")
	req.RemoteAddr = "10.0.0.3:1234"
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 422 {
		t.Fatalf("expected 422 bad theme, got %d: %s", rec.Code, rec.Body.String())
	}

	// Rate limit exceeded -> 429 on 3rd request from same IP (burst=2)
	for i := 0; i < 3; i++ {
		req = httptest.NewRequest(http.MethodPost, "/v1/render", strings.NewReader("# hi"))
		req.Header.Set("Authorization", "Bearer secret-token-123")
		req.Header.Set("Content-Type", "text/markdown")
		req.RemoteAddr = "10.0.0.9:1234"
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if i < 2 && rec.Code != 200 {
			t.Fatalf("req %d expected 200, got %d", i, rec.Code)
		}
		if i == 2 && rec.Code != 429 {
			t.Fatalf("req 2 expected 429, got %d", rec.Code)
		}
	}
}
