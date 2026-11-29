package document

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"strconv"
)

type pdfTokenKind uint8

const (
	pdfTokenWord pdfTokenKind = iota
	pdfTokenName
	pdfTokenDictionaryOpen
	pdfTokenDictionaryClose
	pdfTokenArrayOpen
	pdfTokenArrayClose
	pdfTokenString
)

type pdfToken struct {
	kind  pdfTokenKind
	text  string
	start int
	end   int
}

type pdfScanner struct {
	content []byte
	offset  int
}

type pdfStreamDictionary struct {
	objectStream    bool
	hasN            bool
	hasFirst        bool
	hasFilter       bool
	filters         []string
	hasDecodeParms  bool
	length          int64
	directLength    bool
	indirectLength  bool
	lengthReference pdfReference
	widths          []int64
	index           []int64
	size            int64
	previous        int64
	hasPrevious     bool
	xrefStream      int64
	hasXRefStream   bool
}

const (
	maxPDFObjectStreamDepth = 4
	maxPDFObjectStreams     = 64
	maxPDFObjectStreamBytes = EvidenceMaxBytes
)

type pdfValidationBudget struct {
	objectStreams     int
	objectStreamBytes int64
}

func validatePDFObjects(content []byte, depth int, budget *pdfValidationBudget) error {
	if depth > maxPDFObjectStreamDepth {
		return invalidPDF("object stream nesting is too deep")
	}
	if budget == nil {
		budget = &pdfValidationBudget{}
	}
	scanner := pdfScanner{content: content}
	lengths := pdfLengthResolver{content: content}
	var dictionaryStack []int
	var lastDictionary []byte
	var previous pdfToken
	hasPrevious := false
	for {
		token, ok, err := scanner.next()
		if err != nil {
			return invalidPDF(err.Error())
		}
		if !ok {
			return nil
		}
		switch token.kind {
		case pdfTokenName:
			switch token.text {
			case "JavaScript", "JS", "Launch", "EmbeddedFile", "EmbeddedFiles", "EF", "SubmitForm", "ImportData", "GoToR", "GoToE":
				return fmt.Errorf("%w: active PDF content", ErrInvalidMedia)
			}
		case pdfTokenDictionaryOpen:
			dictionaryStack = append(dictionaryStack, token.start)
		case pdfTokenDictionaryClose:
			if len(dictionaryStack) == 0 {
				return invalidPDF("unbalanced dictionary")
			}
			start := dictionaryStack[len(dictionaryStack)-1]
			dictionaryStack = dictionaryStack[:len(dictionaryStack)-1]
			lastDictionary = content[start:token.end]
		case pdfTokenWord:
			if token.text != "stream" {
				break
			}
			if !hasPrevious || previous.kind != pdfTokenDictionaryClose {
				return invalidPDF("stream has no dictionary")
			}
			dictionary, err := parsePDFStreamDictionary(lastDictionary)
			if err != nil {
				return invalidPDF(err.Error())
			}
			start, err := pdfStreamDataStart(content, token.end)
			if err != nil {
				return invalidPDF(err.Error())
			}
			data, next, err := readPDFStream(content, start, dictionary, &lengths)
			if err != nil {
				return invalidPDF(err.Error())
			}
			if dictionary.objectStream {
				if err := validatePDFObjectStream(data, dictionary, depth, budget); err != nil {
					return err
				}
			}
			scanner.offset = next
		}
		previous = token
		hasPrevious = true
	}
}

func validatePDFObjectStream(data []byte, dictionary pdfStreamDictionary, depth int, budget *pdfValidationBudget) error {
	if budget.objectStreams >= maxPDFObjectStreams {
		return invalidPDF("too many object streams")
	}
	budget.objectStreams++
	remaining := maxPDFObjectStreamBytes - budget.objectStreamBytes
	decoded, err := decodePDFStreamLimit(data, dictionary, remaining)
	if err != nil {
		return invalidPDF(err.Error())
	}
	budget.objectStreamBytes += int64(len(decoded))
	return validatePDFObjects(decoded, depth+1, budget)
}

var errPDFStreamTooLarge = errors.New("decoded stream is too large")

func decodePDFStream(data []byte, dictionary pdfStreamDictionary) ([]byte, error) {
	return decodePDFStreamLimit(data, dictionary, EvidenceMaxBytes)
}

func decodePDFStreamLimit(data []byte, dictionary pdfStreamDictionary, limit int64) ([]byte, error) {
	if dictionary.hasDecodeParms {
		return nil, fmt.Errorf("stream decode parameters are unsupported")
	}
	if dictionary.hasFilter && (len(dictionary.filters) != 1 || dictionary.filters[0] != "FlateDecode") {
		return nil, fmt.Errorf("stream filter is unsupported")
	}
	if limit < 0 {
		return nil, errPDFStreamTooLarge
	}
	decoded := data
	if dictionary.hasFilter {
		reader, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("stream cannot be inflated")
		}
		decoded, err = io.ReadAll(io.LimitReader(reader, limit+1))
		closeErr := reader.Close()
		if err != nil || closeErr != nil {
			return nil, fmt.Errorf("stream cannot be inflated")
		}
	}
	if int64(len(decoded)) > limit {
		return nil, errPDFStreamTooLarge
	}
	return decoded, nil
}

func parsePDFStreamDictionary(content []byte) (pdfStreamDictionary, error) {
	scanner := pdfScanner{content: content}
	var tokens []pdfToken
	for {
		token, ok, err := scanner.next()
		if err != nil {
			return pdfStreamDictionary{}, err
		}
		if !ok {
			break
		}
		tokens = append(tokens, token)
	}
	if len(tokens) < 2 || tokens[0].kind != pdfTokenDictionaryOpen {
		return pdfStreamDictionary{}, fmt.Errorf("invalid stream dictionary")
	}
	var dictionary pdfStreamDictionary
	for index := 1; index < len(tokens) && tokens[index].kind != pdfTokenDictionaryClose; {
		if tokens[index].kind != pdfTokenName {
			return pdfStreamDictionary{}, fmt.Errorf("stream dictionary key is not a name")
		}
		key := tokens[index].text
		index++
		end, ok := pdfValueEnd(tokens, index)
		if !ok {
			return pdfStreamDictionary{}, fmt.Errorf("invalid stream dictionary value")
		}
		value := tokens[index:end]
		switch key {
		case "Type":
			if len(value) == 1 && value[0].kind == pdfTokenName && value[0].text == "ObjStm" {
				dictionary.objectStream = true
			}
		case "N":
			dictionary.hasN = true
		case "First":
			dictionary.hasFirst = true
		case "Filter":
			dictionary.hasFilter = true
			if len(value) == 1 && value[0].kind == pdfTokenName {
				dictionary.filters = []string{value[0].text}
			} else if len(value) >= 2 && value[0].kind == pdfTokenArrayOpen {
				for _, item := range value[1 : len(value)-1] {
					if item.kind == pdfTokenName {
						dictionary.filters = append(dictionary.filters, item.text)
					}
				}
			}
		case "DecodeParms":
			dictionary.hasDecodeParms = len(value) != 1 || value[0].text != "null"
		case "Length":
			if length, ok := pdfIntegerValue(value); ok && length >= 0 {
				dictionary.length = length
				dictionary.directLength = true
			} else if reference, ok := pdfReferenceValue(value); ok {
				dictionary.indirectLength = true
				dictionary.lengthReference = reference
			}
		case "W":
			widths, ok := pdfIntegerArray(value)
			if !ok {
				return pdfStreamDictionary{}, fmt.Errorf("invalid xref widths")
			}
			dictionary.widths = widths
		case "Index":
			index, ok := pdfIntegerArray(value)
			if !ok {
				return pdfStreamDictionary{}, fmt.Errorf("invalid xref index")
			}
			dictionary.index = index
		case "Size":
			size, ok := pdfIntegerValue(value)
			if !ok {
				return pdfStreamDictionary{}, fmt.Errorf("invalid xref size")
			}
			dictionary.size = size
		case "Prev":
			previous, ok := pdfIntegerValue(value)
			if !ok {
				return pdfStreamDictionary{}, fmt.Errorf("invalid previous xref offset")
			}
			dictionary.previous = previous
			dictionary.hasPrevious = true
		case "XRefStm":
			offset, ok := pdfIntegerValue(value)
			if !ok {
				return pdfStreamDictionary{}, fmt.Errorf("invalid hybrid xref offset")
			}
			dictionary.xrefStream = offset
			dictionary.hasXRefStream = true
		}
		index = end
	}
	dictionary.objectStream = dictionary.objectStream || dictionary.hasN && dictionary.hasFirst
	return dictionary, nil
}

func pdfValueEnd(tokens []pdfToken, start int) (int, bool) {
	if start >= len(tokens) {
		return start, false
	}
	if tokens[start].kind == pdfTokenDictionaryOpen || tokens[start].kind == pdfTokenArrayOpen {
		open := tokens[start].kind
		close := pdfTokenDictionaryClose
		if open == pdfTokenArrayOpen {
			close = pdfTokenArrayClose
		}
		depth := 1
		for index := start + 1; index < len(tokens); index++ {
			if tokens[index].kind == open {
				depth++
			}
			if tokens[index].kind == close {
				depth--
				if depth == 0 {
					return index + 1, true
				}
			}
		}
		return start, false
	}
	if tokens[start].kind == pdfTokenWord && start+2 < len(tokens) && isPDFInteger(tokens[start].text) && isPDFInteger(tokens[start+1].text) && tokens[start+2].text == "R" {
		return start + 3, true
	}
	return start + 1, true
}

func pdfStreamDataStart(content []byte, offset int) (int, error) {
	for offset < len(content) && (content[offset] == ' ' || content[offset] == '\t') {
		offset++
	}
	if offset >= len(content) {
		return offset, fmt.Errorf("stream has no data")
	}
	if content[offset] == '\r' {
		offset++
		if offset < len(content) && content[offset] == '\n' {
			offset++
		}
		return offset, nil
	}
	if content[offset] == '\n' {
		return offset + 1, nil
	}
	return offset, fmt.Errorf("stream keyword has no line ending")
}

func readPDFStream(content []byte, start int, dictionary pdfStreamDictionary, lengths *pdfLengthResolver) ([]byte, int, error) {
	length := dictionary.length
	if dictionary.indirectLength {
		resolved, err := lengths.resolve(dictionary.lengthReference)
		if err != nil {
			return nil, start, err
		}
		length = resolved
	} else if !dictionary.directLength {
		return nil, start, fmt.Errorf("stream length is missing or invalid")
	}
	return readPDFStreamLength(content, start, length)
}

func readPDFStreamLength(content []byte, start int, length int64) ([]byte, int, error) {
	if length < 0 || length > int64(len(content)-start) {
		return nil, start, fmt.Errorf("stream exceeds file")
	}
	end := start + int(length)
	marker := end
	for marker < len(content) && isPDFWhitespace(content[marker]) {
		marker++
	}
	if !pdfKeywordAt(content, marker, "endstream") {
		return nil, start, fmt.Errorf("stream length does not reach endstream")
	}
	return content[start:end], marker + len("endstream"), nil
}

func pdfKeywordAt(content []byte, offset int, keyword string) bool {
	end := offset + len(keyword)
	return offset >= 0 && end <= len(content) && string(content[offset:end]) == keyword && (end == len(content) || isPDFWhitespace(content[end]) || isPDFDelimiter(content[end]))
}

func (s *pdfScanner) next() (pdfToken, bool, error) {
	for s.offset < len(s.content) {
		if isPDFWhitespace(s.content[s.offset]) {
			s.offset++
			continue
		}
		if s.content[s.offset] == '%' {
			for s.offset < len(s.content) && s.content[s.offset] != '\r' && s.content[s.offset] != '\n' {
				s.offset++
			}
			continue
		}
		break
	}
	if s.offset >= len(s.content) {
		return pdfToken{}, false, nil
	}
	start := s.offset
	switch s.content[s.offset] {
	case '/':
		s.offset++
		nameStart := s.offset
		for s.offset < len(s.content) && !isPDFWhitespace(s.content[s.offset]) && !isPDFDelimiter(s.content[s.offset]) {
			s.offset++
		}
		return pdfToken{kind: pdfTokenName, text: decodePDFName(s.content[nameStart:s.offset]), start: start, end: s.offset}, true, nil
	case '(':
		s.offset++
		depth := 1
		for s.offset < len(s.content) {
			current := s.content[s.offset]
			s.offset++
			switch current {
			case '\\':
				if s.offset < len(s.content) {
					if s.content[s.offset] == '\r' {
						s.offset++
						if s.offset < len(s.content) && s.content[s.offset] == '\n' {
							s.offset++
						}
					} else {
						s.offset++
					}
				}
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					return pdfToken{kind: pdfTokenString, start: start, end: s.offset}, true, nil
				}
			}
		}
		return pdfToken{}, false, fmt.Errorf("unterminated literal string")
	case '<':
		s.offset++
		if s.offset < len(s.content) && s.content[s.offset] == '<' {
			s.offset++
			return pdfToken{kind: pdfTokenDictionaryOpen, start: start, end: s.offset}, true, nil
		}
		for s.offset < len(s.content) {
			if s.content[s.offset] == '>' {
				s.offset++
				return pdfToken{kind: pdfTokenString, start: start, end: s.offset}, true, nil
			}
			s.offset++
		}
		return pdfToken{}, false, fmt.Errorf("unterminated hexadecimal string")
	case '>':
		s.offset++
		if s.offset < len(s.content) && s.content[s.offset] == '>' {
			s.offset++
			return pdfToken{kind: pdfTokenDictionaryClose, start: start, end: s.offset}, true, nil
		}
		return pdfToken{}, false, fmt.Errorf("unexpected dictionary delimiter")
	case '[':
		s.offset++
		return pdfToken{kind: pdfTokenArrayOpen, start: start, end: s.offset}, true, nil
	case ']':
		s.offset++
		return pdfToken{kind: pdfTokenArrayClose, start: start, end: s.offset}, true, nil
	}
	if isPDFDelimiter(s.content[s.offset]) {
		return pdfToken{}, false, fmt.Errorf("unexpected PDF delimiter")
	}
	for s.offset < len(s.content) && !isPDFWhitespace(s.content[s.offset]) && !isPDFDelimiter(s.content[s.offset]) {
		s.offset++
	}
	return pdfToken{kind: pdfTokenWord, text: string(s.content[start:s.offset]), start: start, end: s.offset}, true, nil
}

func decodePDFName(name []byte) string {
	decoded := make([]byte, 0, len(name))
	for index := 0; index < len(name); index++ {
		if name[index] == '#' && index+2 < len(name) {
			high, highOK := pdfHexDigit(name[index+1])
			low, lowOK := pdfHexDigit(name[index+2])
			if highOK && lowOK {
				decoded = append(decoded, high<<4|low)
				index += 2
				continue
			}
		}
		decoded = append(decoded, name[index])
	}
	return string(decoded)
}

func pdfHexDigit(value byte) (byte, bool) {
	switch {
	case value >= '0' && value <= '9':
		return value - '0', true
	case value >= 'a' && value <= 'f':
		return value - 'a' + 10, true
	case value >= 'A' && value <= 'F':
		return value - 'A' + 10, true
	default:
		return 0, false
	}
}

func pdfIntegerValue(tokens []pdfToken) (int64, bool) {
	if len(tokens) != 1 || tokens[0].kind != pdfTokenWord {
		return 0, false
	}
	value, err := strconv.ParseInt(tokens[0].text, 10, 64)
	return value, err == nil
}

func pdfReferenceValue(tokens []pdfToken) (pdfReference, bool) {
	if len(tokens) != 3 || tokens[0].kind != pdfTokenWord || tokens[1].kind != pdfTokenWord || tokens[2].text != "R" {
		return pdfReference{}, false
	}
	number, numberErr := strconv.ParseInt(tokens[0].text, 10, 64)
	generation, generationErr := strconv.ParseInt(tokens[1].text, 10, 64)
	if numberErr != nil || generationErr != nil || number < 0 || generation < 0 {
		return pdfReference{}, false
	}
	return pdfReference{number: number, generation: generation}, true
}

func pdfIntegerArray(tokens []pdfToken) ([]int64, bool) {
	if len(tokens) < 2 || tokens[0].kind != pdfTokenArrayOpen || tokens[len(tokens)-1].kind != pdfTokenArrayClose {
		return nil, false
	}
	values := make([]int64, 0, len(tokens)-2)
	for _, token := range tokens[1 : len(tokens)-1] {
		value, err := strconv.ParseInt(token.text, 10, 64)
		if token.kind != pdfTokenWord || err != nil {
			return nil, false
		}
		values = append(values, value)
	}
	return values, true
}

func isPDFInteger(value string) bool {
	_, err := strconv.ParseInt(value, 10, 64)
	return err == nil
}

func isPDFWhitespace(value byte) bool {
	switch value {
	case 0, '\t', '\n', '\f', '\r', ' ':
		return true
	default:
		return false
	}
}

func isPDFDelimiter(value byte) bool {
	switch value {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	default:
		return false
	}
}

func invalidPDF(reason string) error {
	return fmt.Errorf("%w: invalid PDF: %s", ErrInvalidMedia, reason)
}
