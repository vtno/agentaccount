package pdf

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"agentaccount/document"
	"github.com/go-pdf/fpdf"
)

type pageLayout struct {
	doc           *fpdf.Fpdf
	fonts         *fontRegistry
	emittedThai   map[shapedKey]shapedRun
	imageSequence int
}

func newPDFDocument(title, author string, createdAt time.Time) (*fpdf.Fpdf, *pageLayout, error) {
	fonts, err := loadFontRegistry()
	if err != nil {
		return nil, nil, err
	}
	doc := fpdf.NewCustom(&fpdf.InitType{OrientationStr: "P", UnitStr: "mm", SizeStr: "A4", FontDirStr: ""})
	doc.SetMargins(margin, margin, margin)
	doc.SetAutoPageBreak(false, 0)
	doc.SetCompression(true)
	doc.SetCatalogSort(true)
	doc.SetTitle(title, true)
	doc.SetAuthor(author, true)
	if createdAt.IsZero() {
		createdAt = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	doc.SetCreationDate(createdAt.UTC())
	doc.SetModificationDate(createdAt.UTC())
	fonts.registerDocumentFonts(doc)
	doc.AliasNbPages("{nb}")
	return doc, &pageLayout{
		doc:         doc,
		fonts:       fonts,
		emittedThai: make(map[shapedKey]shapedRun),
	}, nil
}

func (l *pageLayout) outputPDF() ([]byte, error) {
	if err := l.doc.Error(); err != nil {
		return nil, err
	}
	var output bytes.Buffer
	if err := l.doc.Output(&output); err != nil {
		return nil, err
	}
	if err := l.doc.Error(); err != nil {
		return nil, err
	}
	return finalizeShapedPDF(output.Bytes(), l.fonts, l.emittedThai)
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
			if line != "" && l.fonts.stringWidth(candidate, style, size) > width {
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

func (l *pageLayout) cell(width, height float64, text, style string, size float64, border string, ln int, align string, fill bool) {
	l.drawCell(l.doc.GetX(), l.doc.GetY(), width, height, text, style, size, border, ln, align, fill)
}

func (l *pageLayout) prepareRunText(family, style, text string) string {
	if family != fontNotoSansThai {
		return text
	}
	shaped := l.fonts.thaiShaper(style).shape(text)
	if shaped.needsPDFRewrite {
		l.emittedThai[shapedKey{bold: style == "B", rawRunes: shaped.rawRunes}] = shaped
	}
	return shaped.rawRunes
}

func (l *pageLayout) drawCell(x, y, width, height float64, text, style string, size float64, border string, ln int, align string, fill bool) {
	d := l.doc
	if text == "" {
		if border != "" || fill {
			d.SetXY(x, y)
			d.CellFormat(width, height, "", border, ln, align, fill, 0, "")
		} else {
			l.advanceCursor(x, y, width, height, ln)
		}
		return
	}
	if border != "" || fill {
		d.SetXY(x, y)
		d.CellFormat(width, height, "", border, 0, align, fill, 0, "")
	}
	runs := l.fonts.splitRuns(text, style)
	if len(runs) == 1 {
		prepared := l.prepareRunText(runs[0].family, style, runs[0].text)
		d.SetFont(runs[0].family, style, size)
		d.SetXY(x, y)
		d.CellFormat(width, height, prepared, "", ln, align, false, 0, "")
		return
	}

	var totalWidth float64
	for _, run := range runs {
		totalWidth += l.fonts.runWidth(run, style, size)
	}
	cellMargin := d.GetCellMargin()
	curX := x + cellMargin
	switch {
	case strings.Contains(align, "R"):
		curX = x + width - cellMargin - totalWidth
	case strings.Contains(align, "C"):
		curX = x + (width-totalWidth)/2
	}
	d.SetCellMargin(0)
	for _, run := range runs {
		runWidth := l.fonts.runWidth(run, style, size)
		prepared := l.prepareRunText(run.family, style, run.text)
		d.SetFont(run.family, style, size)
		d.SetXY(curX, y)
		d.CellFormat(runWidth, height, prepared, "", 0, "L", false, 0, "")
		curX += runWidth
	}
	d.SetCellMargin(cellMargin)
	l.advanceCursor(x, y, width, height, ln)
}

func (l *pageLayout) advanceCursor(x, y, width, height float64, ln int) {
	if ln > 0 {
		if ln == 1 {
			l.doc.SetXY(margin, y+height)
			return
		}
		l.doc.SetXY(x, y+height)
		return
	}
	l.doc.SetXY(x+width, y)
}

func (l *pageLayout) textAt(x, y float64, lines []string, width, height float64, style string, size float64) {
	l.alignedTextAt(x, y, lines, width, height, style, size, "L")
}

func (l *pageLayout) alignedTextAt(x, y float64, lines []string, width, height float64, style string, size float64, align string) {
	for _, line := range lines {
		l.drawCell(x, y, width, height, line, style, size, "", 0, align, false)
		y += height
	}
}
