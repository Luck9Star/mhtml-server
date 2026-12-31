package mhtmlbin

import _ "embed"

//go:embed bins/mhtml-linux-arm64.gz
var embeddedGZ []byte

const expectedGZSHA256 = "7a83d186a1a8b18b982536b2fe0e7dbfc9a2e0282f0ff83a49349ba53c9b0f0e"
