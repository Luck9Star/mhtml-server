package mhtmlbin

import _ "embed"

//go:embed bins/mhtml-win32-x64.exe.gz
var embeddedGZ []byte

const expectedGZSHA256 = "1b7b38f4cd0a0832d5e6fad7876d13eee6d7654878adf779090b255359857fc2"
