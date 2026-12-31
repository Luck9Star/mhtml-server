package server

import (
	"bytes"
	_ "embed"
	"fmt"
	"regexp"
	"strings"
)

// Dictionaries for the interactive UI embedded by mhtml 0.8.0.
// When updating mhtml, compare these files with the new binary and update
// the version and compressed-binary checksums below.
const localizationMHTMLVersion = "0.8.0"

var localizationMHTMLSHA256 = map[string]string{
	"darwin/amd64":  "0e812ba15bf4ffb28c6b467462f3eb6a3129885999688e75fa951083caf34f66",
	"darwin/arm64":  "84e34a3a1e192a874a206ff6f8b16d415f0a82314364c6e483a4f6b239f7ec81",
	"linux/amd64":   "cfedc1ee4406dbacbb681de1d910068b5924f907e00a46536a6b6f9b05f369bc",
	"linux/arm64":   "7a83d186a1a8b18b982536b2fe0e7dbfc9a2e0282f0ff83a49349ba53c9b0f0e",
	"windows/amd64": "1b7b38f4cd0a0832d5e6fad7876d13eee6d7654878adf779090b255359857fc2",
	"windows/arm64": "7c57b7d20a13107dc0f492964bc7f589723fab186b3b0114681ed1c67d9c513a",
}

//go:embed localization/enhance-zh-Hant.txt
var traditionalDictionary []byte

//go:embed localization/enhance-zh-Hans.txt
var simplifiedDictionary []byte

var (
	enhanceScriptOpen  = []byte("<script id=\"mhtml-enhance-js\">")
	scriptClosePattern = regexp.MustCompile("(?i)</script[\\t\\n\\f\\r />][^>]*>")
	htmlLangPattern    = regexp.MustCompile("(?i)^\\s*(?:<!doctype[^>]*>\\s*)?<html(?:\\s[^>]*)?\\slang=\"([^\"]*)\"")
)

func isSimplifiedChinese(lang string) bool {
	parts := strings.Split(strings.ToLower(lang), "-")
	if parts[0] != "zh" {
		return false
	}
	if len(parts) == 1 {
		return true
	}
	// An explicit script takes precedence over the region, so zh-Hant-CN
	// remains Traditional Chinese.
	switch parts[1] {
	case "hans", "cn", "sg":
		return true
	default:
		return false
	}
}

// localizeEnhanceUI replaces only the pinned dictionary in the enhance script.
// A page without an enhance script is normal when enhancements are disabled
// or the document has no interactive content.
func localizeEnhanceUI(page []byte, lang string) (out []byte, err error) {
	if !isSimplifiedChinese(lang) {
		return page, nil
	}
	count := bytes.Count(page, enhanceScriptOpen)
	if count == 0 {
		return page, nil
	}
	if count != 1 {
		return page, fmt.Errorf("expected one mhtml-enhance-js script, found %d", count)
	}
	start := bytes.Index(page, enhanceScriptOpen) + len(enhanceScriptOpen)
	closing := scriptClosePattern.FindIndex(page[start:])
	if closing == nil {
		return page, fmt.Errorf("mhtml-enhance-js script is not closed")
	}
	end := start + closing[0]
	script := page[start:end]
	if n := bytes.Count(script, traditionalDictionary); n != 1 {
		return page, fmt.Errorf("expected one mhtml %s Traditional Chinese dictionary in mhtml-enhance-js, found %d", localizationMHTMLVersion, n)
	}
	out = make([]byte, 0, len(page)-len(traditionalDictionary)+len(simplifiedDictionary))
	out = append(out, page[:start]...)
	out = append(out, bytes.Replace(script, traditionalDictionary, simplifiedDictionary, 1)...)
	out = append(out, page[end:]...)
	return out, nil
}

func effectivePageLang(page []byte, fallback string) string {
	head := page
	if len(head) > 4096 {
		head = head[:4096]
	}
	if m := htmlLangPattern.FindSubmatch(head); m != nil {
		return strings.TrimSpace(string(m[1]))
	}
	return fallback
}

// ValidateDefaultLang checks the server-level default language setting.
// "auto" preserves mhtml's language detection.
func ValidateDefaultLang(lang string) error {
	if lang == "" || strings.EqualFold(lang, "auto") || langPattern.MatchString(lang) {
		return nil
	}
	return fmt.Errorf("invalid default language %q: use auto or a language tag such as zh-CN or en", lang)
}
