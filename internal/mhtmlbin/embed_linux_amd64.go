package mhtmlbin

import _ "embed"

//go:embed bins/mhtml-linux-x64.gz
var embeddedGZ []byte

const expectedGZSHA256 = "cfedc1ee4406dbacbb681de1d910068b5924f907e00a46536a6b6f9b05f369bc"
