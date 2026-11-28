package demoseed

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
)

// SyntheticLogoPNG returns a deterministic PNG company logo for synthetic demo output.
func SyntheticLogoPNG() []byte {
	const width, height = 240, 80
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	charcoal := color.RGBA{R: 25, G: 27, B: 24, A: 255}
	lime := color.RGBA{R: 183, G: 245, B: 0, A: 255}
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	softGray := color.RGBA{R: 223, G: 227, B: 218, A: 255}

	fillRect(img, 0, 0, width, height, charcoal)
	fillRect(img, 14, 14, 24, 66, lime)
	// Geometric "K" monogram next to the accent bar.
	fillRect(img, 36, 18, 44, 62, white)
	for i := range 22 {
		fillRect(img, 44+i, 38-i, 50+i, 42-i, lime)
		fillRect(img, 44+i, 38+i, 50+i, 42+i, white)
	}
	// Decorative rule blocks representing wordmark text.
	fillRect(img, 84, 24, 214, 34, white)
	fillRect(img, 84, 44, 168, 52, softGray)
	return encodePNG(img)
}

// SyntheticSignaturePNG returns a deterministic PNG handwritten-style signature image.
func SyntheticSignaturePNG() []byte {
	const width, height = 220, 70
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	ink := color.RGBA{R: 24, G: 26, B: 23, A: 255}
	muted := color.RGBA{R: 150, G: 156, B: 146, A: 255}

	fillRect(img, 0, 0, width, height, white)
	fillRect(img, 14, 56, 206, 58, muted)
	for x := 24; x < 194; x++ {
		offset := ((x * 7) % 19) - 9
		if offset < 0 {
			offset = -offset
		}
		y := 36 - offset + (x/18)%5
		fillRect(img, x, y, x+2, y+2, ink)
	}
	return encodePNG(img)
}

// SyntheticStampPNG returns a deterministic PNG circular corporate seal image.
func SyntheticStampPNG() []byte {
	const size = 120
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	teal := color.RGBA{R: 38, G: 117, B: 72, A: 255}

	fillRect(img, 0, 0, size, size, white)
	cx, cy := size/2, size/2
	for y := range size {
		for x := range size {
			dx, dy := x-cx, y-cy
			distSq := dx*dx + dy*dy
			if (distSq >= 48*48 && distSq <= 54*54) || (distSq >= 32*32 && distSq <= 35*35) {
				img.SetRGBA(x, y, teal)
			}
		}
	}
	fillRect(img, 30, 56, 90, 64, teal)
	return encodePNG(img)
}

// SyntheticReceiptPNG returns a deterministic synthetic payment-slip or supplier-receipt PNG.
func SyntheticReceiptPNG(variant int) []byte {
	const width, height = 320, 200
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	paper := color.RGBA{R: 247, G: 248, B: 245, A: 255}
	border := color.RGBA{R: 223, G: 227, B: 218, A: 255}
	charcoal := color.RGBA{R: 25, G: 27, B: 24, A: 255}
	lime := color.RGBA{R: 183, G: 245, B: 0, A: 255}
	inkMuted := color.RGBA{R: 98, G: 103, B: 95, A: 255}

	fillRect(img, 0, 0, width, height, paper)
	fillRect(img, 0, 0, width, 4, border)
	fillRect(img, 0, height-4, width, height, border)
	fillRect(img, 18, 18, 302, 46, charcoal)
	fillRect(img, 24, 26, 70+((variant*13)%60), 38, lime)
	for row := range 5 {
		y := 64 + row*22
		lineLen := 140 + ((variant*29 + row*37) % 130)
		fillRect(img, 22, y, 22+lineLen, y+8, inkMuted)
	}
	return encodePNG(img)
}

// SyntheticSupplierBillPDF returns a valid single-page passive PDF with synthetic text.
func SyntheticSupplierBillPDF(title, subtitle string) []byte {
	safeText := func(value string) string {
		replacer := strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)")
		return replacer.Replace(value)
	}
	stream := fmt.Sprintf("BT\n/F1 14 Tf\n54 760 Td\n(%s) Tj\n0 -24 Td\n/F1 10 Tf\n(%s) Tj\nET\n",
		safeText(title), safeText(subtitle))

	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream),
	}

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, body := range objects {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return buf.Bytes()
}

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	bounds := img.Bounds()
	if x0 < bounds.Min.X {
		x0 = bounds.Min.X
	}
	if y0 < bounds.Min.Y {
		y0 = bounds.Min.Y
	}
	if x1 > bounds.Max.X {
		x1 = bounds.Max.X
	}
	if y1 > bounds.Max.Y {
		y1 = bounds.Max.Y
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func encodePNG(img image.Image) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(fmt.Sprintf("encode synthetic PNG: %v", err))
	}
	return buf.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
