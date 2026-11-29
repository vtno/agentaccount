package document

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
)

const (
	maxPDFXRefSections     = 64
	maxPDFXRefDecodedBytes = 1 << 20
	maxPDFXRefEntries      = 100_000
)

var errPDFXRefResourceLimit = errors.New("xref resource limit")

type pdfReference struct {
	number     int64
	generation int64
}

type pdfLengthResolver struct {
	content          []byte
	offsets          map[pdfReference]int64
	xrefDecodedBytes int64
	xrefEntries      int64
	loaded           bool
	err              error
}

type pdfXRefLayout struct {
	rowSize int64
	rows    int64
	index   []int64
}

type pdfXRefLinks struct {
	previous      int64
	hasPrevious   bool
	xrefStream    int64
	hasXRefStream bool
}

func (r *pdfLengthResolver) resolve(reference pdfReference) (int64, error) {
	if !r.loaded {
		r.loaded = true
		r.offsets = map[pdfReference]int64{}
		r.err = r.load()
	}
	if r.err != nil {
		return 0, r.err
	}
	offset, ok := r.offsets[reference]
	if !ok {
		return 0, fmt.Errorf("length object is not in the xref")
	}
	return r.readLengthObject(reference, offset)
}

func (r *pdfLengthResolver) load() error {
	offset, err := pdfStartXRef(r.content)
	if err != nil {
		return err
	}
	queue := []int64{offset}
	seen := map[int64]bool{}
	for sections := 0; len(queue) > 0; sections++ {
		if sections >= maxPDFXRefSections {
			return fmt.Errorf("%w: too many xref sections", errPDFXRefResourceLimit)
		}
		offset := queue[0]
		queue = queue[1:]
		if seen[offset] {
			continue
		}
		seen[offset] = true
		links, err := r.readXRefSection(offset)
		if err != nil {
			return err
		}
		if links.hasXRefStream {
			queue = append(queue, links.xrefStream)
		}
		if links.hasPrevious {
			queue = append(queue, links.previous)
		}
	}
	return nil
}

func pdfStartXRef(content []byte) (int64, error) {
	position := bytes.LastIndex(content, []byte("startxref"))
	if position < 0 {
		return 0, fmt.Errorf("startxref is missing")
	}
	scanner := pdfScanner{content: content, offset: position + len("startxref")}
	token, ok, err := scanner.next()
	if err != nil || !ok || token.kind != pdfTokenWord {
		return 0, fmt.Errorf("startxref offset is invalid")
	}
	offset, err := strconv.ParseInt(token.text, 10, 64)
	if err != nil || offset < 0 || offset > int64(len(content)) {
		return 0, fmt.Errorf("startxref offset is invalid")
	}
	return offset, nil
}

func (r *pdfLengthResolver) readXRefSection(offset int64) (pdfXRefLinks, error) {
	if offset < 0 || offset > int64(len(r.content)) {
		return pdfXRefLinks{}, fmt.Errorf("xref offset is outside the file")
	}
	scanner := pdfScanner{content: r.content, offset: int(offset)}
	first, ok, err := scanner.next()
	if err != nil || !ok {
		return pdfXRefLinks{}, fmt.Errorf("xref section is invalid")
	}
	if first.kind == pdfTokenWord && first.text == "xref" {
		return r.readClassicXRef(&scanner)
	}
	return r.readStreamXRef(offset)
}

func (r *pdfLengthResolver) readClassicXRef(scanner *pdfScanner) (pdfXRefLinks, error) {
	for {
		first, ok, err := scanner.next()
		if err != nil || !ok {
			return pdfXRefLinks{}, fmt.Errorf("xref subsection is invalid")
		}
		if first.kind == pdfTokenWord && first.text == "trailer" {
			open, ok, err := scanner.next()
			if err != nil || !ok || open.kind != pdfTokenDictionaryOpen {
				return pdfXRefLinks{}, fmt.Errorf("xref trailer is invalid")
			}
			content, err := readPDFDictionary(scanner, open)
			if err != nil {
				return pdfXRefLinks{}, err
			}
			dictionary, err := parsePDFStreamDictionary(content)
			if err != nil {
				return pdfXRefLinks{}, err
			}
			return pdfXRefLinks{
				previous: dictionary.previous, hasPrevious: dictionary.hasPrevious,
				xrefStream: dictionary.xrefStream, hasXRefStream: dictionary.hasXRefStream,
			}, nil
		}
		second, ok, err := scanner.next()
		if err != nil || !ok || first.kind != pdfTokenWord || second.kind != pdfTokenWord {
			return pdfXRefLinks{}, fmt.Errorf("xref subsection header is invalid")
		}
		start, startErr := strconv.ParseInt(first.text, 10, 64)
		count, countErr := strconv.ParseInt(second.text, 10, 64)
		if startErr != nil || countErr != nil || start < 0 || start > 1<<62 || count < 0 {
			return pdfXRefLinks{}, fmt.Errorf("xref subsection size is invalid")
		}
		if count > maxPDFXRefEntries-r.xrefEntries {
			return pdfXRefLinks{}, fmt.Errorf("%w: too many xref entries", errPDFXRefResourceLimit)
		}
		if count > int64(len(r.content)) {
			return pdfXRefLinks{}, fmt.Errorf("xref subsection size is invalid")
		}
		r.xrefEntries += count
		for index := int64(0); index < count; index++ {
			offsetToken, offsetOK, offsetErr := scanner.next()
			generationToken, generationOK, generationErr := scanner.next()
			kindToken, kindOK, kindErr := scanner.next()
			if offsetErr != nil || generationErr != nil || kindErr != nil || !offsetOK || !generationOK || !kindOK {
				return pdfXRefLinks{}, fmt.Errorf("xref entry is incomplete")
			}
			offset, offsetErr := strconv.ParseInt(offsetToken.text, 10, 64)
			generation, generationErr := strconv.ParseInt(generationToken.text, 10, 64)
			if offsetToken.kind != pdfTokenWord || generationToken.kind != pdfTokenWord || kindToken.kind != pdfTokenWord ||
				offsetErr != nil || generationErr != nil || offset < 0 || offset > int64(len(r.content)) || generation < 0 || generation > 65535 ||
				kindToken.text != "n" && kindToken.text != "f" {
				return pdfXRefLinks{}, fmt.Errorf("xref entry is invalid")
			}
			if kindToken.text == "n" {
				r.addOffset(pdfReference{number: start + index, generation: generation}, offset)
			}
		}
	}
}

func (r *pdfLengthResolver) readStreamXRef(offset int64) (pdfXRefLinks, error) {
	scanner := pdfScanner{content: r.content, offset: int(offset)}
	for _, expected := range []string{"", "", "obj"} {
		token, ok, err := scanner.next()
		if err != nil || !ok || token.kind != pdfTokenWord || expected != "" && token.text != expected {
			return pdfXRefLinks{}, fmt.Errorf("xref stream object header is invalid")
		}
		if expected == "" {
			if !isPDFInteger(token.text) {
				return pdfXRefLinks{}, fmt.Errorf("xref stream object number is invalid")
			}
		}
	}
	open, ok, err := scanner.next()
	if err != nil || !ok || open.kind != pdfTokenDictionaryOpen {
		return pdfXRefLinks{}, fmt.Errorf("xref stream dictionary is missing")
	}
	content, err := readPDFDictionary(&scanner, open)
	if err != nil {
		return pdfXRefLinks{}, err
	}
	dictionary, err := parsePDFStreamDictionary(content)
	if err != nil {
		return pdfXRefLinks{}, err
	}
	keyword, ok, err := scanner.next()
	if err != nil || !ok || keyword.kind != pdfTokenWord || keyword.text != "stream" {
		return pdfXRefLinks{}, fmt.Errorf("xref stream data is missing")
	}
	start, err := pdfStreamDataStart(r.content, keyword.end)
	if err != nil {
		return pdfXRefLinks{}, err
	}
	if !dictionary.directLength {
		return pdfXRefLinks{}, fmt.Errorf("xref stream length is not direct")
	}
	data, _, err := readPDFStreamLength(r.content, start, dictionary.length)
	if err != nil {
		return pdfXRefLinks{}, err
	}
	layout, err := parsePDFXRefLayout(dictionary)
	if err != nil {
		return pdfXRefLinks{}, err
	}
	if err := r.reserveXRefEntries(layout.rows); err != nil {
		return pdfXRefLinks{}, err
	}
	remainingBytes := maxPDFXRefDecodedBytes - r.xrefDecodedBytes
	if layout.rows > remainingBytes/layout.rowSize {
		return pdfXRefLinks{}, fmt.Errorf("%w: xref stream decoded size exceeds limit", errPDFXRefResourceLimit)
	}
	decoded, err := decodePDFStreamLimit(data, dictionary, remainingBytes)
	if err != nil {
		if errors.Is(err, errPDFStreamTooLarge) {
			return pdfXRefLinks{}, fmt.Errorf("%w: %v", errPDFXRefResourceLimit, err)
		}
		return pdfXRefLinks{}, err
	}
	r.xrefDecodedBytes += int64(len(decoded))
	if err := r.readXRefEntries(decoded, dictionary, layout); err != nil {
		return pdfXRefLinks{}, err
	}
	return pdfXRefLinks{previous: dictionary.previous, hasPrevious: dictionary.hasPrevious}, nil
}

func parsePDFXRefLayout(dictionary pdfStreamDictionary) (pdfXRefLayout, error) {
	if len(dictionary.widths) != 3 || dictionary.size < 0 {
		return pdfXRefLayout{}, fmt.Errorf("xref stream fields are invalid")
	}
	rowSize := int64(0)
	for _, width := range dictionary.widths {
		if width < 0 || width > 8 {
			return pdfXRefLayout{}, fmt.Errorf("xref stream field width is invalid")
		}
		rowSize += width
	}
	if rowSize == 0 {
		return pdfXRefLayout{}, fmt.Errorf("xref stream row is empty")
	}
	index := dictionary.index
	if len(index) == 0 {
		index = []int64{0, dictionary.size}
	}
	if len(index)%2 != 0 {
		return pdfXRefLayout{}, fmt.Errorf("xref stream index is invalid")
	}
	rows := int64(0)
	for section := 0; section < len(index); section += 2 {
		start, count := index[section], index[section+1]
		if start < 0 || start > 1<<62 || count < 0 {
			return pdfXRefLayout{}, fmt.Errorf("xref stream subsection is invalid")
		}
		if count > maxPDFXRefEntries-rows {
			return pdfXRefLayout{}, fmt.Errorf("%w: too many xref entries", errPDFXRefResourceLimit)
		}
		rows += count
	}
	return pdfXRefLayout{rowSize: rowSize, rows: rows, index: index}, nil
}

func (r *pdfLengthResolver) reserveXRefEntries(count int64) error {
	if count < 0 {
		return fmt.Errorf("xref subsection size is invalid")
	}
	if count > maxPDFXRefEntries-r.xrefEntries {
		return fmt.Errorf("%w: too many xref entries", errPDFXRefResourceLimit)
	}
	r.xrefEntries += count
	return nil
}

func (r *pdfLengthResolver) readXRefEntries(content []byte, dictionary pdfStreamDictionary, layout pdfXRefLayout) error {
	if int64(len(content)) != layout.rows*layout.rowSize {
		return fmt.Errorf("xref stream data length is invalid")
	}
	position := 0
	for section := 0; section < len(layout.index); section += 2 {
		start, count := layout.index[section], layout.index[section+1]
		for row := int64(0); row < count; row++ {
			fields := [3]uint64{}
			for field, width := range dictionary.widths {
				fields[field] = pdfXRefField(content, &position, int(width))
			}
			kind := fields[0]
			if dictionary.widths[0] == 0 {
				kind = 1
			}
			if kind != 1 {
				continue
			}
			if fields[1] > uint64(len(r.content)) || fields[2] > 65535 {
				return fmt.Errorf("xref stream entry is invalid")
			}
			r.addOffset(pdfReference{number: start + row, generation: int64(fields[2])}, int64(fields[1]))
		}
	}
	if position != len(content) {
		return fmt.Errorf("xref stream data length is invalid")
	}
	return nil
}

func pdfXRefField(content []byte, position *int, width int) uint64 {
	value := uint64(0)
	for range width {
		value = value<<8 | uint64(content[*position])
		*position++
	}
	return value
}

func (r *pdfLengthResolver) addOffset(reference pdfReference, offset int64) {
	if _, exists := r.offsets[reference]; !exists {
		r.offsets[reference] = offset
	}
}

func (r *pdfLengthResolver) readLengthObject(reference pdfReference, offset int64) (int64, error) {
	scanner := pdfScanner{content: r.content, offset: int(offset)}
	for _, expected := range []int64{reference.number, reference.generation} {
		token, ok, err := scanner.next()
		if err != nil || !ok || token.kind != pdfTokenWord {
			return 0, fmt.Errorf("length object header is invalid")
		}
		value, err := strconv.ParseInt(token.text, 10, 64)
		if err != nil || value != expected {
			return 0, fmt.Errorf("length object does not match its reference")
		}
	}
	keyword, ok, err := scanner.next()
	if err != nil || !ok || keyword.kind != pdfTokenWord || keyword.text != "obj" {
		return 0, fmt.Errorf("length object header is invalid")
	}
	valueToken, ok, err := scanner.next()
	if err != nil || !ok || valueToken.kind != pdfTokenWord {
		return 0, fmt.Errorf("length object is not numeric")
	}
	length, err := strconv.ParseInt(valueToken.text, 10, 64)
	if err != nil || length < 0 {
		return 0, fmt.Errorf("length object is not a nonnegative integer")
	}
	end, ok, err := scanner.next()
	if err != nil || !ok || end.kind != pdfTokenWord || end.text != "endobj" {
		return 0, fmt.Errorf("length object has trailing content")
	}
	return length, nil
}

func readPDFDictionary(scanner *pdfScanner, open pdfToken) ([]byte, error) {
	depth := 1
	for {
		token, ok, err := scanner.next()
		if err != nil || !ok {
			return nil, fmt.Errorf("dictionary is unterminated")
		}
		switch token.kind {
		case pdfTokenDictionaryOpen:
			depth++
		case pdfTokenDictionaryClose:
			depth--
			if depth == 0 {
				return scanner.content[open.start:token.end], nil
			}
		}
	}
}
