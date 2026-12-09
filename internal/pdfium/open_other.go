//go:build !linux && !darwin && !windows

package pdfium

import "errors"

func openLibrary(string) (uintptr, error) {
	return 0, errors.New("pdfium: unsupported platform")
}
