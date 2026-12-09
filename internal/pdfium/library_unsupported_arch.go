//go:build ((linux || windows) && !amd64 && !arm64) || (darwin && !amd64 && !arm64)

package pdfium

var library []byte

const libraryName = ""
