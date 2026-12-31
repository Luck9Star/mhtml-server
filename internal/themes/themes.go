package themes

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

//go:embed enterprise/style.css
var enterpriseCSS []byte

// NamePattern matches openapi.yaml ThemeName: ^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$
var NamePattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")

var (
	ErrInvalidName = errors.New("invalid theme name")
	ErrNotFound    = errors.New("theme not found")
	ErrUnsafeTheme = errors.New("registered theme directory violates CSS-only safety policy")
)

// Info matches openapi.yaml ThemeInfo.
type Info struct {
	Name        string `json:"name"`
	Source      string `json:"source"` // "builtin" | "registered"
	Description string `json:"description,omitempty"`
}

type builtinDef struct {
	name        string
	description string
	mhtmlNative bool
}

var builtinDefs = []builtinDef{
	{name: "enterprise", description: "Enterprise light/dark theme (mhtml-server built-in)", mhtmlNative: false},
	{name: "auto", description: "Follows system light/dark preference (mhtml built-in)", mhtmlNative: true},
	{name: "light", description: "Default light theme (mhtml built-in)", mhtmlNative: true},
	{name: "dark", description: "Default dark theme (mhtml built-in)", mhtmlNative: true},
	{name: "airmail", description: "Airmail editorial theme (mhtml built-in)", mhtmlNative: true},
	{name: "majolica", description: "Majolica decorative theme (mhtml built-in)", mhtmlNative: true},
	{name: "night-market", description: "Night market dark theme (mhtml built-in)", mhtmlNative: true},
}

// Manager resolves built-in and server-registered external themes.
type Manager struct {
	enterpriseDir string
	registeredDir string
	builtinMap    map[string]builtinDef
}

// NewManager extracts the built-in enterprise theme to a private cache directory
// and optionally registers an external themes directory (CSS-only).
func NewManager(cacheBaseDir, registeredDir string) (*Manager, error) {
	baseDir := cacheBaseDir
	if baseDir == "" {
		if d, err := os.UserCacheDir(); err == nil && d != "" {
			baseDir = filepath.Join(d, "mhtml-server")
		} else {
			baseDir = filepath.Join(os.TempDir(), fmt.Sprintf("mhtml-server-%d", os.Getuid()))
		}
	}

	entDir := filepath.Join(baseDir, "themes", "enterprise")
	if err := os.MkdirAll(entDir, 0o700); err != nil {
		return nil, fmt.Errorf("create enterprise theme dir: %w", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(entDir, 0o700)
	}
	entCSS := filepath.Join(entDir, "style.css")
	if err := os.WriteFile(entCSS, enterpriseCSS, 0o600); err != nil {
		return nil, fmt.Errorf("write enterprise style.css: %w", err)
	}

	var cleanRegDir string
	if registeredDir != "" {
		abs, err := filepath.Abs(registeredDir)
		if err != nil {
			return nil, fmt.Errorf("resolve themes dir: %w", err)
		}
		cleanRegDir = abs
	}

	bm := make(map[string]builtinDef, len(builtinDefs))
	for _, d := range builtinDefs {
		bm[d.name] = d
	}

	return &Manager{
		enterpriseDir: entDir,
		registeredDir: cleanRegDir,
		builtinMap:    bm,
	}, nil
}

// ValidateName checks whether name satisfies the strict ThemeName regex.
func ValidateName(name string) bool {
	return NamePattern.MatchString(name)
}

// CheckReady verifies the enterprise theme is readable and, if configured,
// the registered themes directory exists and is readable.
func (m *Manager) CheckReady() error {
	if _, err := os.Stat(filepath.Join(m.enterpriseDir, "style.css")); err != nil {
		return fmt.Errorf("enterprise theme unavailable: %w", err)
	}
	if m.registeredDir != "" {
		if _, err := os.ReadDir(m.registeredDir); err != nil {
			return fmt.Errorf("registered themes dir unreadable: %w", err)
		}
	}
	return nil
}

// List returns all built-in themes followed by valid registered external themes.
func (m *Manager) List() ([]Info, error) {
	out := make([]Info, 0, len(builtinDefs))
	for _, d := range builtinDefs {
		out = append(out, Info{
			Name:        d.name,
			Source:      "builtin",
			Description: d.description,
		})
	}
	if m.registeredDir == "" {
		return out, nil
	}
	entries, err := os.ReadDir(m.registeredDir)
	if err != nil {
		return nil, fmt.Errorf("read registered themes dir: %w", err)
	}
	var regNames []string
	for _, e := range entries {
		name := e.Name()
		if !ValidateName(name) {
			continue
		}
		if _, isBuiltin := m.builtinMap[name]; isBuiltin {
			continue
		}
		if _, err := m.validateRegisteredTheme(name); err == nil {
			regNames = append(regNames, name)
		}
	}
	sort.Strings(regNames)
	for _, name := range regNames {
		out = append(out, Info{
			Name:        name,
			Source:      "registered",
			Description: "Server-registered CSS-only theme",
		})
	}
	return out, nil
}

// Resolve returns the exact value to pass to mhtml's --theme flag.
func (m *Manager) Resolve(name string) (string, error) {
	if !ValidateName(name) {
		return "", fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	if def, ok := m.builtinMap[name]; ok {
		if def.mhtmlNative {
			return def.name, nil
		}
		return m.enterpriseDir, nil
	}
	if m.registeredDir == "" {
		return "", fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	return m.validateRegisteredTheme(name)
}

// validateRegisteredTheme enforces a strict CSS-only policy on registered external themes.
func (m *Manager) validateRegisteredTheme(name string) (string, error) {
	rootReal, err := filepath.EvalSymlinks(m.registeredDir)
	if err != nil {
		return "", fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	candidate := filepath.Join(m.registeredDir, name)
	fi, err := os.Lstat(candidate)
	if err != nil {
		return "", fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return "", fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	candReal, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	rel, err := filepath.Rel(rootReal, candReal)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.Contains(rel, string(filepath.Separator)) {
		return "", fmt.Errorf("%w: theme path escapes themes dir", ErrUnsafeTheme)
	}

	hasStyleCSS := false
	err = filepath.WalkDir(candReal, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == candReal {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlinks not allowed in theme %q", ErrUnsafeTheme, name)
		}
		if d.IsDir() {
			return fmt.Errorf("%w: subdirectories not allowed in CSS-only theme %q", ErrUnsafeTheme, name)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%w: non-regular file in theme %q", ErrUnsafeTheme, name)
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".css" {
			return fmt.Errorf("%w: only .css files allowed in registered theme %q (found %q)", ErrUnsafeTheme, name, d.Name())
		}
		if d.Name() == "style.css" {
			hasStyleCSS = true
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if !hasStyleCSS {
		return "", fmt.Errorf("%w: theme %q missing style.css", ErrNotFound, name)
	}
	return candReal, nil
}
