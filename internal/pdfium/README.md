# Bundled PDFium

PDF preview uses Chromium PDFium so the same renderer runs on Linux, macOS,
and Windows without cgo. The shared libraries come from
[`bblanchon/pdfium-binaries`](https://github.com/bblanchon/pdfium-binaries),
build `chromium/8193`.

The library for the current platform is embedded in the binary, extracted to
the user cache on first use, and loaded with `purego`. Rendering stays local;
the PDF is not uploaded anywhere for preview.

PDFium and its third-party notices are in [`licenses/`](licenses/). The main
PDFium license is BSD-3-Clause; see `licenses/pdfium.txt`.
