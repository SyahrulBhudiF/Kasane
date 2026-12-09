package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/pdfium"
)

// thumbnailFor returns a cached grid thumbnail and starts loading one when
// needed. It is called from the view, so it must never do disk I/O itself.
func (a *app) thumbnailFor(path, ext string, modTime time.Time) *ui.Bitmap {
	key := path + "|" + modTime.UTC().Format(time.RFC3339Nano)
	if bitmap, ok := a.thumbs[key]; ok {
		return bitmap
	}
	isPDF := strings.EqualFold(filepath.Ext(path), ".pdf")
	if a.thumbBusy[key] || a.thumbTried[key] || (!imageFile(filepath.Base(path)) && !isPDF) {
		return nil
	}
	a.thumbBusy[key] = true
	go func() {
		data, err := os.ReadFile(path)
		var bitmap *ui.Bitmap
		if err == nil {
			switch {
			case isPDF && len(data) <= maxPreviewPDF:
				if rendered, renderErr := pdfium.RenderFirstPage(data, 320); renderErr == nil {
					bitmap = ui.NewBitmap(rendered)
				} else {
					err = renderErr
				}
			case len(data) <= maxPreviewImage:
				bitmap, err = ui.DecodeBitmapScaled(data, 320)
			}
		}
		a.publish(func() {
			delete(a.thumbBusy, key)
			if err != nil || bitmap == nil {
				a.thumbTried[key] = true
				return
			}
			if len(a.thumbs) > 240 {
				a.thumbs = make(map[string]*ui.Bitmap)
			}
			a.thumbs[key] = bitmap
		})
	}()
	return nil
}
