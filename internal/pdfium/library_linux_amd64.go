//go:build linux && amd64

package pdfium

import _ "embed"

//go:embed libs/linux-amd64/libpdfium.so
var library []byte

const libraryName = "libpdfium.so"
