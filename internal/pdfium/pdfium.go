// Package pdfium renders the first page of a PDF through a bundled PDFium
// library. It keeps the renderer identical on Linux, macOS, and Windows
// without requiring cgo.
package pdfium

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// ErrUnavailable means PDF preview cannot run on this build or the bundled
// library could not be loaded.
var ErrUnavailable = errors.New("pdfium: preview unavailable")

const libraryVersion = "chromium-8193"

var (
	loadOnce sync.Once
	loadErr  error
	renderMu sync.Mutex

	fpdfInitLibrary      func()
	fpdfLoadMemDocument  func(unsafe.Pointer, int32, unsafe.Pointer) uintptr
	fpdfGetPageCount     func(uintptr) int32
	fpdfLoadPage         func(uintptr, int32) uintptr
	fpdfGetPageWidth     func(uintptr) float64
	fpdfGetPageHeight    func(uintptr) float64
	fpdfBitmapCreateEx   func(int32, int32, int32, uintptr, int32) uintptr
	fpdfRenderPageBitmap func(uintptr, uintptr, int32, int32, int32, int32, int32, int32)
	fpdfBitmapDestroy    func(uintptr)
	fpdfClosePage        func(uintptr)
	fpdfCloseDocument    func(uintptr)
	fpdfGetLastError     func() uint64
)

// RenderFirstPage renders page one at most maxSide pixels on its longer side.
func RenderFirstPage(data []byte, maxSide int) (image.Image, error) {
	// PDFium's global library is shared by previews and grid thumbnails;
	// serialize the calls rather than relying on undocumented thread safety.
	renderMu.Lock()
	defer renderMu.Unlock()
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty document", ErrUnavailable)
	}
	if maxSide <= 0 {
		maxSide = 1280
	}
	if err := load(); err != nil {
		return nil, err
	}
	doc := fpdfLoadMemDocument(unsafe.Pointer(&data[0]), int32(len(data)), nil)
	if doc == 0 {
		return nil, fmt.Errorf("%w: could not read PDF (error %d)", ErrUnavailable, fpdfGetLastError())
	}
	defer func() {
		fpdfCloseDocument(doc)
		runtime.KeepAlive(data)
	}()
	if fpdfGetPageCount(doc) < 1 {
		return nil, fmt.Errorf("%w: PDF has no pages", ErrUnavailable)
	}
	page := fpdfLoadPage(doc, 0)
	if page == 0 {
		return nil, fmt.Errorf("%w: could not load page one", ErrUnavailable)
	}
	defer fpdfClosePage(page)

	width, height := fpdfGetPageWidth(page), fpdfGetPageHeight(page)
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("%w: page has no size", ErrUnavailable)
	}
	scale := float64(maxSide) / max(width, height)
	if scale <= 0 {
		return nil, fmt.Errorf("%w: invalid page scale", ErrUnavailable)
	}
	pw, ph := int(width*scale), int(height*scale)
	if pw < 1 {
		pw = 1
	}
	if ph < 1 {
		ph = 1
	}
	if pw > 4096 || ph > 4096 {
		return nil, fmt.Errorf("%w: page is too large", ErrUnavailable)
	}
	stride := pw * 4
	buf := make([]byte, stride*ph)
	bitmap := fpdfBitmapCreateEx(int32(pw), int32(ph), 4, uintptr(unsafe.Pointer(&buf[0])), int32(stride))
	if bitmap == 0 {
		return nil, fmt.Errorf("%w: could not allocate page bitmap", ErrUnavailable)
	}
	defer fpdfBitmapDestroy(bitmap)
	fpdfRenderPageBitmap(bitmap, page, 0, 0, int32(pw), int32(ph), 0, 1)
	runtime.KeepAlive(buf)

	img := image.NewRGBA(image.Rect(0, 0, pw, ph))
	for y := 0; y < ph; y++ {
		src := y * stride
		dst := y * img.Stride
		for x := 0; x < pw; x++ {
			// PDFium writes BGRA; Go expects RGBA.
			img.Pix[dst+x*4] = buf[src+x*4+2]
			img.Pix[dst+x*4+1] = buf[src+x*4+1]
			img.Pix[dst+x*4+2] = buf[src+x*4]
			img.Pix[dst+x*4+3] = 255
		}
	}
	return img, nil
}

func load() error {
	loadOnce.Do(func() {
		path, err := extractLibrary()
		if err != nil {
			loadErr = err
			return
		}
		handle, err := purego.Dlopen(path, purego.RTLD_NOW)
		if err != nil {
			loadErr = fmt.Errorf("%w: load bundled library: %v", ErrUnavailable, err)
			return
		}
		if err := bind(handle); err != nil {
			loadErr = err
			return
		}
		fpdfInitLibrary()
	})
	return loadErr
}

func bind(handle uintptr) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("%w: bind library: %v", ErrUnavailable, recovered)
		}
	}()
	purego.RegisterLibFunc(&fpdfInitLibrary, handle, "FPDF_InitLibrary")
	purego.RegisterLibFunc(&fpdfLoadMemDocument, handle, "FPDF_LoadMemDocument")
	purego.RegisterLibFunc(&fpdfGetPageCount, handle, "FPDF_GetPageCount")
	purego.RegisterLibFunc(&fpdfLoadPage, handle, "FPDF_LoadPage")
	purego.RegisterLibFunc(&fpdfGetPageWidth, handle, "FPDF_GetPageWidth")
	purego.RegisterLibFunc(&fpdfGetPageHeight, handle, "FPDF_GetPageHeight")
	purego.RegisterLibFunc(&fpdfBitmapCreateEx, handle, "FPDFBitmap_CreateEx")
	purego.RegisterLibFunc(&fpdfRenderPageBitmap, handle, "FPDF_RenderPageBitmap")
	purego.RegisterLibFunc(&fpdfBitmapDestroy, handle, "FPDFBitmap_Destroy")
	purego.RegisterLibFunc(&fpdfClosePage, handle, "FPDF_ClosePage")
	purego.RegisterLibFunc(&fpdfCloseDocument, handle, "FPDF_CloseDocument")
	purego.RegisterLibFunc(&fpdfGetLastError, handle, "FPDF_GetLastError")
	return nil
}

func extractLibrary() (string, error) {
	if len(library) == 0 || libraryName == "" {
		return "", ErrUnavailable
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	dir := filepath.Join(cache, "kasane", "pdfium", libraryVersion)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("%w: create cache directory: %v", ErrUnavailable, err)
	}
	path := filepath.Join(dir, libraryName)
	if info, err := os.Stat(path); err == nil && info.Size() == int64(len(library)) {
		return path, nil
	}
	tmp, err := os.CreateTemp(dir, "pdfium-*")
	if err != nil {
		return "", fmt.Errorf("%w: create temporary library: %v", ErrUnavailable, err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(library); err != nil {
		cleanup()
		return "", fmt.Errorf("%w: write library: %v", ErrUnavailable, err)
	}
	if err := tmp.Chmod(0o700); err != nil {
		cleanup()
		return "", fmt.Errorf("%w: protect library: %v", ErrUnavailable, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("%w: close library: %v", ErrUnavailable, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(path)
		if err := os.Rename(tmpPath, path); err != nil {
			_ = os.Remove(tmpPath)
			return "", fmt.Errorf("%w: install library: %v", ErrUnavailable, err)
		}
	}
	return path, nil
}
