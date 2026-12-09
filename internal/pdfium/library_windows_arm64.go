//go:build windows && arm64

package pdfium

import _ "embed"

//go:embed libs/windows-arm64/pdfium.dll
var library []byte

const libraryName = "pdfium.dll"
