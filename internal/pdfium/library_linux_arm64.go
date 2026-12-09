//go:build linux && arm64

package pdfium

import _ "embed"

//go:embed libs/linux-arm64/libpdfium.so
var library []byte

const libraryName = "libpdfium.so"
