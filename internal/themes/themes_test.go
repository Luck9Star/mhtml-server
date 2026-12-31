package themes

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateName(t *testing.T) {
	valid := []string{"enterprise", "auto", "light", "dark", "night-market", "corp_v2", "A1", strings.Repeat("a", 64)}
	for _, name := range valid {
		if !ValidateName(name) {
			t.Errorf("expected valid theme name: %q", name)
		}
	}

	invalid := []string{
		"",
		"../etc",
		"..",
		"/etc/passwd",
		"a/b",
		`a\b`,
		"%2e%2e%2f",
		"-leading-dash",
		"_leading-underscore",
		"has space",
		"has.dot",
		strings.Repeat("a", 65),
	}
	for _, name := range invalid {
		if ValidateName(name) {
			t.Errorf("expected invalid theme name: %q", name)
		}
	}
}

func TestManagerBuiltinAndRegistered(t *testing.T) {
	cacheDir := t.TempDir()
	regDir := t.TempDir()

	goodDir := filepath.Join(regDir, "corp-blue")
	if err := os.MkdirAll(goodDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goodDir, "style.css"), []byte("body { color: blue; }"), 0o644); err != nil {
		t.Fatal(err)
	}

	badHTMLDir := filepath.Join(regDir, "evil-html")
	if err := os.MkdirAll(badHTMLDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(badHTMLDir, "style.css"), []byte("body {}"), 0o644)
	_ = os.WriteFile(filepath.Join(badHTMLDir, "footer.html"), []byte("<script>alert(1)</script>"), 0o644)

	badSubDir := filepath.Join(regDir, "evil-sub")
	_ = os.MkdirAll(filepath.Join(badSubDir, "elements"), 0o755)
	_ = os.WriteFile(filepath.Join(badSubDir, "style.css"), []byte("body {}"), 0o644)

	mgr, err := NewManager(cacheDir, regDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	if err := mgr.CheckReady(); err != nil {
		t.Fatalf("CheckReady failed: %v", err)
	}

	entPath, err := mgr.Resolve("enterprise")
	if err != nil {
		t.Fatalf("Resolve(enterprise) failed: %v", err)
	}
	if filepath.Base(entPath) != "enterprise" {
		t.Fatalf("expected dir basename 'enterprise', got %q", entPath)
	}

	if got, err := mgr.Resolve("dark"); err != nil || got != "dark" {
		t.Fatalf("Resolve(dark) = %q, %v", got, err)
	}

	if got, err := mgr.Resolve("corp-blue"); err != nil || filepath.Base(got) != "corp-blue" {
		t.Fatalf("Resolve(corp-blue) = %q, %v", got, err)
	}

	if _, err := mgr.Resolve("evil-html"); !errors.Is(err, ErrUnsafeTheme) {
		t.Fatalf("expected ErrUnsafeTheme for evil-html, got %v", err)
	}
	if _, err := mgr.Resolve("evil-sub"); !errors.Is(err, ErrUnsafeTheme) {
		t.Fatalf("expected ErrUnsafeTheme for evil-sub, got %v", err)
	}

	if _, err := mgr.Resolve("../etc"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("expected ErrInvalidName for traversal, got %v", err)
	}

	list, err := mgr.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	names := map[string]string{}
	for _, item := range list {
		names[item.Name] = item.Source
	}
	if names["enterprise"] != "builtin" {
		t.Errorf("enterprise missing or wrong source: %v", names)
	}
	if names["corp-blue"] != "registered" {
		t.Errorf("corp-blue missing or wrong source: %v", names)
	}
	if _, exists := names["evil-html"]; exists {
		t.Errorf("evil-html should not be listed")
	}
}
