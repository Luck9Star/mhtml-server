package cssfilter

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxBytes is the maximum allowed inline CSS size (256 KiB), matching openapi.yaml.
const MaxBytes = 262144

var (
	ErrTooLarge  = errors.New("inline CSS exceeds maximum size")
	ErrForbidden = errors.New("inline CSS violates safety rules")
)

// Validate checks inline CSS against the security policy:
//   - size <= MaxBytes
//   - valid UTF-8
//   - no '<' anywhere (raw or escape-decoded)
//   - no '@import' (case-insensitive, across comments and CSS escapes)
//   - 'url(...)' allowed ONLY for 'data:image/' (case-insensitive), with no backslash escapes in url context
//   - no 'expression(' (legacy IE script execution)
func Validate(css string) error {
	if len(css) > MaxBytes {
		return fmt.Errorf("%w: %d bytes (limit %d)", ErrTooLarge, len(css), MaxBytes)
	}
	if !utf8.ValidString(css) {
		return fmt.Errorf("%w: invalid UTF-8", ErrForbidden)
	}
	if strings.ContainsRune(css, '<') {
		return fmt.Errorf("%w: '<' is not allowed", ErrForbidden)
	}

	// Strip CSS comments (/* ... */) without inserting spaces so comment-split
	// tokens like @im/**/port or u/**/rl( are caught. Reject unclosed comments.
	noComments, err := stripComments(css)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrForbidden, err)
	}

	// Decode CSS escapes to catch hex escapes like \75 rl( or \69 mport or \3c.
	decoded := decodeCSSEscapes(noComments)

	if strings.ContainsRune(decoded, '<') {
		return fmt.Errorf("%w: escaped '<' is not allowed", ErrForbidden)
	}

	lowerDecoded := strings.ToLower(decoded)
	if strings.Contains(lowerDecoded, "@import") {
		return fmt.Errorf("%w: '@import' is not allowed", ErrForbidden)
	}
	if containsFuncCall(lowerDecoded, "expression") {
		return fmt.Errorf("%w: 'expression()' is not allowed", ErrForbidden)
	}

	// Validate all url(...) calls and reject backslash-escaped url( attempts.
	if err := checkURLCalls(noComments, decoded); err != nil {
		return err
	}

	return nil
}

func stripComments(s string) (string, error) {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return "", errors.New("unclosed CSS comment")
			}
			i = i + 2 + end + 2
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String(), nil
}

// decodeCSSEscapes decodes CSS backslash escapes per CSS Syntax Level 3:
//   - \<1-6 hex digits>[optional single whitespace] -> Unicode code point
//   - \<other char> -> that char
func decodeCSSEscapes(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			i++
			continue
		}
		j := i + 1
		hexEnd := j
		for hexEnd < len(s) && hexEnd-j < 6 && isHex(s[hexEnd]) {
			hexEnd++
		}
		if hexEnd > j {
			cp, err := strconv.ParseUint(s[j:hexEnd], 16, 32)
			if err == nil && cp > 0 && cp <= utf8.MaxRune && utf8.ValidRune(rune(cp)) {
				b.WriteRune(rune(cp))
			} else {
				b.WriteRune(utf8.RuneError)
			}
			i = hexEnd
			if i < len(s) {
				if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
					i += 2
				} else if s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\f' {
					i++
				}
			}
			continue
		}
		if s[i+1] == '\n' {
			i += 2
			continue
		}
		if s[i+1] == '\r' {
			if i+2 < len(s) && s[i+2] == '\n' {
				i += 3
			} else {
				i += 2
			}
			continue
		}
		b.WriteByte(s[i+1])
		i += 2
	}
	return b.String()
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

func containsFuncCall(lower, name string) bool {
	needle := name + "("
	idx := 0
	for {
		pos := strings.Index(lower[idx:], needle)
		if pos < 0 {
			return false
		}
		abs := idx + pos
		if abs == 0 || !isIdentChar(lower[abs-1]) {
			return true
		}
		idx = abs + 1
	}
}

func checkURLCalls(noComments, decoded string) error {
	rawURLCount := countURLCalls(strings.ToLower(noComments))
	lowerDecoded := strings.ToLower(decoded)
	decodedURLCount := countURLCalls(lowerDecoded)
	if decodedURLCount > rawURLCount {
		return fmt.Errorf("%w: backslash escapes in 'url()' are not allowed", ErrForbidden)
	}

	lowerRaw := strings.ToLower(noComments)
	idx := 0
	for {
		pos := strings.Index(lowerRaw[idx:], "url(")
		if pos < 0 {
			break
		}
		abs := idx + pos
		if abs > 0 && isIdentChar(lowerRaw[abs-1]) {
			idx = abs + 4
			continue
		}
		argStart := abs + 4
		argEnd, err := findURLClose(noComments, argStart)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrForbidden, err)
		}
		rawArg := noComments[argStart:argEnd]
		if strings.ContainsRune(rawArg, '\\') {
			return fmt.Errorf("%w: backslash escapes inside 'url()' are not allowed", ErrForbidden)
		}
		target := strings.TrimSpace(rawArg)
		if len(target) >= 2 && ((target[0] == '"' && target[len(target)-1] == '"') || (target[0] == '\'' && target[len(target)-1] == '\'')) {
			target = strings.TrimSpace(target[1 : len(target)-1])
		}
		if !strings.HasPrefix(strings.ToLower(target), "data:image/") {
			return fmt.Errorf("%w: 'url()' only allows 'data:image/' URIs", ErrForbidden)
		}
		idx = argEnd + 1
	}
	return nil
}

func countURLCalls(lower string) int {
	count := 0
	idx := 0
	for {
		pos := strings.Index(lower[idx:], "url(")
		if pos < 0 {
			break
		}
		abs := idx + pos
		if abs == 0 || !isIdentChar(lower[abs-1]) {
			count++
		}
		idx = abs + 4
	}
	return count
}

func findURLClose(s string, start int) (int, error) {
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == ')' {
			return i, nil
		}
	}
	return -1, errors.New("unclosed 'url('")
}
