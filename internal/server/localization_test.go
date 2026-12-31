package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"unicode"

	"github.com/Luck9Star/mhtml-server/internal/mhtmlbin"
)

const localizationTable = `| 名称 | 数量 |
|---|---|
| 苹果 | 3 |
| 香蕉 | 5 |
`

func renderLocalization(t *testing.T, srv *Server, lang, output, md string) []byte {
	t.Helper()
	q := url.Values{"theme": {"dark"}, "lang": {lang}, "output": {output}}
	if lang == "" {
		q.Del("lang")
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/render?"+q.Encode(), strings.NewReader(md))
	req.Header.Set("Content-Type", "text/markdown")
	req.Header.Set("X-Request-Id", "localization-request")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("render %q: %d %s", lang, rec.Code, rec.Body.String())
	}
	if output == "json" {
		var body struct {
			HTML string `json:"html"`
			Meta struct {
				Bytes int `json:"bytes"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Meta.Bytes != len(body.HTML) {
			t.Fatalf("meta.bytes = %d, HTML length = %d", body.Meta.Bytes, len(body.HTML))
		}
		return []byte(body.HTML)
	}
	return rec.Body.Bytes()
}

func rawLocalization(t *testing.T, srv *Server, lang, md string) []byte {
	t.Helper()
	args := []string{"-", "-", "--no-config", "--no-unsafe-html", "--theme", "dark"}
	if lang != "" {
		args = append(args, "--lang", lang)
	}
	cmd := exec.Command(srv.bin.Path, args...)
	cmd.Stdin = strings.NewReader(md)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func extractEnhance(t *testing.T, page []byte) []byte {
	t.Helper()
	start := bytes.Index(page, enhanceScriptOpen)
	if start < 0 {
		t.Fatal("mhtml-enhance-js script not found")
	}
	script := page[start+len(enhanceScriptOpen):]
	end := bytes.Index(script, []byte("</script>"))
	if end < 0 {
		t.Fatal("mhtml-enhance-js script not closed")
	}
	return script[:end]
}

func TestLocalizationMatchesPinnedMHTML(t *testing.T) {
	srv := newTestServer(t, Config{})
	platform := runtime.GOOS + "/" + runtime.GOARCH
	if mhtmlbin.Version != localizationMHTMLVersion || srv.bin.Version != localizationMHTMLVersion {
		t.Fatalf("dictionary is for mhtml %s, but server embeds %s; review the localization dictionaries", localizationMHTMLVersion, srv.bin.Version)
	}
	if want, ok := localizationMHTMLSHA256[platform]; !ok || want != srv.bin.GZSHA256 {
		t.Fatalf("mhtml checksum changed for %s; review the localization dictionaries", platform)
	}
	files, err := filepath.Glob("../mhtmlbin/embed_*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, file := range files {
		base := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "embed_"), ".go")
		if base == "unsupported" {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		key := strings.Replace(base, "_", "/", 1)
		want, ok := localizationMHTMLSHA256[key]
		if !ok || !bytes.Contains(data, []byte("expectedGZSHA256 = \""+want+"\"")) {
			t.Errorf("localization checksum does not match %s", file)
		}
		found++
	}
	if found != len(localizationMHTMLSHA256) {
		t.Errorf("found %d platform builds, have %d localization checksums", found, len(localizationMHTMLSHA256))
	}

	raw := rawLocalization(t, srv, "zh-CN", localizationTable)
	if n := bytes.Count(extractEnhance(t, raw), traditionalDictionary); n != 1 {
		t.Fatalf("embedded mhtml %s: original dictionary found %d times in mhtml-enhance-js, want 1", srv.bin.Version, n)
	}
	if _, err := localizeEnhanceUI(raw, "zh-CN"); err != nil {
		t.Fatal(err)
	}
}

func TestLocalizationRenderedLanguages(t *testing.T) {
	srv := newTestServer(t, Config{})

	// Characters that occur only in the original dictionary.
	newChars := map[rune]bool{}
	for _, c := range string(simplifiedDictionary) {
		newChars[c] = true
	}
	traditional := []string{"匯出", "篩選", "還原", "顯示"}
	seen := map[rune]bool{}
	for _, c := range string(traditionalDictionary) {
		if unicode.Is(unicode.Han, c) && !newChars[c] && !seen[c] {
			traditional = append(traditional, string(c))
			seen[c] = true
		}
	}

	for _, lang := range []string{"zh-CN", "zh-Hans", "zh", "zh-SG", "zh-Hans-CN", "ZH-cn", "zH-hAnS-cN"} {
		for _, output := range []string{"html", "json"} {
			t.Run(lang+"/"+output, func(t *testing.T) {
				got := renderLocalization(t, srv, lang, output, localizationTable)
				script := extractEnhance(t, got)
				for _, word := range traditional {
					if strings.Contains(string(script), word) {
						t.Errorf("enhance script still contains %q", word)
					}
				}
				for _, word := range []string{"筛选表格内容…", "显示 ", "导出 CSV", "左右滚动", "拖动", "升序", "降序", "复制", "还原顺序与列宽"} {
					if !bytes.Contains(script, []byte(word)) {
						t.Errorf("enhance script missing %q", word)
					}
				}
				raw := rawLocalization(t, srv, lang, localizationTable)
				want := simplifiedExpectation(t, raw)
				if !bytes.Equal(got, want) {
					t.Error("output differs from the pinned Simplified Chinese replacements in raw mhtml output")
				}
			})
		}
	}

	for _, lang := range []string{"zh-TW", "zh-HK", "zh-Hant", "zh-Hant-CN", "ja", "ko", "en"} {
		for _, output := range []string{"html", "json"} {
			t.Run(lang+"/"+output, func(t *testing.T) {
				got := renderLocalization(t, srv, lang, output, localizationTable)
				raw := rawLocalization(t, srv, lang, localizationTable)
				if !bytes.Equal(got, raw) {
					t.Errorf("%s output differs from raw mhtml", lang)
				}
			})
		}
	}
}

func TestLocalizationDictionaryStructure(t *testing.T) {
	literals := regexp.MustCompile("'([^']*)'")
	before := literals.ReplaceAll(traditionalDictionary, []byte("''"))
	after := literals.ReplaceAll(simplifiedDictionary, []byte("''"))
	if !bytes.Equal(before, after) {
		t.Fatal("dictionary keys or JavaScript structure changed")
	}
	tokens := regexp.MustCompile("%[-+#0-9.]*[sdvqfxX]|\\$\\{[^}]*\\}")
	a := tokens.FindAllString(string(traditionalDictionary), -1)
	b := tokens.FindAllString(string(simplifiedDictionary), -1)
	if strings.Join(a, "\x00") != strings.Join(b, "\x00") {
		t.Errorf("placeholders changed: %q != %q", a, b)
	}
}

func joinBytes(parts ...[]byte) []byte {
	return bytes.Join(parts, nil)
}

func TestLocalizationRestrictedToEnhanceScript(t *testing.T) {
	prefix := joinBytes([]byte("<html lang=\"zh-CN\"><div>"), traditionalDictionary, []byte("</div>"))
	suffix := joinBytes([]byte("</script><footer>"), traditionalDictionary, []byte("</footer>"))
	open := enhanceScriptOpen
	page := joinBytes(prefix, open, traditionalDictionary, suffix)
	want := joinBytes(prefix, open, simplifiedDictionary, suffix)
	got, err := localizeEnhanceUI(page, "zh-CN")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("unexpected replacement: err=%v", err)
	}

	cases := map[string][]byte{
		"changed dictionary":   joinBytes(prefix, open, []byte("{ changed: true }"), suffix),
		"duplicate dictionary": joinBytes(open, traditionalDictionary, traditionalDictionary, []byte("</script>")),
		"duplicate script":     joinBytes(open, traditionalDictionary, []byte("</script>"), open, traditionalDictionary, []byte("</script>")),
		"unclosed script":      joinBytes(open, traditionalDictionary),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := localizeEnhanceUI(input, "zh-CN")
			if err == nil {
				t.Fatal("expected mismatch error")
			}
			if !bytes.Equal(got, input) {
				t.Fatal("page changed after mismatch")
			}
		})
	}
}

func TestLocalizationMismatchWarning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell script")
	}
	var logs bytes.Buffer
	srv := newTestServer(t, Config{Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	page := "<!doctype html>\n<html lang=\"zh-CN\"><script id=\"mhtml-enhance-js\">var T = {};</script></html>"
	dir := t.TempDir()
	htmlPath := filepath.Join(dir, "page.html")
	fake := filepath.Join(dir, "mhtml")
	if err := os.WriteFile(htmlPath, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fake, []byte("#!/bin/sh\ncat '"+htmlPath+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	srv.bin.Path = fake
	for _, output := range []string{"html", "json"} {
		logs.Reset()
		got := renderLocalization(t, srv, "zh-CN", output, localizationTable)
		if string(got) != page {
			t.Errorf("%s: mismatched page was changed: %s", output, got)
		}
		log := logs.String()
		if !strings.Contains(log, "level=WARN") || !strings.Contains(log, "request_id=localization-request") {
			t.Errorf("%s: missing warning with request id: %s", output, log)
		}
	}
}

func TestDefaultLanguageAndDisabledEnhance(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	auto := newTestServer(t, Config{Logger: logger})
	fixed := newTestServer(t, Config{DefaultLang: "zh-CN", Logger: logger})

	english := "English document.\n\n| Name | Count |\n|---|---|\n| A | 1 |\n"
	chinese := "这是简体中文的文件，说明开发流程与项目背景，让工程师了解需求。\n\n" + localizationTable
	traditional := "這是繁體中文的文件，說明開發流程與專案背景，讓工程師了解需求。\n\n" + localizationTable

	check := func(page []byte, lang string, simplified bool) {
		t.Helper()
		if got := effectivePageLang(page, ""); got != lang {
			t.Errorf("lang = %q, want %q", got, lang)
		}
		script := extractEnhance(t, page)
		want := traditionalDictionary
		if simplified {
			want = simplifiedDictionary
		}
		if !bytes.Contains(script, want) {
			t.Errorf("%s: unexpected dictionary", lang)
		}
	}
	check(renderLocalization(t, auto, "", "html", english), "en", false)
	check(renderLocalization(t, auto, "", "json", chinese), "zh-Hans", true)
	check(renderLocalization(t, auto, "", "html", traditional), "zh-Hant", false)
	check(renderLocalization(t, fixed, "", "json", english), "zh-CN", true)
	check(renderLocalization(t, fixed, "en", "html", english), "en", false)

	plain := renderLocalization(t, auto, "zh-CN", "html", "Hello")
	if bytes.Contains(plain, enhanceScriptOpen) {
		t.Fatal("plain page unexpectedly has the enhance script")
	}
	if !bytes.Equal(plain, simplifiedExpectation(t, rawLocalization(t, auto, "zh-CN", "Hello"))) {
		t.Error("page without enhance script: unexpected change")
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/render?theme=dark&lang=zh-CN&enhance=false", strings.NewReader(localizationTable))
	req.Header.Set("Content-Type", "text/markdown")
	rec := httptest.NewRecorder()
	auto.ServeHTTP(rec, req)
	if rec.Code != 200 || bytes.Contains(rec.Body.Bytes(), enhanceScriptOpen) {
		t.Errorf("disabled enhance: status %d", rec.Code)
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("unexpected warning: %s", logs.String())
	}

	for _, lang := range []string{"", "auto", "AUTO", "zh-CN", "en"} {
		if err := ValidateDefaultLang(lang); err != nil {
			t.Errorf("ValidateDefaultLang(%q): %v", lang, err)
		}
	}
	if err := ValidateDefaultLang("../invalid"); err == nil {
		t.Error("expected invalid default language to fail")
	}
}

// simplifiedExpectation applies every pinned Simplified Chinese replacement to
// raw mhtml output, and fails if a pinned mhtml 0.8.0 string is missing.
func simplifiedExpectation(t *testing.T, raw []byte) []byte {
	t.Helper()
	want := raw
	if bytes.Contains(raw, enhanceScriptOpen) {
		if n := bytes.Count(raw, traditionalDictionary); n != 1 {
			t.Fatalf("pinned dictionary found %d times", n)
		}
		want = bytes.Replace(want, traditionalDictionary, simplifiedDictionary, 1)
	}
	if bytes.Contains(raw, enhanceStyleOpen) {
		if n := bytes.Count(raw, alertNoteTraditional); n != 1 {
			t.Fatalf("pinned note alert title found %d times", n)
		}
		want = bytes.Replace(want, alertNoteTraditional, alertNoteSimplified, 1)
	}
	want = bytes.Replace(want, outlineTitleTraditional, outlineTitleSimplified, 1)
	want = readingTimeTraditional.ReplaceAll(want, readingTimeSimplified)
	return want
}
