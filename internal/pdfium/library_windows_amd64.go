//go:build windows && amd64

package pdfium

import _ "embed"

//go:embed libs/windows-amd64/pdfium.dll
var library []byte

const libraryName = "pdfium.dll"
