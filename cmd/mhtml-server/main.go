package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/Luck9Star/mhtml-server/internal/mhtmlbin"
	"github.com/Luck9Star/mhtml-server/internal/renderer"
	"github.com/Luck9Star/mhtml-server/internal/server"
	"github.com/Luck9Star/mhtml-server/internal/themes"
)

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "0.1.0-dev"

func main() {
	var (
		listenAddr       string
		themesDir        string
		cacheDir         string
		defaultLang      string
		authToken        string
		maxConcurrent    int
		renderTimeout    time.Duration
		queueTimeout     time.Duration
		maxMarkdownBytes int64
		rateLimitRPS     float64
		rateLimitBurst   int
		showVersion      bool
	)

	flag.StringVar(&listenAddr, "listen", envStr("MHTML_LISTEN", "127.0.0.1:8080"), "Address to listen on (env: MHTML_LISTEN)")
	flag.StringVar(&themesDir, "themes-dir", envStr("MHTML_THEMES_DIR", ""), "Directory of registered CSS-only external themes (env: MHTML_THEMES_DIR)")
	flag.StringVar(&cacheDir, "cache-dir", envStr("MHTML_CACHE_DIR", ""), "Private cache directory for extracted mhtml binary and themes (env: MHTML_CACHE_DIR)")
	flag.StringVar(&authToken, "auth-token", envStr("MHTML_AUTH_TOKEN", ""), "Optional Bearer token for /v1/* endpoints (env: MHTML_AUTH_TOKEN)")
	flag.IntVar(&maxConcurrent, "max-concurrent", envInt("MHTML_MAX_CONCURRENT", runtime.NumCPU()), "Maximum concurrent mhtml processes (env: MHTML_MAX_CONCURRENT)")
	flag.DurationVar(&renderTimeout, "render-timeout", envDuration("MHTML_RENDER_TIMEOUT", renderer.DefaultRenderTimeout), "Per-request mhtml render timeout (env: MHTML_RENDER_TIMEOUT)")
	flag.DurationVar(&queueTimeout, "queue-timeout", envDuration("MHTML_QUEUE_TIMEOUT", renderer.DefaultQueueTimeout), "Maximum time waiting for a concurrency slot (env: MHTML_QUEUE_TIMEOUT)")
	flag.Int64Var(&maxMarkdownBytes, "max-markdown-bytes", envInt64("MHTML_MAX_MARKDOWN_BYTES", server.DefaultMaxMarkdownBytes), "Maximum Markdown input size in bytes (env: MHTML_MAX_MARKDOWN_BYTES)")
	flag.Float64Var(&rateLimitRPS, "rate-limit", envFloat("MHTML_RATE_LIMIT", 0), "Optional per-IP requests/sec limit on /v1/render; 0 disables (env: MHTML_RATE_LIMIT)")
	flag.IntVar(&rateLimitBurst, "rate-limit-burst", envInt("MHTML_RATE_LIMIT_BURST", 10), "Burst size for per-IP rate limiter (env: MHTML_RATE_LIMIT_BURST)")
	flag.StringVar(&defaultLang, "default-lang", envStr("MHTML_DEFAULT_LANG", "auto"), "Language used when a request omits lang; auto detects the document language (env: MHTML_DEFAULT_LANG)")
	flag.BoolVar(&showVersion, "version", false, "Print version and exit")
	flag.Parse()

	if showVersion {
		fmt.Printf("mhtml-server %s (mhtml %s)\n", version, mhtmlbin.Version)
		return
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if err := server.ValidateDefaultLang(defaultLang); err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	binInfo, err := mhtmlbin.Extract(cacheDir)
	if err != nil {
		logger.Error("failed to extract/verify embedded mhtml binary", "error", err)
		os.Exit(1)
	}
	logger.Info("verified embedded mhtml binary",
		"mhtml_version", binInfo.Version,
		"mhtml_sha256", binInfo.BinSHA256,
		"path", binInfo.Path,
	)

	themeMgr, err := themes.NewManager(cacheDir, themesDir)
	if err != nil {
		logger.Error("failed to initialize themes manager", "error", err)
		os.Exit(1)
	}
	if err := themeMgr.CheckReady(); err != nil {
		logger.Error("themes directory check failed", "error", err)
		os.Exit(1)
	}

	rend := renderer.New(binInfo, themeMgr, renderer.Config{
		MaxConcurrent: maxConcurrent,
		RenderTimeout: renderTimeout,
		QueueTimeout:  queueTimeout,
	})

	srv := server.New(binInfo, themeMgr, rend, server.Config{
		ServerVersion:    version,
		AuthToken:        authToken,
		DefaultLang:      defaultLang,
		MaxMarkdownBytes: maxMarkdownBytes,
		RateLimitRPS:     rateLimitRPS,
		RateLimitBurst:   rateLimitBurst,
		Logger:           logger,
	})

	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      renderTimeout + queueTimeout + 10*time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("mhtml-server listening",
			"addr", listenAddr,
			"auth_enabled", authToken != "",
			"max_concurrent", maxConcurrent,
			"themes_dir", themesDir,
		)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			logger.Error("server error", "error", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		logger.Info("shutting down gracefully...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
			os.Exit(1)
		}
	}
}

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envInt64(key string, def int64) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
