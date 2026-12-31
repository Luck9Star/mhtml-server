package mhtmlbin

import _ "embed"

//go:embed bins/mhtml-darwin-x64.gz
var embeddedGZ []byte

const expectedGZSHA256 = "0e812ba15bf4ffb28c6b467462f3eb6a3129885999688e75fa951083caf34f66"
