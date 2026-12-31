package server

import (
	"bytes"
	"fmt"
	"regexp"
)

// Other Simplified Chinese fixes for text that mhtml 0.8.0 writes itself.
// Each rule matches the exact mhtml 0.8.0 markup, only inside the element or
// style block that mhtml generates, and only for Simplified Chinese pages.

var (
	enhanceStyleOpen  = []byte(`<style id="mhtml-enhance">`)
	styleClosePattern = regexp.MustCompile(`(?i)</style[\t\n\f\r />][^>]*>`)

	// Built-in enhance.css: .is-cjk .markdown-alert-note { --alert-title: "ℹ️  備註"; }
	alertNoteTraditional = []byte(".is-cjk .markdown-alert-note { --alert-title: \"ℹ️  備註\"; }")
	alertNoteSimplified  = []byte(".is-cjk .markdown-alert-note { --alert-title: \"ℹ️  备注\"; }")

	// Side outline title when the request does not set toc_title and does not
	// enable --toc (render.rs picks "目錄" for CJK documents in that case).
	outlineTitleTraditional = []byte("<nav class=\"toc toc-side\" aria-label=\"目錄\">\n<strong>目錄</strong>\n")
	outlineTitleSimplified  = []byte("<nav class=\"toc toc-side\" aria-label=\"目录\">\n<strong>目录</strong>\n")

	// Reading time line under the title of longer CJK documents.
	readingTimeTraditional = regexp.MustCompile(`<p class="doc-meta"><span>約 ([0-9]+) 分鐘閱讀</span><span>`)
	readingTimeSimplified  = []byte(`<p class="doc-meta"><span>约 ${1} 分钟阅读</span><span>`)
	docMetaOpen            = []byte(`<p class="doc-meta">`)
)

// localizeSimplifiedChinese applies every Simplified Chinese fix.
// On any mismatch it returns the original page unchanged and an error, so the
// caller can log a warning and serve the original page.
// keepOutlineTitle is set when the request chose its own toc_title, which is
// then left exactly as written.
func localizeSimplifiedChinese(page []byte, lang string, keepOutlineTitle bool) ([]byte, error) {
	if !isSimplifiedChinese(lang) {
		return page, nil
	}
	out, err := localizeEnhanceUI(page, lang)
	if err != nil {
		return page, err
	}
	if out, err = localizeAlertNoteTitle(out); err != nil {
		return page, err
	}
	if !keepOutlineTitle {
		out, err = localizeOutlineTitle(out)
	}
	if err != nil {
		return page, err
	}
	if out, err = localizeReadingTime(out); err != nil {
		return page, err
	}
	return out, nil
}

// styleBlock returns the content range of the single <style id="..."> block.
func styleBlock(page, open []byte) (start, end int, found bool, err error) {
	switch n := bytes.Count(page, open); n {
	case 0:
		return 0, 0, false, nil
	case 1:
	default:
		return 0, 0, false, fmt.Errorf("expected one %s block, found %d", open, n)
	}
	start = bytes.Index(page, open) + len(open)
	closing := styleClosePattern.FindIndex(page[start:])
	if closing == nil {
		return 0, 0, false, fmt.Errorf("%s block is not closed", open)
	}
	return start, start + closing[0], true, nil
}

func localizeAlertNoteTitle(page []byte) ([]byte, error) {
	start, end, found, err := styleBlock(page, enhanceStyleOpen)
	if err != nil || !found {
		return page, err
	}
	style := page[start:end]
	if n := bytes.Count(style, alertNoteTraditional); n != 1 {
		return page, fmt.Errorf("expected one mhtml %s Traditional Chinese note alert title in mhtml-enhance, found %d", localizationMHTMLVersion, n)
	}
	out := make([]byte, 0, len(page)-len(alertNoteTraditional)+len(alertNoteSimplified))
	out = append(out, page[:start]...)
	out = append(out, bytes.Replace(style, alertNoteTraditional, alertNoteSimplified, 1)...)
	out = append(out, page[end:]...)
	return out, nil
}

func localizeOutlineTitle(page []byte) ([]byte, error) {
	switch n := bytes.Count(page, outlineTitleTraditional); n {
	case 0:
		return page, nil
	case 1:
		return bytes.Replace(page, outlineTitleTraditional, outlineTitleSimplified, 1), nil
	default:
		return page, fmt.Errorf("expected at most one mhtml %s Traditional Chinese outline title, found %d", localizationMHTMLVersion, n)
	}
}

func localizeReadingTime(page []byte) ([]byte, error) {
	switch n := bytes.Count(page, docMetaOpen); n {
	case 0:
		return page, nil
	case 1:
	default:
		return page, fmt.Errorf("expected at most one reading time line, found %d", n)
	}
	at := bytes.Index(page, docMetaOpen)
	lineEnd := bytes.IndexByte(page[at:], '\n')
	if lineEnd < 0 {
		lineEnd = len(page) - at
	}
	line := page[at : at+lineEnd]
	if !readingTimeTraditional.Match(line) {
		// English documents use "N min read", which needs no change.
		if bytes.Contains(line, []byte(" min read</span>")) {
			return page, nil
		}
		return page, fmt.Errorf("reading time line does not match mhtml %s output: %q", localizationMHTMLVersion, line)
	}
	out := make([]byte, 0, len(page))
	out = append(out, page[:at]...)
	out = append(out, readingTimeTraditional.ReplaceAll(line, readingTimeSimplified)...)
	out = append(out, page[at+lineEnd:]...)
	return out, nil
}
