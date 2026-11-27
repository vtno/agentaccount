package pdf

import (
	"bytes"
	"fmt"
	"strings"

	"agentaccount/document"
	"github.com/go-pdf/fpdf"
)

type pageLayout struct {
	doc           *fpdf.Fpdf
	imageSequence int
}

func (l *pageLayout) image(asset document.AssetImage, x, y, maxWidth, maxHeight float64) bool {
	if len(asset.Data) == 0 {
		return false
	}
	imageType := "PNG"
	if asset.MediaType == "image/jpeg" {
		imageType = "JPG"
	} else if asset.MediaType != "image/png" {
		l.doc.SetError(fmt.Errorf("unsupported PDF asset media type %q", asset.MediaType))
		return false
	}
	options := fpdf.ImageOptions{ImageType: imageType, ReadDpi: true}
	name := fmt.Sprintf("company-asset-%d", l.imageSequence)
	l.imageSequence++
	info := l.doc.RegisterImageOptionsReader(name, options, bytes.NewReader(asset.Data))
	if info == nil {
		if l.doc.Error() == nil {
			l.doc.SetError(fmt.Errorf("register company asset image"))
		}
		return false
	}
	width, height := info.Extent()
	if width <= 0 || height <= 0 {
		l.doc.SetError(fmt.Errorf("company asset has invalid dimensions"))
		return false
	}
	scale := maxWidth / width
	if heightScale := maxHeight / height; heightScale < scale {
		scale = heightScale
	}
	l.doc.ImageOptions(name, x, y, width*scale, height*scale, false, options, 0, "")
	return true
}

func (l *pageLayout) wrap(value string, width float64, style string, size float64) []string {
	l.doc.SetFont("NotoSansThai", style, size)
	paragraphs := strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n")
	var result []string
	for _, paragraph := range paragraphs {
		if paragraph == "" {
			result = append(result, "")
			continue
		}
		line := ""
		for _, r := range paragraph {
			candidate := line + string(r)
			if line != "" && l.doc.GetStringWidth(candidate) > width {
				result = append(result, strings.TrimRight(line, " "))
				line = string(r)
				if r == ' ' {
					line = ""
				}
			} else {
				line = candidate
			}
		}
		result = append(result, line)
	}
	return result
}

func (l *pageLayout) textAt(x, y float64, lines []string, width, height float64) {
	l.alignedTextAt(x, y, lines, width, height, "L")
}

func (l *pageLayout) alignedTextAt(x, y float64, lines []string, width, height float64, align string) {
	d := l.doc
	for _, line := range lines {
		d.SetXY(x, y)
		d.CellFormat(width, height, tr(line), "", 0, align, false, 0, "")
		y += height
	}
}
