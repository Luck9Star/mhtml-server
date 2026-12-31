package cssfilter

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateAllowed(t *testing.T) {
	cases := []struct {
		name string
		css  string
	}{
		{"empty", ""},
		{"basic rules", ":root { --mhtml-accent: #0369a1; } body { font-size: 16px; }"},
		{"comment", "/* safe comment */ h1 { color: navy; }"},
		{"unicode content escape", `li::before { content: "\2022"; }`},
		{"data image png unquoted", `body { background: url(data:image/png;base64,iVBORw0KGgo=); }`},
		{"data image double quoted uppercase", `body { background: URL( "DATA:IMAGE/PNG;base64,AAA=" ); }`},
		{"data image single quoted", `body { background: url('data:image/webp;base64,AAA='); }`},
		{"custom ident ending in url", `.my-url(not a func) { color: red; }`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := Validate(tc.css); err != nil {
				t.Fatalf("expected allowed, got error: %v", err)
			}
		})
	}
}

func TestValidateBlocked(t *testing.T) {
	cases := []struct {
		name string
		css  string
		want error
	}{
		{"raw angle bracket", `body { color: red; } </style><script>alert(1)</script>`, ErrForbidden},
		{"angle bracket in comment", `/* </style> */ body { color: red; }`, ErrForbidden},
		{"hex escaped angle bracket", `body { content: "\3c /style>"; }`, ErrForbidden},
		{"import lowercase", `@import "https://evil.example/x.css";`, ErrForbidden},
		{"import uppercase", `@IMPORT url("https://evil.example/x.css");`, ErrForbidden},
		{"import split by comment", `@im/**/port "https://evil.example/x.css";`, ErrForbidden},
		{"import hex escape", `@\69 mport "https://evil.example/x.css";`, ErrForbidden},
		{"import backslash escape", `@i\mport "https://evil.example/x.css";`, ErrForbidden},
		{"url http", `body { background: url(http://evil.example/track.png); }`, ErrForbidden},
		{"url https quoted", `body { background: url("https://evil.example/track.png"); }`, ErrForbidden},
		{"url javascript", `body { background: url( "javascript:alert(1)" ); }`, ErrForbidden},
		{"url data text html", `body { background: url(data:text/html,<script>alert(1)</script>); }`, ErrForbidden},
		{"url data text plain", `body { background: url(data:text/plain;base64,AAA=); }`, ErrForbidden},
		{"url backslash in keyword", `body { background: u\rl(data:image/png;base64,AAA=); }`, ErrForbidden},
		{"url hex escape in keyword", `body { background: \75 rl(http://evil.example/a.png); }`, ErrForbidden},
		{"url split by comment", `body { background: u/**/rl(http://evil.example/a.png); }`, ErrForbidden},
		{"url backslash inside arg", `body { background: url("data:image/png;\62 ase64,AAA="); }`, ErrForbidden},
		{"unclosed url", `body { background: url(data:image/png;base64,AAA=`, ErrForbidden},
		{"unclosed comment", `/* unclosed comment`, ErrForbidden},
		{"expression", `body { width: expression(alert(1)); }`, ErrForbidden},
		{"invalid utf8", string([]byte{0xff, 0xfe, 0xfd}), ErrForbidden},
		{"too large", strings.Repeat("a", MaxBytes+1), ErrTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.css)
			if err == nil {
				t.Fatalf("expected error %v, got nil", tc.want)
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("expected error %v, got %v", tc.want, err)
			}
		})
	}
}
