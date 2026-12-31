package server

import (
	"os/exec"

	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func renderQuery(t *testing.T, srv *Server, query url.Values, md string) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/render?"+query.Encode(), strings.NewReader(md))
	req.Header.Set("Content-Type", "text/markdown")
	req.Header.Set("X-Request-Id", "localization-request")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("render: %d %s", rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func rawQuery(t *testing.T, srv *Server, theme string, args []string, md string) []byte {
	t.Helper()
	themeArg, err := srv.themes.Resolve(theme)
	if err != nil {
		t.Fatal(err)
	}
	cmd := append([]string{"-", "-", "--no-config", "--no-unsafe-html", "--theme", themeArg}, args...)
	c := exec.Command(srv.bin.Path, cmd...)
	c.Stdin = strings.NewReader(md)
	out, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// longChineseDoc is long enough for the reading time line and the side outline.
func longChineseDoc() string {
	var b strings.Builder
	b.WriteString("# 文档标题\n\n")
	for i := 0; i < 12; i++ {
		b.WriteString("## 第")
		b.WriteString(strings.Repeat("一二三四五六七八九十", 1))
		b.WriteString("节\n\n")
		for j := 0; j < 4; j++ {
			b.WriteString("这是一段用来撑长文档的说明文字，确保页面会显示阅读时间，并且在宽屏幕上显示侧边目录。\n\n")
		}
	}
	b.WriteString("> [!NOTE]\n> 说明内容。\n\n")
	b.WriteString(localizationTable)
	return b.String()
}

func TestPinnedMHTMLStringsPresent(t *testing.T) {
	srv := newTestServer(t, Config{})
	raw := rawQuery(t, srv, "dark", []string{"--lang", "zh-CN"}, longChineseDoc())
	for name, s := range map[string][]byte{
		"note alert title": alertNoteTraditional,
		"outline title":    outlineTitleTraditional,
	} {
		if n := bytes.Count(raw, s); n != 1 {
			t.Errorf("embedded mhtml %s: pinned %s found %d times, want 1", srv.bin.Version, name, n)
		}
	}
	if n := len(readingTimeTraditional.FindAll(raw, -1)); n != 1 {
		t.Errorf("embedded mhtml %s: pinned reading time line found %d times, want 1", srv.bin.Version, n)
	}
}

func TestSimplifiedChineseRemainingStrings(t *testing.T) {
	srv := newTestServer(t, Config{})
	md := longChineseDoc()
	themes := []string{"enterprise", "auto", "light", "dark", "airmail", "majolica", "night-market"}
	for _, lang := range []string{"zh-CN", "zh-Hans", "zh", "zh-SG"} {
		for _, theme := range themes {
			for _, toc := range []string{"false", "true"} {
				q := url.Values{"theme": {theme}, "lang": {lang}, "toc": {toc}}
				got := renderQuery(t, srv, q, md)
				args := []string{"--lang", lang}
				if toc == "true" {
					args = append(args, "--toc")
				}
				raw := rawQuery(t, srv, theme, args, md)
				if !bytes.Equal(got, simplifiedExpectation(t, raw)) {
					t.Errorf("%s/%s/toc=%s: output differs from the pinned replacements", lang, theme, toc)
				}
				for _, bad := range []string{"備註", "目錄", "約 ", "分鐘閱讀"} {
					if bytes.Contains(stripUserAndComments(got), []byte(bad)) {
						t.Errorf("%s/%s/toc=%s: still contains %q", lang, theme, toc, bad)
					}
				}
				if !bytes.Contains(got, []byte("分钟阅读")) {
					t.Errorf("%s/%s/toc=%s: missing simplified reading time", lang, theme, toc)
				}
				if toc == "false" && !bytes.Contains(got, outlineTitleSimplified) {
					t.Errorf("%s/%s: missing simplified outline title", lang, theme)
				}
			}
		}
	}

	for _, lang := range []string{"zh-TW", "zh-HK", "zh-Hant", "zh-Hant-CN", "ja", "ko", "en"} {
		for _, theme := range []string{"enterprise", "auto"} {
			for _, toc := range []string{"false", "true"} {
				q := url.Values{"theme": {theme}, "lang": {lang}, "toc": {toc}}
				got := renderQuery(t, srv, q, md)
				args := []string{"--lang", lang}
				if toc == "true" {
					args = append(args, "--toc")
				}
				if !bytes.Equal(got, rawQuery(t, srv, theme, args, md)) {
					t.Errorf("%s/%s/toc=%s: output differs from raw mhtml", lang, theme, toc)
				}
			}
		}
	}
}

// stripUserAndComments removes the invisible CSS comment that contains
// Traditional characters, and the table-sorting regular expression.
func stripUserAndComments(page []byte) []byte {
	page = bytes.ReplaceAll(page, []byte("/* 欄位順序：拖曳表頭搬移整欄 */"), nil)
	page = bytes.ReplaceAll(page, []byte("[~約≈]"), nil)
	return page
}

func TestSimplifiedChineseMismatchIsLoud(t *testing.T) {
	base := "<!doctype html>\n<html lang=\"zh-CN\">"
	style := string(enhanceStyleOpen) + string(alertNoteTraditional) + "</style>"
	dict := string(enhanceScriptOpen) + string(traditionalDictionary) + "</script>"
	ok := base + style + dict + "</html>"
	if got, err := localizeSimplifiedChinese([]byte(ok), "zh-CN", false); err != nil || bytes.Contains(got, []byte("備註")) {
		t.Fatalf("valid page: err=%v", err)
	}
	cases := map[string]string{
		"changed alert title": base + strings.Replace(style, "備註", "備注", 1) + dict + "</html>",
		"duplicate style":     base + style + style + dict + "</html>",
		"changed reading time": base + style + dict +
			`<p class="doc-meta"><span>大約 3 分鐘閱讀</span><span>1 字</span></p></html>`,
		"duplicate outline": base + style + dict + strings.Repeat(string(outlineTitleTraditional), 2) + "</html>",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := localizeSimplifiedChinese([]byte(in), "zh-CN", false)
			if err == nil {
				t.Fatal("expected mismatch error")
			}
			if string(got) != in {
				t.Fatal("page changed after mismatch")
			}
		})
	}
	// Non-simplified languages are never touched, even if markup differs.
	for _, lang := range []string{"zh-TW", "en", "ja"} {
		in := cases["changed alert title"]
		if got, err := localizeSimplifiedChinese([]byte(in), lang, false); err != nil || string(got) != in {
			t.Errorf("%s: page changed", lang)
		}
	}
}

func TestSimplifiedChineseMismatchWarningKeepsPage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell script")
	}
	var logs bytes.Buffer
	srv := newTestServer(t, Config{Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	page := "<!doctype html>\n<html lang=\"zh-CN\"><style id=\"mhtml-enhance\">.x{}</style>" +
		string(enhanceScriptOpen) + string(traditionalDictionary) + "</script></html>"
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
	got := renderLocalization(t, srv, "zh-CN", "html", localizationTable)
	if string(got) != page {
		t.Errorf("mismatched page was changed: %s", got)
	}
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("missing warning: %s", logs.String())
	}
}

func TestExplicitTocTitleIsKept(t *testing.T) {
	srv := newTestServer(t, Config{})
	md := longChineseDoc()
	for _, title := range []string{"目錄", "目录", "Contents", "自定义标题"} {
		q := url.Values{"theme": {"auto"}, "lang": {"zh-CN"}, "toc": {"true"}, "toc_title": {title}}
		got := renderQuery(t, srv, q, md)
		raw := rawQuery(t, srv, "auto", []string{"--lang", "zh-CN", "--toc", "--toc-title", title}, md)
		want := bytes.Replace(raw, traditionalDictionary, simplifiedDictionary, 1)
		want = bytes.Replace(want, alertNoteTraditional, alertNoteSimplified, 1)
		want = readingTimeTraditional.ReplaceAll(want, readingTimeSimplified)
		if !bytes.Equal(got, want) {
			t.Errorf("toc_title=%q: explicit title or other content changed", title)
		}
		if !bytes.Contains(got, []byte("<strong>"+title+"</strong>")) {
			t.Errorf("toc_title=%q: title missing", title)
		}
	}
}
