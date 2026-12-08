package main

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
)

// The brand and folder artwork is the SVG supplied by the project owner. The
// raster copies are only for the desktop shell: the app icon, window icon and
// tray, which take PNG bytes.
//
//go:embed resources/folder.svg
var folderSVGBytes []byte

// resources/icon.png is the 1024px artwork the packager reads. The shell only
// needs a small copy: decoding 1024px into the window and dock costs about
// 4 MB each for pixels that are drawn at 32 to 64 points.
//
//go:embed resources/icon-256.png
var appIconPNG []byte

//go:embed resources/tray.png
var trayIconPNG []byte

var brandMark = ui.MustParseSVG(folderSVGBytes)
