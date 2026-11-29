package pdf

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

type shapedKey struct {
	bold     bool
	rawRunes string
}

type pdfObject struct {
	id   int
	body []byte
}

func finalizeShapedPDF(rawPDF []byte, fonts *fontRegistry, emitted map[shapedKey]shapedRun) ([]byte, error) {
	objs, trailerDict, err := parseFPDFObjects(rawPDF)
	if err != nil {
		return nil, err
	}

	byID := make(map[int]*pdfObject, len(objs))
	for i := range objs {
		byID[objs[i].id] = &objs[i]
	}

	fontResources := findPDFFontResources(objs)
	fontRoles := make(map[string]bool)
	toUnicodeTargets := make(map[int]*thaiShaper)
	contentTargets := make(map[int]bool)

	for _, obj := range objs {
		s := string(obj.body)
		if strings.Contains(s, "/Subtype /Type0") {
			var shaper *thaiShaper
			isBold := false
			switch {
			case strings.Contains(s, "/BaseFont /utf8notosansthaiB"):
				shaper = fonts.thaiBoldShaper
				isBold = true
			case strings.Contains(s, "/BaseFont /utf8notosansthai\n") || strings.Contains(s, "/BaseFont /utf8notosansthai "):
				shaper = fonts.thaiRegShaper
				isBold = false
			}
			if shaper != nil {
				if tuID, ok := parseRefField(s, "/ToUnicode "); ok {
					toUnicodeTargets[tuID] = shaper
				}
				for fname, refID := range fontResources {
					if refID == obj.id {
						fontRoles[fname] = isBold
					}
				}
			}
		}
		if strings.Contains(s, "/Type /Page\n") || strings.Contains(s, "/Type /Page ") || strings.Contains(s, "/Type /Page/") {
			if cid, ok := parseRefField(s, "/Contents "); ok {
				contentTargets[cid] = true
			}
		}
	}

	if len(toUnicodeTargets) == 0 && len(emitted) == 0 {
		return rawPDF, nil
	}

	for objID, shaper := range toUnicodeTargets {
		obj, ok := byID[objID]
		if !ok {
			continue
		}
		cmap := buildThaiToUnicodeCMap(shaper.puaToUnicode)
		obj.body = []byte(fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(cmap), cmap))
	}

	if len(emitted) > 0 && len(fontRoles) > 0 {
		byLiteral := map[bool]map[string]shapedRun{
			false: make(map[string]shapedRun),
			true:  make(map[string]shapedRun),
		}
		for key, run := range emitted {
			lit := "(" + escapePDFLiteral(encodeUTF16BE(key.rawRunes, false)) + ")Tj"
			byLiteral[key.bold][lit] = run
		}
		for cid := range contentTargets {
			obj, ok := byID[cid]
			if !ok {
				continue
			}
			if err := rewritePageStreamObject(obj, fontRoles, byLiteral); err != nil {
				return nil, err
			}
		}
	}

	return serializePDF(objs, trailerDict), nil
}

func parseFPDFObjects(data []byte) ([]pdfObject, []byte, error) {
	nl := bytes.IndexByte(data, '\n')
	if nl < 0 || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, nil, errors.New("invalid PDF header")
	}
	pos := nl + 1
	var objs []pdfObject
	for pos < len(data) {
		if bytes.HasPrefix(data[pos:], []byte("xref\n")) {
			break
		}
		lineEnd := bytes.IndexByte(data[pos:], '\n')
		if lineEnd < 0 {
			return nil, nil, errors.New("unexpected EOF parsing PDF object header")
		}
		hdr := string(data[pos : pos+lineEnd])
		var id, gen int
		var marker string
		if n, err := fmt.Sscanf(hdr, "%d %d %s", &id, &gen, &marker); err != nil || n != 3 || marker != "obj" {
			return nil, nil, fmt.Errorf("unexpected PDF object header %q", hdr)
		}
		bodyStart := pos + lineEnd + 1

		streamRel := bytes.Index(data[bodyStart:], []byte("\nstream\n"))
		endObjRel := bytes.Index(data[bodyStart:], []byte("\nendobj\n"))
		if endObjRel < 0 {
			return nil, nil, fmt.Errorf("missing endobj for object %d", id)
		}
		if streamRel >= 0 && streamRel < endObjRel {
			dictHeader := string(data[bodyStart : bodyStart+streamRel])
			streamLen, ok := parseStreamLength(dictHeader)
			if !ok {
				return nil, nil, fmt.Errorf("missing /Length on stream object %d", id)
			}
			payloadStart := bodyStart + streamRel + len("\nstream\n")
			payloadEnd := payloadStart + streamLen
			if payloadEnd > len(data) {
				return nil, nil, fmt.Errorf("truncated stream object %d", id)
			}
			endStreamRel := bytes.Index(data[payloadEnd:], []byte("\nendstream\nendobj\n"))
			if endStreamRel < 0 {
				return nil, nil, fmt.Errorf("missing endstream/endobj for object %d", id)
			}
			bodyEnd := payloadEnd + endStreamRel + len("\nendstream")
			objs = append(objs, pdfObject{id: id, body: append([]byte(nil), data[bodyStart:bodyEnd]...)})
			pos = payloadEnd + endStreamRel + len("\nendstream\nendobj\n")
			continue
		}

		bodyEnd := bodyStart + endObjRel
		objs = append(objs, pdfObject{id: id, body: append([]byte(nil), data[bodyStart:bodyEnd]...)})
		pos = bodyEnd + len("\nendobj\n")
	}

	trailerIdx := bytes.Index(data[pos:], []byte("trailer\n"))
	if trailerIdx < 0 {
		return nil, nil, errors.New("missing PDF trailer")
	}
	tStart := pos + trailerIdx + len("trailer\n")
	startXrefIdx := bytes.Index(data[tStart:], []byte("\nstartxref\n"))
	if startXrefIdx < 0 {
		return nil, nil, errors.New("missing PDF startxref")
	}
	trailerDict := append([]byte(nil), data[tStart:tStart+startXrefIdx]...)
	return objs, trailerDict, nil
}

func serializePDF(objs []pdfObject, trailerDict []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.3\n")
	maxID := 0
	offsets := make(map[int]int, len(objs))
	for _, obj := range objs {
		if obj.id > maxID {
			maxID = obj.id
		}
		offsets[obj.id] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n", obj.id)
		buf.Write(obj.body)
		buf.WriteString("\nendobj\n")
	}
	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", maxID+1)
	for id := 1; id <= maxID; id++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[id])
	}
	buf.WriteString("trailer\n")
	buf.Write(trailerDict)
	fmt.Fprintf(&buf, "\nstartxref\n%d\n%%%%EOF\n", xrefOffset)
	return buf.Bytes()
}

func parseStreamLength(dict string) (int, bool) {
	idx := strings.LastIndex(dict, "/Length ")
	if idx < 0 {
		return 0, false
	}
	rest := strings.TrimSpace(dict[idx+len("/Length "):])
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	v, err := strconv.Atoi(rest[:end])
	return v, err == nil
}

func parseRefField(dict, key string) (int, bool) {
	idx := strings.Index(dict, key)
	if idx < 0 {
		return 0, false
	}
	rest := dict[idx+len(key):]
	var id, gen int
	var r string
	if n, err := fmt.Sscanf(rest, "%d %d %s", &id, &gen, &r); err == nil && n == 3 && strings.HasPrefix(r, "R") {
		return id, true
	}
	return 0, false
}

func findPDFFontResources(objs []pdfObject) map[string]int {
	res := make(map[string]int)
	for _, obj := range objs {
		s := string(obj.body)
		idx := strings.Index(s, "/Font <<")
		if idx < 0 {
			continue
		}
		sub := s[idx+len("/Font <<"):]
		end := strings.Index(sub, ">>")
		if end >= 0 {
			sub = sub[:end]
		}
		fields := strings.Fields(sub)
		for i := 0; i+3 < len(fields); i++ {
			if strings.HasPrefix(fields[i], "/F") && fields[i+3] == "R" {
				if id, err := strconv.Atoi(fields[i+1]); err == nil {
					res[fields[i]] = id
				}
			}
		}
	}
	return res
}

func buildThaiToUnicodeCMap(puaToUnicode map[rune]string) string {
	var b strings.Builder
	b.WriteString("/CIDInit /ProcSet findresource begin\n")
	b.WriteString("12 dict begin\n")
	b.WriteString("begincmap\n")
	b.WriteString("/CIDSystemInfo\n<</Registry (Adobe)\n/Ordering (UCS)\n/Supplement 0\n>> def\n")
	b.WriteString("/CMapName /Adobe-Identity-UCS def\n")
	b.WriteString("/CMapType 2 def\n")
	b.WriteString("1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	b.WriteString("2 beginbfrange\n<0000> <DFFF> <0000>\n<E100> <FFFF> <E100>\nendbfrange\n")

	if len(puaToUnicode) > 0 {
		keys := make([]int, 0, len(puaToUnicode))
		for r := range puaToUnicode {
			keys = append(keys, int(r))
		}
		sort.Ints(keys)
		for start := 0; start < len(keys); start += 100 {
			end := min(start+100, len(keys))
			fmt.Fprintf(&b, "%d beginbfchar\n", end-start)
			for _, k := range keys[start:end] {
				fmt.Fprintf(&b, "<%04X> <%s>\n", k, encodeUTF16BEHex(puaToUnicode[rune(k)], false))
			}
			b.WriteString("endbfchar\n")
		}
	}
	b.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend")
	return b.String()
}

func rewritePageStreamObject(obj *pdfObject, fontRoles map[string]bool, byLiteral map[bool]map[string]shapedRun) error {
	streamMarker := bytes.Index(obj.body, []byte("\nstream\n"))
	endStreamMarker := bytes.LastIndex(obj.body, []byte("\nendstream"))
	if streamMarker < 0 || endStreamMarker < streamMarker {
		return nil
	}
	dict := string(obj.body[:streamMarker])
	compressed := strings.Contains(dict, "/FlateDecode")
	payload := obj.body[streamMarker+len("\nstream\n") : endStreamMarker]

	rawStream := payload
	if compressed {
		zr, err := zlib.NewReader(bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("decompress PDF page stream: %w", err)
		}
		rawStream, err = io.ReadAll(zr)
		_ = zr.Close()
		if err != nil {
			return fmt.Errorf("read PDF page stream: %w", err)
		}
	}

	rewritten, changed := rewritePageContentBytes(rawStream, fontRoles, byLiteral)
	if !changed {
		return nil
	}

	outPayload := rewritten
	if compressed {
		var zbuf bytes.Buffer
		zw := zlib.NewWriter(&zbuf)
		if _, err := zw.Write(rewritten); err != nil {
			return err
		}
		if err := zw.Close(); err != nil {
			return err
		}
		outPayload = zbuf.Bytes()
		obj.body = []byte(fmt.Sprintf("<</Filter /FlateDecode /Length %d>>\nstream\n%s\nendstream", len(outPayload), outPayload))
	} else {
		obj.body = []byte(fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(outPayload), outPayload))
	}
	return nil
}

func rewritePageContentBytes(stream []byte, fontRoles map[string]bool, byLiteral map[bool]map[string]shapedRun) ([]byte, bool) {
	var out bytes.Buffer
	out.Grow(len(stream))
	activeFont := ""
	activeSizePt := 0.0
	changed := false
	lastCopied := 0

	i := 0
	for i < len(stream) {
		switch stream[i] {
		case '(':
			litStart := i
			i++
			for i < len(stream) {
				if stream[i] == '\\' && i+1 < len(stream) {
					i += 2
					continue
				}
				if stream[i] == ')' {
					i++
					break
				}
				i++
			}
			// Check for immediate Tj operator
			j := i
			for j < len(stream) && (stream[j] == ' ' || stream[j] == '\t') {
				j++
			}
			if j+2 <= len(stream) && stream[j] == 'T' && stream[j+1] == 'j' && (j+2 == len(stream) || isPDFDelimOrSpace(stream[j+2])) {
				if bold, isThai := fontRoles[activeFont]; isThai && activeSizePt > 0 {
					litKey := string(stream[litStart:i]) + "Tj"
					if run, ok := byLiteral[bold][litKey]; ok {
						out.Write(stream[lastCopied:litStart])
						out.WriteString(formatShapedPDFOps(run, activeSizePt))
						i = j + 2
						lastCopied = i
						changed = true
						continue
					}
				}
			}
		case '/':
			// Check for "/F<digits> <size> Tf"
			fStart := i
			k := i + 1
			for k < len(stream) && !isPDFDelimOrSpace(stream[k]) {
				k++
			}
			tok := string(stream[fStart:k])
			if strings.HasPrefix(tok, "/F") {
				sStart := k
				for sStart < len(stream) && stream[sStart] == ' ' {
					sStart++
				}
				sEnd := sStart
				for sEnd < len(stream) && ((stream[sEnd] >= '0' && stream[sEnd] <= '9') || stream[sEnd] == '.') {
					sEnd++
				}
				tStart := sEnd
				for tStart < len(stream) && stream[tStart] == ' ' {
					tStart++
				}
				if sEnd > sStart && tStart+2 <= len(stream) && stream[tStart] == 'T' && stream[tStart+1] == 'f' && (tStart+2 == len(stream) || isPDFDelimOrSpace(stream[tStart+2])) {
					if sz, err := strconv.ParseFloat(string(stream[sStart:sEnd]), 64); err == nil {
						activeFont = tok
						activeSizePt = sz
						i = tStart + 2
						continue
					}
				}
			}
			i = k
		default:
			i++
		}
	}
	if !changed {
		return stream, false
	}
	out.Write(stream[lastCopied:])
	return out.Bytes(), true
}

func isPDFDelimOrSpace(b byte) bool {
	return b == ' ' || b == '\n' || b == '\r' || b == '\t' || b == '/' || b == '<' || b == '>' || b == '[' || b == ']' || b == '(' || b == ')'
}

func formatShapedPDFOps(run shapedRun, sizePt float64) string {
	var out strings.Builder
	var tjTokens []string

	flushTJ := func() {
		if len(tjTokens) == 0 {
			return
		}
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteByte('[')
		out.WriteString(strings.Join(tjTokens, " "))
		out.WriteString("] TJ")
		tjTokens = tjTokens[:0]
	}

	curRise := 0
	setRise := func(rise int) {
		if rise == curRise {
			return
		}
		flushTJ()
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		if rise == 0 {
			out.WriteString("0 Ts")
		} else {
			fmt.Fprintf(&out, "%.3f Ts", float64(rise)*sizePt/1000.0)
		}
		curRise = rise
	}

	penX := 0
	cursorX := 0

	for _, cl := range run.clusters {
		if cl.needsActualText {
			flushTJ()
			if out.Len() > 0 {
				out.WriteByte(' ')
			}
			fmt.Fprintf(&out, "/Span <</ActualText <%s>>> BDC", encodeUTF16BEHex(cl.origText, true))
		}
		for _, g := range cl.glyphs {
			if g.yOffset != curRise {
				setRise(g.yOffset)
			}
			desiredX := penX + g.xOffset
			dx := desiredX - cursorX
			if dx != 0 {
				tjTokens = append(tjTokens, strconv.Itoa(-dx))
				cursorX += dx
			}
			tjTokens = append(tjTokens, fmt.Sprintf("<%04X>", uint16(g.runeVal)))
			cursorX += g.hmtxAdvance
			penX += g.xAdvance
		}
		if cl.needsActualText {
			flushTJ()
			if curRise != 0 {
				setRise(0)
			}
			out.WriteString(" EMC")
		}
	}
	flushTJ()
	if curRise != 0 {
		setRise(0)
	}
	return out.String()
}

func encodeUTF16BE(s string, withBOM bool) []byte {
	units := utf16.Encode([]rune(s))
	off := 0
	if withBOM {
		off = 2
	}
	out := make([]byte, off+len(units)*2)
	if withBOM {
		out[0], out[1] = 0xFE, 0xFF
	}
	for i, u := range units {
		out[off+2*i] = byte(u >> 8)
		out[off+2*i+1] = byte(u)
	}
	return out
}

func encodeUTF16BEHex(s string, withBOM bool) string {
	b := encodeUTF16BE(s, withBOM)
	var out strings.Builder
	out.Grow(len(b) * 2)
	for _, v := range b {
		fmt.Fprintf(&out, "%02X", v)
	}
	return out.String()
}

func escapePDFLiteral(raw []byte) string {
	var out bytes.Buffer
	out.Grow(len(raw))
	for _, b := range raw {
		switch b {
		case '\\':
			out.WriteString(`\\`)
		case '(':
			out.WriteString(`\(`)
		case ')':
			out.WriteString(`\)`)
		case '\r':
			out.WriteString(`\r`)
		default:
			out.WriteByte(b)
		}
	}
	return out.String()
}
