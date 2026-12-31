package renderer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Luck9Star/mhtml-server/internal/mhtmlbin"
	"github.com/Luck9Star/mhtml-server/internal/themes"
)

func TestRenderEnterpriseAndSanitize(t *testing.T) {
	cache := t.TempDir()
	bin, err := mhtmlbin.Extract(cache)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	tm, err := themes.NewManager(cache, "")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	r := New(bin, tm, Config{})

	md := []byte("# Hello\n\n<script>alert('xss')</script>\n\n**unpaired\n")
	res, err := r.Render(context.Background(), md, Options{
		Theme:    "enterprise",
		Toc:      true,
		TocTitle: "目录",
		Lang:     "zh-CN",
		Mermaid:  "false",
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !bytes.Contains(res.HTML, []byte(`data-theme="enterprise"`)) {
		t.Fatalf("expected data-theme=\"enterprise\" in HTML")
	}
	if bytes.Contains(res.HTML, []byte(`alert('xss')`)) {
		t.Fatalf("expected raw <script> to be sanitized away")
	}
	if len(res.Warnings) == 0 {
		t.Fatalf("expected warning for unpaired **, got none")
	}
}

func TestRenderTimeoutAndBusy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake binary test runs on unix")
	}
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "slow-mhtml")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nsleep 2\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	tm, err := themes.NewManager(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	r := New(&mhtmlbin.Info{Path: fakeBin, Version: "0.8.0"}, tm, Config{
		MaxConcurrent: 1,
		RenderTimeout: 100 * time.Millisecond,
		QueueTimeout:  50 * time.Millisecond,
	})

	_, err = r.Render(context.Background(), []byte("# hi"), Options{Theme: "auto"})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected ErrTimeout, got %v", err)
	}

	r2 := New(&mhtmlbin.Info{Path: fakeBin, Version: "0.8.0"}, tm, Config{
		MaxConcurrent: 1,
		RenderTimeout: 500 * time.Millisecond,
		QueueTimeout:  40 * time.Millisecond,
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = r2.Render(context.Background(), []byte("# slow"), Options{Theme: "auto"})
	}()
	time.Sleep(30 * time.Millisecond)
	_, err = r2.Render(context.Background(), []byte("# second"), Options{Theme: "auto"})
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("expected ErrBusy, got %v", err)
	}
	<-done
}

func TestParseWarnings(t *testing.T) {
	ws := parseWarnings("warning: line 12: unpaired '**'\nwarning: general note\nother line\n")
	if len(ws) != 2 {
		t.Fatalf("expected 2 warnings, got %d: %+v", len(ws), ws)
	}
	if ws[0].Line == nil || *ws[0].Line != 12 || ws[0].Message != "unpaired '**'" {
		t.Fatalf("unexpected ws[0]: %+v", ws[0])
	}
	if ws[1].Line != nil || ws[1].Message != "general note" {
		t.Fatalf("unexpected ws[1]: %+v", ws[1])
	}
}
