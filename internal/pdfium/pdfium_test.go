package pdfium

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

func TestRenderFirstPage(t *testing.T) {
	img, err := RenderFirstPage(minimalPDF(), 200)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			t.Skipf("PDFium unavailable on this build: %v", err)
		}
		t.Fatal(err)
	}
	bounds := img.Bounds()
	if bounds.Dx() < 100 || bounds.Dy() < 100 {
		t.Fatalf("rendered page = %v, want a usable image", bounds)
	}
	r, g, b, _ := img.At(bounds.Dx()/2, bounds.Dy()/2).RGBA()
	if r > 0x8000 || b < 0x8000 || g > 0x8000 {
		t.Fatalf("center pixel = (%d, %d, %d), want the blue rectangle", r, g, b)
	}
}

// minimalPDF is a one-page PDF with a blue rectangle. The xref offsets are
// computed rather than hand-written so the fixture stays valid.
func minimalPDF() []byte {
	content := []byte("0 0 1 rg\n20 20 160 160 re f\n")
	objects := [][]byte{
		[]byte("<< /Type /Catalog /Pages 2 0 R >>"),
		[]byte("<< /Type /Pages /Kids [3 0 R] /Count 1 >>"),
		[]byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R >>"),
		[]byte(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content)),
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, object := range objects {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", i+1)
		out.Write(object)
		out.WriteString("\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n", len(objects)+1)
	out.WriteString("0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return out.Bytes()
}
