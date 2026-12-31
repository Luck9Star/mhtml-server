package mhtmlbin

import _ "embed"

//go:embed bins/mhtml-win32-arm64.exe.gz
var embeddedGZ []byte

const expectedGZSHA256 = "7c57b7d20a13107dc0f492964bc7f589723fab186b3b0114681ed1c67d9c513a"
