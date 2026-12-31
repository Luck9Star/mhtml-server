package mhtmlbin

import _ "embed"

//go:embed bins/mhtml-darwin-arm64.gz
var embeddedGZ []byte

const expectedGZSHA256 = "84e34a3a1e192a874a206ff6f8b16d415f0a82314364c6e483a4f6b239f7ec81"
