package db

import _ "embed"

//go:embed seed/copy-code.js
var SeedCopyCodeJS string

//go:embed seed/fonts/inter-latin.woff2
var SeedInterLatinWOFF2 []byte
