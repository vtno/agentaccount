package document

import (
	"bytes"
	"compress/zlib"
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
	objectStream   bool
	hasN           bool
	hasFirst       bool
	hasFilter      bool
	filters        []string
	hasDecodeParms bool
	length         int64
	directLength   bool
}

func validatePDFObjects(content []byte, depth int) error {
	if depth > 4 {
		return invalidPDF("object stream nesting is too deep")
	}
	scanner := pdfScanner{content: content}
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
			case "JavaScript", "JS", "Launch", "EmbeddedFile":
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
			data, next, err := readPDFStream(content, start, dictionary, dictionary.objectStream)
			if err != nil {
				return invalidPDF(err.Error())
			}
			if dictionary.objectStream {
				if err := validatePDFObjectStream(data, dictionary, depth); err != nil {
					return err
				}
			}
			scanner.offset = next
		}
		previous = token
		hasPrevious = true
	}
}

func validatePDFObjectStream(data []byte, dictionary pdfStreamDictionary, depth int) error {
	if dictionary.hasDecodeParms {
		return invalidPDF("object stream decode parameters are unsupported")
	}
	if dictionary.hasFilter && (len(dictionary.filters) != 1 || dictionary.filters[0] != "FlateDecode") {
		return invalidPDF("object stream filter is unsupported")
	}
	decoded := data
	if dictionary.hasFilter {
		reader, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return invalidPDF("object stream cannot be inflated")
		}
		decoded, err = io.ReadAll(io.LimitReader(reader, EvidenceMaxBytes+1))
		closeErr := reader.Close()
		if err != nil || closeErr != nil {
			return invalidPDF("object stream cannot be inflated")
		}
	}
	if int64(len(decoded)) > EvidenceMaxBytes {
		return invalidPDF("object stream is too large")
	}
	return validatePDFObjects(decoded, depth+1)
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
			if len(value) == 1 && value[0].kind == pdfTokenWord {
				length, err := strconv.ParseInt(value[0].text, 10, 64)
				if err == nil && length >= 0 {
					dictionary.length = length
					dictionary.directLength = true
				}
			}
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

func readPDFStream(content []byte, start int, dictionary pdfStreamDictionary, requireDirectLength bool) ([]byte, int, error) {
	if dictionary.directLength {
		if dictionary.length > int64(len(content)-start) {
			return nil, start, fmt.Errorf("stream exceeds file")
		}
		end := start + int(dictionary.length)
		marker := end
		for marker < len(content) && isPDFWhitespace(content[marker]) {
			marker++
		}
		if !pdfKeywordAt(content, marker, "endstream") {
			return nil, start, fmt.Errorf("stream length does not reach endstream")
		}
		return content[start:end], marker + len("endstream"), nil
	}
	if requireDirectLength {
		return nil, start, fmt.Errorf("object stream length is not direct")
	}
	search := start
	for search < len(content) {
		relative := bytes.Index(content[search:], []byte("endstream"))
		if relative < 0 {
			return nil, start, fmt.Errorf("stream has no end")
		}
		marker := search + relative
		if pdfKeywordAt(content, marker, "endstream") {
			dataEnd := marker
			if dataEnd > start && content[dataEnd-1] == '\n' {
				dataEnd--
				if dataEnd > start && content[dataEnd-1] == '\r' {
					dataEnd--
				}
			} else if dataEnd > start && content[dataEnd-1] == '\r' {
				dataEnd--
			}
			return content[start:dataEnd], marker + len("endstream"), nil
		}
		search = marker + len("endstream")
	}
	return nil, start, fmt.Errorf("stream has no end")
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
