package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Luck9Star/mhtml-server/internal/cssfilter"
	"github.com/Luck9Star/mhtml-server/internal/mhtmlbin"
	"github.com/Luck9Star/mhtml-server/internal/renderer"
	"github.com/Luck9Star/mhtml-server/internal/themes"
)

const (
	APIVersion              = "v1"
	DefaultMaxMarkdownBytes = 2 * 1024 * 1024 // 2 MiB
	extraBodyOverhead       = 512 * 1024      // 512 KiB JSON/multipart overhead
)

var (
	langPattern  = regexp.MustCompile("^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*$")
	reqIDPattern = regexp.MustCompile("^[A-Za-z0-9._-]{1,64}$")
)

// Config configures the HTTP server.
type Config struct {
	ServerVersion    string
	AuthToken        string
	DefaultLang      string // empty or auto: mhtml detects the language
	MaxMarkdownBytes int64
	RateLimitRPS     float64 // 0 disables rate limiting
	RateLimitBurst   int
	Logger           *slog.Logger
}

// Server wraps the HTTP handlers and dependencies.
type Server struct {
	cfg      Config
	bin      *mhtmlbin.Info
	themes   *themes.Manager
	renderer *renderer.Renderer
	limiter  *ipRateLimiter
	logger   *slog.Logger
	mux      *http.ServeMux
}

// New creates an HTTP Server implementing docs/openapi.yaml.
func New(bin *mhtmlbin.Info, themeMgr *themes.Manager, rend *renderer.Renderer, cfg Config) *Server {
	if cfg.ServerVersion == "" {
		cfg.ServerVersion = "0.1.0-dev"
	}
	if cfg.MaxMarkdownBytes <= 0 {
		cfg.MaxMarkdownBytes = DefaultMaxMarkdownBytes
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	var lim *ipRateLimiter
	if cfg.RateLimitRPS > 0 {
		burst := cfg.RateLimitBurst
		if burst <= 0 {
			burst = int(cfg.RateLimitRPS)
			if burst < 1 {
				burst = 1
			}
		}
		lim = newIPRateLimiter(cfg.RateLimitRPS, burst)
	}
	s := &Server{
		cfg:      cfg,
		bin:      bin,
		themes:   themeMgr,
		renderer: rend,
		limiter:  lim,
		logger:   logger,
		mux:      http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reqID := r.Header.Get("X-Request-Id")
	if !reqIDPattern.MatchString(reqID) {
		reqID = newRequestID()
	}
	w.Header().Set("X-Request-Id", reqID)
	r = r.WithContext(withRequestID(r.Context(), reqID))
	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/healthz", s.handleHealthz)
	s.mux.HandleFunc("/readyz", s.handleReadyz)
	s.mux.HandleFunc("/v1/version", s.withAuth(s.handleVersion))
	s.mux.HandleFunc("/v1/themes", s.withAuth(s.handleThemes))
	s.mux.HandleFunc("/v1/render", s.withAuth(s.withRateLimit(s.handleRender)))
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.AuthToken != "" {
			auth := r.Header.Get("Authorization")
			const prefix = "Bearer "
			if !strings.HasPrefix(auth, prefix) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="mhtml-server"`)
				s.writeProblem(w, r, http.StatusUnauthorized, "Unauthorized", "missing or invalid Bearer token", nil)
				return
			}
			got := auth[len(prefix):]
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.AuthToken)) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="mhtml-server"`)
				s.writeProblem(w, r, http.StatusUnauthorized, "Unauthorized", "invalid Bearer token", nil)
				return
			}
		}
		next(w, r)
	}
}

func (s *Server) withRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.limiter != nil {
			ip := clientIP(r)
			if !s.limiter.allow(ip) {
				w.Header().Set("Retry-After", "1")
				s.writeProblem(w, r, http.StatusTooManyRequests, "Too Many Requests", "rate limit exceeded", nil)
				return
			}
		}
		next(w, r)
	}
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		s.writeProblem(w, r, http.StatusMethodNotAllowed, "Method Not Allowed", "only GET is allowed", nil)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		s.writeProblem(w, r, http.StatusMethodNotAllowed, "Method Not Allowed", "only GET is allowed", nil)
		return
	}
	if err := s.bin.VerifyVersion(r.Context()); err != nil {
		w.Header().Set("Retry-After", "5")
		s.writeProblem(w, r, http.StatusServiceUnavailable, "Service Unavailable", "mhtml binary check failed: "+err.Error(), nil)
		return
	}
	if err := s.themes.CheckReady(); err != nil {
		w.Header().Set("Retry-After", "5")
		s.writeProblem(w, r, http.StatusServiceUnavailable, "Service Unavailable", "themes check failed: "+err.Error(), nil)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		s.writeProblem(w, r, http.StatusMethodNotAllowed, "Method Not Allowed", "only GET is allowed", nil)
		return
	}
	resp := map[string]string{
		"server_version": s.cfg.ServerVersion,
		"api_version":    APIVersion,
		"mhtml_version":  s.bin.Version,
		"mhtml_sha256":   s.bin.BinSHA256,
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleThemes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		s.writeProblem(w, r, http.StatusMethodNotAllowed, "Method Not Allowed", "only GET is allowed", nil)
		return
	}
	list, err := s.themes.List()
	if err != nil {
		s.writeProblem(w, r, http.StatusInternalServerError, "Internal Server Error", "failed to list themes", nil)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"themes": list})
}

type renderOptionsPayload struct {
	Theme     *string `json:"theme"`
	ThemeCSS  *string `json:"theme_css"`
	Toc       *bool   `json:"toc"`
	TocTitle  *string `json:"toc_title"`
	Lang      *string `json:"lang"`
	Mermaid   *string `json:"mermaid"`
	Math      *bool   `json:"math"`
	Highlight *bool   `json:"highlight"`
	Enhance   *bool   `json:"enhance"`
	Title     *string `json:"title"`
	Output    *string `json:"output"`
	Filename  *string `json:"filename"`
}

type renderJSONRequest struct {
	Markdown *string               `json:"markdown"`
	Options  *renderOptionsPayload `json:"options"`
}

type parsedOptions struct {
	render   renderer.Options
	output   string
	filename string
}

func (s *Server) handleRender(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		s.writeProblem(w, r, http.StatusMethodNotAllowed, "Method Not Allowed", "only POST is allowed", nil)
		return
	}

	ct := r.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil || mediaType == "" {
		s.writeProblem(w, r, http.StatusUnsupportedMediaType, "Unsupported Media Type", "Content-Type must be application/json, multipart/form-data, text/markdown, or text/plain", nil)
		return
	}

	// Parse query parameters first (defaults; JSON/multipart fields override).
	opts, fieldErrs := parseQueryOptions(r)
	if len(fieldErrs) > 0 {
		s.writeProblem(w, r, http.StatusBadRequest, "Bad Request", "invalid query parameters", fieldErrs)
		return
	}

	var markdown []byte
	switch mediaType {
	case "application/json":
		md, merged, status, title, detail, errs := s.parseJSONRequest(w, r, opts)
		if status != 0 {
			s.writeProblem(w, r, status, title, detail, errs)
			return
		}
		markdown = md
		opts = merged
	case "multipart/form-data":
		md, merged, status, title, detail, errs := s.parseMultipartRequest(w, r, opts)
		if status != 0 {
			s.writeProblem(w, r, status, title, detail, errs)
			return
		}
		markdown = md
		opts = merged
	case "text/markdown", "text/plain":
		md, status, title, detail := s.parseRawMarkdownRequest(w, r)
		if status != 0 {
			s.writeProblem(w, r, status, title, detail, nil)
			return
		}
		markdown = md
	default:
		s.writeProblem(w, r, http.StatusUnsupportedMediaType, "Unsupported Media Type", fmt.Sprintf("unsupported Content-Type %q", mediaType), nil)
		return
	}

	// Validate parsed options against openapi.yaml constraints.
	if status, title, detail, errs := validateOptions(&opts); status != 0 {
		s.writeProblem(w, r, status, title, detail, errs)
		return
	}

	if opts.render.Lang == "" && s.cfg.DefaultLang != "" && !strings.EqualFold(s.cfg.DefaultLang, "auto") {
		opts.render.Lang = s.cfg.DefaultLang
	}
	res, err := s.renderer.Render(r.Context(), markdown, opts.render)
	if err != nil {
		s.handleRenderError(w, r, err)
		return
	}

	lang := effectivePageLang(res.HTML, opts.render.Lang)
	localized, locErr := localizeSimplifiedChinese(res.HTML, lang, opts.render.TocTitle != "")
	if locErr != nil {
		s.logger.Warn("simplified Chinese UI replacement skipped; returning original page",
			"request_id", requestIDFromContext(r.Context()),
			"lang", lang,
			"mhtml_version", res.MHTMLVersion,
			"error", locErr)
	} else {
		res.HTML = localized
	}

	if opts.output == "json" {
		resp := map[string]any{
			"html":     string(res.HTML),
			"warnings": res.Warnings,
			"meta": map[string]any{
				"theme":            res.Theme,
				"mhtml_version":    res.MHTMLVersion,
				"bytes":            len(res.HTML),
				"mermaid_embedded": res.MermaidEmbedded,
			},
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if opts.filename != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, sanitizeFilename(opts.filename)))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(res.HTML)
}

func (s *Server) parseJSONRequest(w http.ResponseWriter, r *http.Request, base parsedOptions) ([]byte, parsedOptions, int, string, string, []fieldError) {
	maxBody := s.cfg.MaxMarkdownBytes + cssfilter.MaxBytes + extraBodyOverhead
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req renderJSONRequest
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, base, http.StatusRequestEntityTooLarge, "Payload Too Large", "request body exceeds maximum size", nil
		}
		return nil, base, http.StatusBadRequest, "Bad Request", "invalid JSON body: " + err.Error(), nil
	}
	// Reject trailing data after first JSON object.
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, base, http.StatusBadRequest, "Bad Request", "unexpected trailing data after JSON body", nil
	}
	if req.Markdown == nil {
		return nil, base, http.StatusBadRequest, "Bad Request", "missing required field 'markdown'", []fieldError{{Field: "markdown", Message: "required"}}
	}
	if int64(len(*req.Markdown)) > s.cfg.MaxMarkdownBytes {
		return nil, base, http.StatusRequestEntityTooLarge, "Payload Too Large", fmt.Sprintf("markdown exceeds %d bytes", s.cfg.MaxMarkdownBytes), nil
	}
	if !utf8.ValidString(*req.Markdown) {
		return nil, base, http.StatusUnsupportedMediaType, "Unsupported Media Type", "markdown must be valid UTF-8", nil
	}

	merged := base
	if req.Options != nil {
		applyOptionsPayload(&merged, req.Options)
	}
	return []byte(*req.Markdown), merged, 0, "", "", nil
}

func (s *Server) parseMultipartRequest(w http.ResponseWriter, r *http.Request, base parsedOptions) ([]byte, parsedOptions, int, string, string, []fieldError) {
	maxBody := s.cfg.MaxMarkdownBytes + cssfilter.MaxBytes + extraBodyOverhead
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)

	if err := r.ParseMultipartForm(4 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || strings.Contains(err.Error(), "http: request body too large") {
			return nil, base, http.StatusRequestEntityTooLarge, "Payload Too Large", "request body exceeds maximum size", nil
		}
		return nil, base, http.StatusBadRequest, "Bad Request", "invalid multipart/form-data: " + err.Error(), nil
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	// Reject unknown form fields and file parts.
	allowedValues := map[string]bool{
		"options": true, "theme": true, "theme_css": true, "toc": true,
		"toc_title": true, "lang": true, "mermaid": true, "math": true,
		"highlight": true, "enhance": true, "title": true, "output": true, "filename": true,
	}
	allowedFiles := map[string]bool{"file": true, "theme_css": true}

	var unknownErrs []fieldError
	for k := range r.MultipartForm.Value {
		if !allowedValues[k] {
			unknownErrs = append(unknownErrs, fieldError{Field: k, Message: "unknown field"})
		}
	}
	for k := range r.MultipartForm.File {
		if !allowedFiles[k] {
			unknownErrs = append(unknownErrs, fieldError{Field: k, Message: "unknown file field"})
		}
	}
	if len(unknownErrs) > 0 {
		return nil, base, http.StatusBadRequest, "Bad Request", "unknown multipart field(s)", unknownErrs
	}

	fileHeaders := r.MultipartForm.File["file"]
	if len(fileHeaders) == 0 {
		return nil, base, http.StatusBadRequest, "Bad Request", "missing required multipart file 'file'", []fieldError{{Field: "file", Message: "required"}}
	}
	f, err := fileHeaders[0].Open()
	if err != nil {
		return nil, base, http.StatusBadRequest, "Bad Request", "cannot open uploaded file", nil
	}
	defer f.Close()
	mdBytes, err := io.ReadAll(io.LimitReader(f, s.cfg.MaxMarkdownBytes+1))
	if err != nil {
		return nil, base, http.StatusBadRequest, "Bad Request", "cannot read uploaded file", nil
	}
	if int64(len(mdBytes)) > s.cfg.MaxMarkdownBytes {
		return nil, base, http.StatusRequestEntityTooLarge, "Payload Too Large", fmt.Sprintf("markdown file exceeds %d bytes", s.cfg.MaxMarkdownBytes), nil
	}
	if !utf8.Valid(mdBytes) {
		return nil, base, http.StatusUnsupportedMediaType, "Unsupported Media Type", "markdown file must be valid UTF-8", nil
	}

	merged := base
	if optVals := r.MultipartForm.Value["options"]; len(optVals) > 0 && strings.TrimSpace(optVals[0]) != "" {
		dec := json.NewDecoder(strings.NewReader(optVals[0]))
		dec.DisallowUnknownFields()
		var p renderOptionsPayload
		if err := dec.Decode(&p); err != nil {
			return nil, base, http.StatusBadRequest, "Bad Request", "invalid 'options' JSON field: " + err.Error(), []fieldError{{Field: "options", Message: err.Error()}}
		}
		applyOptionsPayload(&merged, &p)
	}

	// Individual form fields override options JSON.
	if errs := applyStringMap(&merged, r.MultipartForm.Value); len(errs) > 0 {
		return nil, base, http.StatusBadRequest, "Bad Request", "invalid form field(s)", errs
	}

	// theme_css can be uploaded as a file part or as a plain form value.
	if cssFiles := r.MultipartForm.File["theme_css"]; len(cssFiles) > 0 {
		cf, err := cssFiles[0].Open()
		if err != nil {
			return nil, base, http.StatusBadRequest, "Bad Request", "cannot open uploaded theme_css", nil
		}
		defer cf.Close()
		cssBytes, err := io.ReadAll(io.LimitReader(cf, cssfilter.MaxBytes+1))
		if err != nil {
			return nil, base, http.StatusBadRequest, "Bad Request", "cannot read uploaded theme_css", nil
		}
		if len(cssBytes) > cssfilter.MaxBytes {
			return nil, base, http.StatusRequestEntityTooLarge, "Payload Too Large", fmt.Sprintf("theme_css exceeds %d bytes", cssfilter.MaxBytes), nil
		}
		merged.render.ThemeCSS = string(cssBytes)
	} else if cssVals := r.MultipartForm.Value["theme_css"]; len(cssVals) > 0 {
		if len(cssVals[0]) > cssfilter.MaxBytes {
			return nil, base, http.StatusRequestEntityTooLarge, "Payload Too Large", fmt.Sprintf("theme_css exceeds %d bytes", cssfilter.MaxBytes), nil
		}
		merged.render.ThemeCSS = cssVals[0]
	}

	return mdBytes, merged, 0, "", "", nil
}

func (s *Server) parseRawMarkdownRequest(w http.ResponseWriter, r *http.Request) ([]byte, int, string, string) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxMarkdownBytes)
	mdBytes, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, http.StatusRequestEntityTooLarge, "Payload Too Large", fmt.Sprintf("markdown body exceeds %d bytes", s.cfg.MaxMarkdownBytes)
		}
		return nil, http.StatusBadRequest, "Bad Request", "failed to read request body"
	}
	if !utf8.Valid(mdBytes) {
		return nil, http.StatusUnsupportedMediaType, "Unsupported Media Type", "markdown body must be valid UTF-8"
	}
	return mdBytes, 0, "", ""
}

func parseQueryOptions(r *http.Request) (parsedOptions, []fieldError) {
	var opts parsedOptions
	q := r.URL.Query()
	allowed := map[string]bool{
		"theme": true, "toc": true, "toc_title": true, "lang": true,
		"mermaid": true, "math": true, "highlight": true, "enhance": true,
		"title": true, "output": true, "filename": true,
	}
	var errs []fieldError
	for k := range q {
		if !allowed[k] {
			errs = append(errs, fieldError{Field: k, Message: "unknown query parameter"})
		}
	}
	if len(errs) > 0 {
		return opts, errs
	}
	errs = applyStringMap(&opts, q)
	return opts, errs
}

func applyStringMap(opts *parsedOptions, m map[string][]string) []fieldError {
	var errs []fieldError
	get := func(k string) (string, bool) {
		v, ok := m[k]
		if !ok || len(v) == 0 {
			return "", false
		}
		return v[0], true
	}
	if v, ok := get("theme"); ok {
		opts.render.Theme = v
	}
	if v, ok := get("toc"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fieldError{Field: "toc", Message: "must be boolean"})
		} else {
			opts.render.Toc = b
		}
	}
	if v, ok := get("toc_title"); ok {
		opts.render.TocTitle = v
	}
	if v, ok := get("lang"); ok {
		opts.render.Lang = v
	}
	if v, ok := get("mermaid"); ok {
		opts.render.Mermaid = v
	}
	if v, ok := get("math"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fieldError{Field: "math", Message: "must be boolean"})
		} else {
			opts.render.Math = &b
		}
	}
	if v, ok := get("highlight"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fieldError{Field: "highlight", Message: "must be boolean"})
		} else {
			opts.render.Highlight = &b
		}
	}
	if v, ok := get("enhance"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fieldError{Field: "enhance", Message: "must be boolean"})
		} else {
			opts.render.Enhance = &b
		}
	}
	if v, ok := get("title"); ok {
		opts.render.Title = v
	}
	if v, ok := get("output"); ok {
		opts.output = v
	}
	if v, ok := get("filename"); ok {
		opts.filename = v
	}
	return errs
}

func applyOptionsPayload(opts *parsedOptions, p *renderOptionsPayload) {
	if p.Theme != nil {
		opts.render.Theme = *p.Theme
	}
	if p.ThemeCSS != nil {
		opts.render.ThemeCSS = *p.ThemeCSS
	}
	if p.Toc != nil {
		opts.render.Toc = *p.Toc
	}
	if p.TocTitle != nil {
		opts.render.TocTitle = *p.TocTitle
	}
	if p.Lang != nil {
		opts.render.Lang = *p.Lang
	}
	if p.Mermaid != nil {
		opts.render.Mermaid = *p.Mermaid
	}
	if p.Math != nil {
		b := *p.Math
		opts.render.Math = &b
	}
	if p.Highlight != nil {
		b := *p.Highlight
		opts.render.Highlight = &b
	}
	if p.Enhance != nil {
		b := *p.Enhance
		opts.render.Enhance = &b
	}
	if p.Title != nil {
		opts.render.Title = *p.Title
	}
	if p.Output != nil {
		opts.output = *p.Output
	}
	if p.Filename != nil {
		opts.filename = *p.Filename
	}
}

func validateOptions(opts *parsedOptions) (int, string, string, []fieldError) {
	if opts.output == "" {
		opts.output = "html"
	}
	if opts.render.Mermaid == "" {
		opts.render.Mermaid = "auto"
	}

	var badReq []fieldError
	if opts.output != "html" && opts.output != "json" {
		badReq = append(badReq, fieldError{Field: "output", Message: "must be 'html' or 'json'"})
	}
	if opts.render.Mermaid != "auto" && opts.render.Mermaid != "true" && opts.render.Mermaid != "false" {
		badReq = append(badReq, fieldError{Field: "mermaid", Message: "must be 'auto', 'true', or 'false'"})
	}
	if utf8.RuneCountInString(opts.render.TocTitle) > 100 {
		badReq = append(badReq, fieldError{Field: "toc_title", Message: "max length is 100"})
	}
	if utf8.RuneCountInString(opts.render.Title) > 300 {
		badReq = append(badReq, fieldError{Field: "title", Message: "max length is 300"})
	}
	if opts.filename != "" {
		if utf8.RuneCountInString(opts.filename) > 200 || strings.ContainsAny(opts.filename, "/\\\r\n\x00") {
			badReq = append(badReq, fieldError{Field: "filename", Message: "invalid filename"})
		}
	}
	if len(badReq) > 0 {
		return http.StatusBadRequest, "Bad Request", "invalid option value(s)", badReq
	}

	if opts.render.ThemeCSS != "" {
		if err := cssfilter.Validate(opts.render.ThemeCSS); err != nil {
			if errors.Is(err, cssfilter.ErrTooLarge) {
				return http.StatusRequestEntityTooLarge, "Payload Too Large", err.Error(), []fieldError{{Field: "theme_css", Message: err.Error()}}
			}
			return http.StatusUnprocessableEntity, "Unprocessable Entity", err.Error(), []fieldError{{Field: "theme_css", Message: err.Error()}}
		}
	}

	var unproc []fieldError
	if opts.render.Theme != "" && !themes.ValidateName(opts.render.Theme) {
		unproc = append(unproc, fieldError{Field: "theme", Message: "must match ^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$"})
	}
	if opts.render.Lang != "" && !langPattern.MatchString(opts.render.Lang) {
		unproc = append(unproc, fieldError{Field: "lang", Message: "invalid BCP-47 language tag"})
	}
	if len(unproc) > 0 {
		return http.StatusUnprocessableEntity, "Unprocessable Entity", "semantic validation failed", unproc
	}
	return 0, "", "", nil
}

func (s *Server) handleRenderError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, themes.ErrInvalidName), errors.Is(err, themes.ErrNotFound), errors.Is(err, themes.ErrUnsafeTheme):
		s.writeProblem(w, r, http.StatusUnprocessableEntity, "Unprocessable Entity", err.Error(), []fieldError{{Field: "theme", Message: err.Error()}})
	case errors.Is(err, cssfilter.ErrTooLarge):
		s.writeProblem(w, r, http.StatusRequestEntityTooLarge, "Payload Too Large", err.Error(), []fieldError{{Field: "theme_css", Message: err.Error()}})
	case errors.Is(err, cssfilter.ErrForbidden):
		s.writeProblem(w, r, http.StatusUnprocessableEntity, "Unprocessable Entity", err.Error(), []fieldError{{Field: "theme_css", Message: err.Error()}})
	case errors.Is(err, renderer.ErrBusy):
		w.Header().Set("Retry-After", "2")
		s.writeProblem(w, r, http.StatusServiceUnavailable, "Service Unavailable", "render concurrency limit reached; retry later", nil)
	case errors.Is(err, renderer.ErrTimeout):
		s.writeProblem(w, r, http.StatusGatewayTimeout, "Gateway Timeout", "rendering timed out", nil)
	case errors.Is(err, renderer.ErrFailed):
		s.writeProblem(w, r, http.StatusUnprocessableEntity, "Unprocessable Entity", err.Error(), nil)
	default:
		s.logger.Error("render internal error", "request_id", requestIDFromContext(r.Context()), "error", err)
		s.writeProblem(w, r, http.StatusInternalServerError, "Internal Server Error", "internal rendering error", nil)
	}
}

type fieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

type problemDetail struct {
	Type      string       `json:"type"`
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Detail    string       `json:"detail,omitempty"`
	Instance  string       `json:"instance,omitempty"`
	RequestID string       `json:"request_id,omitempty"`
	Errors    []fieldError `json:"errors,omitempty"`
}

func (s *Server) writeProblem(w http.ResponseWriter, r *http.Request, status int, title, detail string, errs []fieldError) {
	w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	w.WriteHeader(status)
	p := problemDetail{
		Type:      "about:blank",
		Title:     title,
		Status:    status,
		Detail:    detail,
		Instance:  r.URL.Path,
		RequestID: requestIDFromContext(r.Context()),
		Errors:    errs,
	}
	_ = json.NewEncoder(w).Encode(p)
}

func sanitizeFilename(name string) string {
	return strings.ReplaceAll(strings.TrimSpace(name), `"`, "")
}

func newRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type ctxKey int

const reqIDKey ctxKey = 1

func withRequestID(ctx interface{ Value(any) any }, id string) interface {
	Deadline() (time.Time, bool)
	Done() <-chan struct{}
	Err() error
	Value(any) any
} {
	return &reqIDContext{parent: ctx.(interface {
		Deadline() (time.Time, bool)
		Done() <-chan struct{}
		Err() error
		Value(any) any
	}), id: id}
}

type reqIDContext struct {
	parent interface {
		Deadline() (time.Time, bool)
		Done() <-chan struct{}
		Err() error
		Value(any) any
	}
	id string
}

func (c *reqIDContext) Deadline() (time.Time, bool) { return c.parent.Deadline() }
func (c *reqIDContext) Done() <-chan struct{}       { return c.parent.Done() }
func (c *reqIDContext) Err() error                  { return c.parent.Err() }
func (c *reqIDContext) Value(k any) any {
	if k == reqIDKey {
		return c.id
	}
	return c.parent.Value(k)
}

func requestIDFromContext(ctx interface{ Value(any) any }) string {
	if v, ok := ctx.Value(reqIDKey).(string); ok {
		return v
	}
	return ""
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ipRateLimiter is a simple, dependency-free per-IP token bucket limiter.
type ipRateLimiter struct {
	mu      sync.Mutex
	rps     float64
	burst   float64
	buckets map[string]*tokenBucket
}

type tokenBucket struct {
	tokens   float64
	lastSeen time.Time
}

func newIPRateLimiter(rps float64, burst int) *ipRateLimiter {
	return &ipRateLimiter{
		rps:     rps,
		burst:   float64(burst),
		buckets: make(map[string]*tokenBucket),
	}
}

func (l *ipRateLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.buckets) > 4096 {
		for k, b := range l.buckets {
			if now.Sub(b.lastSeen) > 5*time.Minute {
				delete(l.buckets, k)
			}
		}
	}
	b, ok := l.buckets[ip]
	if !ok {
		l.buckets[ip] = &tokenBucket{tokens: l.burst - 1, lastSeen: now}
		return true
	}
	elapsed := now.Sub(b.lastSeen).Seconds()
	b.lastSeen = now
	b.tokens += elapsed * l.rps
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
