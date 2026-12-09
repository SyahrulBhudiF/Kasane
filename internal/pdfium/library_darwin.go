//go:build darwin

package pdfium

import _ "embed"

//go:embed libs/darwin-universal/libpdfium.dylib
var library []byte

const libraryName = "libpdfium.dylib"
