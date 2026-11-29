package pdf

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/go-pdf/fpdf"
)

const (
	fontNotoSans     = "NotoSans"
	fontNotoSansThai = "NotoSansThai"
)

//go:embed assets/NotoSans-Regular.ttf
var latinRegularFont []byte

//go:embed assets/NotoSans-Bold.ttf
var latinBoldFont []byte

//go:embed assets/NotoSansThai-Regular.ttf
var regularFont []byte

//go:embed assets/NotoSansThai-Bold.ttf
var boldFont []byte

type fontRun struct {
	family string
	text   string
}

type parsedFont struct {
	widths       map[rune]int
	missingWidth int
}

type fontRegistry struct {
	latinRegular   parsedFont
	latinBold      parsedFont
	thaiRegular    parsedFont
	thaiBold       parsedFont
	thaiRegShaper  *thaiShaper
	thaiBoldShaper *thaiShaper
}

var (
	fontsOnce sync.Once
	fontsData fontRegistry
	fontsErr  error
)

func loadFontRegistry() (*fontRegistry, error) {
	fontsOnce.Do(func() {
		var err error
		if fontsData.latinRegular, err = parseTTFMetrics(latinRegularFont); err != nil {
			fontsErr = fmt.Errorf("parse NotoSans regular font: %w", err)
			return
		}
		if fontsData.latinBold, err = parseTTFMetrics(latinBoldFont); err != nil {
			fontsErr = fmt.Errorf("parse NotoSans bold font: %w", err)
			return
		}
		if fontsData.thaiRegular, err = parseTTFMetrics(regularFont); err != nil {
			fontsErr = fmt.Errorf("parse NotoSansThai regular font: %w", err)
			return
		}
		if fontsData.thaiBold, err = parseTTFMetrics(boldFont); err != nil {
			fontsErr = fmt.Errorf("parse NotoSansThai bold font: %w", err)
			return
		}
		if fontsData.thaiRegShaper, err = newThaiShaper(regularFont); err != nil {
			fontsErr = fmt.Errorf("initialize Thai regular shaper: %w", err)
			return
		}
		if fontsData.thaiBoldShaper, err = newThaiShaper(boldFont); err != nil {
			fontsErr = fmt.Errorf("initialize Thai bold shaper: %w", err)
			return
		}
	})
	if fontsErr != nil {
		return nil, fontsErr
	}
	return &fontsData, nil
}

func (r *fontRegistry) registerDocumentFonts(doc *fpdf.Fpdf) {
	doc.AddUTF8FontFromBytes(fontNotoSans, "", bytes.Clone(latinRegularFont))
	doc.AddUTF8FontFromBytes(fontNotoSans, "B", bytes.Clone(latinBoldFont))
	doc.AddUTF8FontFromBytes(fontNotoSansThai, "", bytes.Clone(r.thaiRegShaper.extendedTTF))
	doc.AddUTF8FontFromBytes(fontNotoSansThai, "B", bytes.Clone(r.thaiBoldShaper.extendedTTF))
}

func (r *fontRegistry) thaiShaper(style string) *thaiShaper {
	if style == "B" {
		return r.thaiBoldShaper
	}
	return r.thaiRegShaper
}

func (r *fontRegistry) metrics(family, style string) *parsedFont {
	bold := style == "B"
	if family == fontNotoSansThai {
		if bold {
			return &r.thaiBold
		}
		return &r.thaiRegular
	}
	if bold {
		return &r.latinBold
	}
	return &r.latinRegular
}

func (r *fontRegistry) splitRuns(text, style string) []fontRun {
	if text == "" {
		return nil
	}
	latin := r.metrics(fontNotoSans, style)
	thai := r.metrics(fontNotoSansThai, style)

	defaultShared := fontNotoSans
	for _, ch := range text {
		hasLatin := latin.hasGlyph(ch)
		hasThai := thai.hasGlyph(ch)
		if hasThai && !hasLatin {
			defaultShared = fontNotoSansThai
			break
		}
		if hasLatin && !hasThai {
			defaultShared = fontNotoSans
			break
		}
	}

	var runs []fontRun
	currentFamily := ""
	runStart := 0
	for idx, ch := range text {
		hasLatin := latin.hasGlyph(ch)
		hasThai := thai.hasGlyph(ch)
		var family string
		switch {
		case hasThai && !hasLatin:
			family = fontNotoSansThai
		case hasLatin && !hasThai:
			family = fontNotoSans
		case hasLatin && hasThai:
			if currentFamily != "" {
				family = currentFamily
			} else {
				family = defaultShared
			}
		default:
			family = fontNotoSans
		}
		if currentFamily == "" {
			currentFamily = family
			continue
		}
		if family != currentFamily {
			runs = append(runs, fontRun{family: currentFamily, text: text[runStart:idx]})
			currentFamily = family
			runStart = idx
		}
	}
	if currentFamily != "" {
		runs = append(runs, fontRun{family: currentFamily, text: text[runStart:]})
	}
	return runs
}

func (r *fontRegistry) runWidth(run fontRun, style string, size float64) float64 {
	if run.family == fontNotoSansThai {
		shaped := r.thaiShaper(style).shape(run.text)
		fontSizeMM := size / (72.0 / 25.4)
		return float64(shaped.totalAdvance) * fontSizeMM / 1000.0
	}
	return r.metrics(run.family, style).stringWidth(run.text, size)
}

func (r *fontRegistry) stringWidth(text, style string, size float64) float64 {
	var total float64
	for _, run := range r.splitRuns(text, style) {
		total += r.runWidth(run, style, size)
	}
	return total
}

func (f *parsedFont) hasGlyph(r rune) bool {
	_, ok := f.widths[r]
	return ok
}

func (f *parsedFont) stringWidth(s string, size float64) float64 {
	var total int
	for _, ch := range s {
		if w, ok := f.widths[ch]; ok {
			total += w
		} else if f.missingWidth != 0 {
			total += f.missingWidth
		} else {
			total += 500
		}
	}
	fontSizeMM := size / (72.0 / 25.4)
	return float64(total) * fontSizeMM / 1000.0
}

type ttfTable struct {
	offset int
	length int
}

func parseTTFTables(data []byte) (map[string]ttfTable, error) {
	if len(data) < 12 {
		return nil, errors.New("font too short")
	}
	sfnt := binary.BigEndian.Uint32(data[0:4])
	if sfnt != 0x00010000 && sfnt != 0x74727565 {
		return nil, fmt.Errorf("unsupported font signature 0x%08x", sfnt)
	}
	numTables := int(binary.BigEndian.Uint16(data[4:6]))
	if len(data) < 12+numTables*16 {
		return nil, errors.New("truncated font table directory")
	}
	tables := make(map[string]ttfTable, numTables)
	for i := 0; i < numTables; i++ {
		off := 12 + i*16
		tag := string(data[off : off+4])
		tblOff := int(binary.BigEndian.Uint32(data[off+8 : off+12]))
		tblLen := int(binary.BigEndian.Uint32(data[off+12 : off+16]))
		if tblOff < 0 || tblLen < 0 || tblOff+tblLen > len(data) {
			return nil, fmt.Errorf("invalid table %q bounds", tag)
		}
		tables[tag] = ttfTable{offset: tblOff, length: tblLen}
	}
	return tables, nil
}

func parseCMAPFormat4(cmapData []byte) (map[rune]uint16, error) {
	if len(cmapData) < 4 {
		return nil, errors.New("truncated cmap table")
	}
	subCount := int(binary.BigEndian.Uint16(cmapData[2:4]))
	if len(cmapData) < 4+subCount*8 {
		return nil, errors.New("truncated cmap encoding records")
	}
	subOffset := -1
	for i := 0; i < subCount; i++ {
		rec := 4 + i*8
		platformID := binary.BigEndian.Uint16(cmapData[rec : rec+2])
		encodingID := binary.BigEndian.Uint16(cmapData[rec+2 : rec+4])
		offset := int(binary.BigEndian.Uint32(cmapData[rec+4 : rec+8]))
		if offset < 0 || offset+2 > len(cmapData) {
			continue
		}
		if (platformID == 3 && encodingID == 1) || platformID == 0 {
			if binary.BigEndian.Uint16(cmapData[offset:offset+2]) == 4 {
				subOffset = offset
				break
			}
		}
	}
	if subOffset < 0 {
		return nil, errors.New("missing Unicode format 4 cmap subtable")
	}
	if subOffset+14 > len(cmapData) {
		return nil, errors.New("truncated format 4 cmap header")
	}
	subLen := int(binary.BigEndian.Uint16(cmapData[subOffset+2 : subOffset+4]))
	if subOffset+subLen > len(cmapData) || subLen < 16 {
		return nil, errors.New("invalid format 4 cmap length")
	}
	sub := cmapData[subOffset : subOffset+subLen]
	segCountX2 := int(binary.BigEndian.Uint16(sub[6:8]))
	if segCountX2 == 0 || segCountX2%2 != 0 {
		return nil, errors.New("invalid format 4 segment count")
	}
	segCount := segCountX2 / 2
	if len(sub) < 16+segCount*8 {
		return nil, errors.New("truncated format 4 segment arrays")
	}
	endOff := 14
	startOff := 16 + 2*segCount
	deltaOff := 16 + 4*segCount
	rangeOff := 16 + 6*segCount

	mapping := make(map[rune]uint16)
	for i := 0; i < segCount; i++ {
		endCode := int(binary.BigEndian.Uint16(sub[endOff+2*i : endOff+2*i+2]))
		startCode := int(binary.BigEndian.Uint16(sub[startOff+2*i : startOff+2*i+2]))
		idDelta := int(int16(binary.BigEndian.Uint16(sub[deltaOff+2*i : deltaOff+2*i+2])))
		idRangeOffset := int(binary.BigEndian.Uint16(sub[rangeOff+2*i : rangeOff+2*i+2]))
		if startCode == 0xFFFF && endCode == 0xFFFF {
			continue
		}
		for cp := startCode; cp <= endCode; cp++ {
			var gid int
			if idRangeOffset == 0 {
				gid = (cp + idDelta) & 0xFFFF
			} else {
				glyphPos := rangeOff + 2*i + idRangeOffset + 2*(cp-startCode)
				if glyphPos >= 0 && glyphPos+2 <= len(sub) {
					raw := int(binary.BigEndian.Uint16(sub[glyphPos : glyphPos+2]))
					if raw != 0 {
						gid = (raw + idDelta) & 0xFFFF
					}
				}
			}
			if gid != 0 && cp != 0 && cp != 0xFFFF {
				mapping[rune(cp)] = uint16(gid)
			}
		}
	}
	return mapping, nil
}

func parseTTFMetrics(data []byte) (parsedFont, error) {
	tables, err := parseTTFTables(data)
	if err != nil {
		return parsedFont{}, err
	}
	for _, required := range []string{"head", "hhea", "maxp", "cmap", "hmtx"} {
		if _, ok := tables[required]; !ok {
			return parsedFont{}, fmt.Errorf("missing required table %q", required)
		}
	}

	head := tables["head"]
	if head.length < 20 {
		return parsedFont{}, errors.New("truncated head table")
	}
	unitsPerEm := int(binary.BigEndian.Uint16(data[head.offset+18 : head.offset+20]))
	if unitsPerEm == 0 {
		return parsedFont{}, errors.New("invalid unitsPerEm 0")
	}

	hhea := tables["hhea"]
	if hhea.length < 36 {
		return parsedFont{}, errors.New("truncated hhea table")
	}
	numberOfHMetrics := int(binary.BigEndian.Uint16(data[hhea.offset+34 : hhea.offset+36]))
	if numberOfHMetrics == 0 {
		return parsedFont{}, errors.New("invalid numberOfHMetrics 0")
	}

	maxp := tables["maxp"]
	if maxp.length < 6 {
		return parsedFont{}, errors.New("truncated maxp table")
	}
	numGlyphs := int(binary.BigEndian.Uint16(data[maxp.offset+4 : maxp.offset+6]))

	hmtx := tables["hmtx"]
	if hmtx.length < numberOfHMetrics*4 {
		return parsedFont{}, errors.New("truncated hmtx table")
	}
	scale := 1000.0 / float64(unitsPerEm)
	advanceForGlyph := func(gid int) int {
		if gid < 0 || gid >= numGlyphs {
			return 0
		}
		var raw int
		if gid < numberOfHMetrics {
			raw = int(binary.BigEndian.Uint16(data[hmtx.offset+gid*4 : hmtx.offset+gid*4+2]))
		} else {
			raw = int(binary.BigEndian.Uint16(data[hmtx.offset+(numberOfHMetrics-1)*4 : hmtx.offset+(numberOfHMetrics-1)*4+2]))
		}
		return int(math.Round(scale * float64(raw)))
	}

	cmapTbl := tables["cmap"]
	mapping, err := parseCMAPFormat4(data[cmapTbl.offset : cmapTbl.offset+cmapTbl.length])
	if err != nil {
		return parsedFont{}, err
	}
	widths := make(map[rune]int, len(mapping))
	for cp, gid := range mapping {
		widths[cp] = advanceForGlyph(int(gid))
	}

	return parsedFont{
		widths:       widths,
		missingWidth: advanceForGlyph(0),
	}, nil
}
