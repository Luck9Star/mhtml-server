package renderer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Luck9Star/mhtml-server/internal/cssfilter"
	"github.com/Luck9Star/mhtml-server/internal/mhtmlbin"
	"github.com/Luck9Star/mhtml-server/internal/themes"
)

const (
	DefaultRenderTimeout = 15 * time.Second
	DefaultQueueTimeout  = 5 * time.Second
	MaxOutputBytes       = 32 * 1024 * 1024 // 32 MiB cap on mhtml stdout
)

var (
	ErrBusy    = errors.New("render queue full or timed out")
	ErrTimeout = errors.New("render timed out")
	ErrFailed  = errors.New("mhtml rendering failed")
)

var (
	warnLineRe = regexp.MustCompile(`^warning:\s+line\s+(\d+):\s*(.+)$`)
	warnGenRe  = regexp.MustCompile(`^warning:\s*(.+)$`)
)

// Options holds validated rendering options.
type Options struct {
	Theme     string
	ThemeCSS  string
	Toc       bool
	TocTitle  string
	Lang      string
	Mermaid   string // "auto" | "true" | "false"
	Math      *bool  // default true
	Highlight *bool  // default true
	Enhance   *bool  // default true
	Title     string
}

// Warning matches openapi.yaml Warning.
type Warning struct {
	Line    *int   `json:"line,omitempty"`
	Message string `json:"message"`
}

// Result holds the rendered HTML and metadata.
type Result struct {
	HTML            []byte
	Warnings        []Warning
	Theme           string
	MHTMLVersion    string
	MermaidEmbedded bool
}

// Config configures the Renderer.
type Config struct {
	MaxConcurrent int
	RenderTimeout time.Duration
	QueueTimeout  time.Duration
}

// Renderer executes the pinned mhtml binary with bounded concurrency and timeouts.
type Renderer struct {
	bin           *mhtmlbin.Info
	themes        *themes.Manager
	sem           chan struct{}
	renderTimeout time.Duration
	queueTimeout  time.Duration
}

// New creates a Renderer.
func New(bin *mhtmlbin.Info, themeMgr *themes.Manager, cfg Config) *Renderer {
	maxConc := cfg.MaxConcurrent
	if maxConc <= 0 {
		maxConc = runtime.NumCPU()
		if maxConc < 1 {
			maxConc = 1
		}
	}
	rTimeout := cfg.RenderTimeout
	if rTimeout <= 0 {
		rTimeout = DefaultRenderTimeout
	}
	qTimeout := cfg.QueueTimeout
	if qTimeout <= 0 {
		qTimeout = DefaultQueueTimeout
	}
	return &Renderer{
		bin:           bin,
		themes:        themeMgr,
		sem:           make(chan struct{}, maxConc),
		renderTimeout: rTimeout,
		queueTimeout:  qTimeout,
	}
}

// Render converts Markdown bytes into self-contained HTML by invoking mhtml
// via stdin -> stdout with --no-config --no-unsafe-html always enforced.
func (r *Renderer) Render(ctx context.Context, markdown []byte, opt Options) (*Result, error) {
	themeName := opt.Theme
	if themeName == "" {
		themeName = "auto"
	}
	themeArg, err := r.themes.Resolve(themeName)
	if err != nil {
		return nil, err
	}

	if opt.ThemeCSS != "" {
		if err := cssfilter.Validate(opt.ThemeCSS); err != nil {
			return nil, err
		}
	}

	qTimer := time.NewTimer(r.queueTimeout)
	defer qTimer.Stop()
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-qTimer.C:
		return nil, ErrBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	// Always enforce --no-config and --no-unsafe-html.
	args := []string{"-", "-", "--no-config", "--no-unsafe-html", "--theme", themeArg}

	var tmpDir string
	if opt.ThemeCSS != "" {
		var mkErr error
		tmpDir, mkErr = os.MkdirTemp("", "mhtml-css-*")
		if mkErr != nil {
			return nil, fmt.Errorf("create temp css dir: %w", mkErr)
		}
		defer os.RemoveAll(tmpDir)
		if runtime.GOOS != "windows" {
			_ = os.Chmod(tmpDir, 0o700)
		}
		cssPath := filepath.Join(tmpDir, "inline.css")
		if wErr := os.WriteFile(cssPath, []byte(opt.ThemeCSS), 0o600); wErr != nil {
			return nil, fmt.Errorf("write temp css file: %w", wErr)
		}
		args = append(args, "--css", cssPath)
	}

	if opt.Toc {
		args = append(args, "--toc")
	}
	if opt.TocTitle != "" {
		args = append(args, "--toc-title", opt.TocTitle)
	}
	if opt.Lang != "" {
		args = append(args, "--lang", opt.Lang)
	}
	if opt.Mermaid == "false" {
		args = append(args, "--no-mermaid")
	}
	if opt.Math != nil && !*opt.Math {
		args = append(args, "--no-math")
	}
	if opt.Highlight != nil && !*opt.Highlight {
		args = append(args, "--no-highlight")
	}
	if opt.Enhance != nil && !*opt.Enhance {
		args = append(args, "--no-enhance")
	}
	if opt.Title != "" {
		args = append(args, "--title", opt.Title)
	}

	runCtx, cancel := context.WithTimeout(ctx, r.renderTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, r.bin.Path, args...)
	cmd.Stdin = bytes.NewReader(markdown)

	var stdout limitedBuffer
	stdout.limit = MaxOutputBytes
	var stderr limitedBuffer
	stderr.limit = 256 * 1024

	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if runErr != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return nil, ErrTimeout
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err()
		}
		if stdout.overflow {
			return nil, fmt.Errorf("%w: rendered HTML exceeds %d bytes", ErrFailed, MaxOutputBytes)
		}
		errMsg := strings.TrimSpace(stderr.buf.String())
		if errMsg == "" {
			errMsg = runErr.Error()
		}
		return nil, fmt.Errorf("%w: %s", ErrFailed, errMsg)
	}

	htmlBytes := stdout.buf.Bytes()
	warnings := parseWarnings(stderr.buf.String())
	mermaidEmbedded := bytes.Contains(htmlBytes, []byte("Ondine.create")) ||
		bytes.Contains(htmlBytes, []byte("window.Ondine"))

	return &Result{
		HTML:            htmlBytes,
		Warnings:        warnings,
		Theme:           themeName,
		MHTMLVersion:    r.bin.Version,
		MermaidEmbedded: mermaidEmbedded,
	}, nil
}

func parseWarnings(stderr string) []Warning {
	out := make([]Warning, 0)
	for _, raw := range strings.Split(stderr, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if m := warnLineRe.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			out = append(out, Warning{Line: &n, Message: strings.TrimSpace(m[2])})
			continue
		}
		if m := warnGenRe.FindStringSubmatch(line); m != nil {
			out = append(out, Warning{Message: strings.TrimSpace(m[1])})
		}
	}
	return out
}

type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.limit {
		l.overflow = true
		return 0, io.ErrShortWrite
	}
	return l.buf.Write(p)
}
