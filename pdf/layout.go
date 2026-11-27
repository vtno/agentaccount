package pdf

import (
	"strings"

	"github.com/go-pdf/fpdf"
)

type pageLayout struct {
	doc *fpdf.Fpdf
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
