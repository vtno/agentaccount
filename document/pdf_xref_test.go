package document

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"testing"
)

func TestPDFXRefRejectsExcessDeclaredEntriesBeforeInflating(t *testing.T) {
	content := testPDFXRefStreamObject(t, 1, fmt.Sprintf("/Size %d /W [1 0 0]", maxPDFXRefEntries+1), []byte{0}, true)
	resolver := testPDFLengthResolver(content)

	_, err := resolver.readStreamXRef(0)
	requirePDFXRefResourceLimit(t, err)
	if resolver.xrefEntries != 0 || resolver.xrefDecodedBytes != 0 || len(resolver.offsets) != 0 {
		t.Fatalf("rejected xref consumed resources: entries = %d, decoded bytes = %d, offsets = %d", resolver.xrefEntries, resolver.xrefDecodedBytes, len(resolver.offsets))
	}
}

func TestPDFXRefRejectsDisjointIndexesOverAggregateEntryBudget(t *testing.T) {
	count := int64(maxPDFXRefEntries/2 + 1)
	dictionary := fmt.Sprintf("/Size %d /W [1 0 0] /Index [0 %d %d %d]", 2*maxPDFXRefEntries, count, maxPDFXRefEntries, count)
	content := testPDFXRefStreamObject(t, 1, dictionary, []byte{0}, false)
	resolver := testPDFLengthResolver(content)

	_, err := resolver.readStreamXRef(0)
	requirePDFXRefResourceLimit(t, err)
	if resolver.xrefEntries != 0 || resolver.xrefDecodedBytes != 0 || len(resolver.offsets) != 0 {
		t.Fatalf("rejected xref consumed resources: entries = %d, decoded bytes = %d, offsets = %d", resolver.xrefEntries, resolver.xrefDecodedBytes, len(resolver.offsets))
	}
}

func TestPDFXRefRejectsLinkedSectionsOverAggregateEntryBudget(t *testing.T) {
	rows := int64(maxPDFXRefEntries/2 + 1)
	content := testLinkedPDFXRefStreams(t, rows, "[1 0 0]", false)
	resolver := testPDFLengthResolver(content)

	err := resolver.load()
	requirePDFXRefResourceLimit(t, err)
	if resolver.xrefEntries != rows {
		t.Fatalf("reserved entries = %d, want %d", resolver.xrefEntries, rows)
	}
	if resolver.xrefDecodedBytes != rows {
		t.Fatalf("decoded bytes = %d, want %d", resolver.xrefDecodedBytes, rows)
	}
	if len(resolver.offsets) != 0 {
		t.Fatalf("free entries added %d offsets", len(resolver.offsets))
	}
}

func TestPDFXRefRejectsLinkedSectionsOverAggregateDecodedByteBudget(t *testing.T) {
	const rowSize = int64(24)
	rows := maxPDFXRefDecodedBytes/(2*rowSize) + 1
	content := testLinkedPDFXRefStreams(t, rows, "[8 8 8]", true)
	resolver := testPDFLengthResolver(content)

	err := resolver.load()
	requirePDFXRefResourceLimit(t, err)
	if resolver.xrefEntries != 2*rows {
		t.Fatalf("reserved entries = %d, want %d", resolver.xrefEntries, 2*rows)
	}
	if resolver.xrefDecodedBytes != rows*rowSize {
		t.Fatalf("decoded bytes = %d, want %d", resolver.xrefDecodedBytes, rows*rowSize)
	}
	if len(resolver.offsets) != 0 {
		t.Fatalf("free entries added %d offsets", len(resolver.offsets))
	}
}

func TestPDFXRefRejectsOversizedCompressedStreamPayload(t *testing.T) {
	payload := make([]byte, maxPDFXRefDecodedBytes+1)
	content := testPDFXRefStreamObject(t, 1, "/Size 1 /W [1 0 0]", payload, true)
	resolver := testPDFLengthResolver(content)

	_, err := resolver.readStreamXRef(0)
	requirePDFXRefResourceLimit(t, err)
	if resolver.xrefDecodedBytes != 0 || len(resolver.offsets) != 0 {
		t.Fatalf("rejected xref consumed resources: decoded bytes = %d, offsets = %d", resolver.xrefDecodedBytes, len(resolver.offsets))
	}
}

func TestPDFXRefRejectsClassicSectionOverAggregateEntryBudget(t *testing.T) {
	var content bytes.Buffer
	content.WriteString("%PDF-1.4\n")
	offset := content.Len()
	fmt.Fprintf(&content, "xref\n0 %d\ntrailer\n<< /Size %d >>\nstartxref\n%d\n%%%%EOF\n", maxPDFXRefEntries+1, maxPDFXRefEntries+1, offset)
	resolver := testPDFLengthResolver(content.Bytes())

	err := resolver.load()
	requirePDFXRefResourceLimit(t, err)
	if resolver.xrefEntries != 0 || len(resolver.offsets) != 0 {
		t.Fatalf("rejected classic xref consumed resources: entries = %d, offsets = %d", resolver.xrefEntries, len(resolver.offsets))
	}
}

func TestPDFXRefRejectsExcessSectionChain(t *testing.T) {
	var content bytes.Buffer
	content.WriteString("%PDF-1.4\n")
	previous := -1
	for section := 0; section < maxPDFXRefSections+1; section++ {
		offset := content.Len()
		if previous < 0 {
			content.WriteString("xref\ntrailer\n<< /Size 1 >>\n")
		} else {
			fmt.Fprintf(&content, "xref\ntrailer\n<< /Size 1 /Prev %d >>\n", previous)
		}
		previous = offset
	}
	fmt.Fprintf(&content, "startxref\n%d\n%%%%EOF\n", previous)
	resolver := testPDFLengthResolver(content.Bytes())

	err := resolver.load()
	requirePDFXRefResourceLimit(t, err)
}

func TestPDFXRefRejectsNameTokensWhereKeywordsAreRequired(t *testing.T) {
	t.Run("xref stream keyword", func(t *testing.T) {
		content := []byte("1 0 obj\n<< /Type /XRef /Size 1 /W [1 0 0] /Length 1 >>\n/stream\n\x00\nendstream\nendobj\n")
		resolver := testPDFLengthResolver(content)
		if _, err := resolver.readStreamXRef(0); err == nil {
			t.Fatal("accepted /stream name as stream keyword")
		}
	})
	t.Run("length obj keyword", func(t *testing.T) {
		content := []byte("5 0 /obj\n10\nendobj\n")
		resolver := testPDFLengthResolver(content)
		if _, err := resolver.readLengthObject(pdfReference{number: 5, generation: 0}, 0); err == nil {
			t.Fatal("accepted /obj name as obj keyword")
		}
	})
	t.Run("length endobj keyword", func(t *testing.T) {
		content := []byte("5 0 obj\n10\n/endobj\n")
		resolver := testPDFLengthResolver(content)
		if _, err := resolver.readLengthObject(pdfReference{number: 5, generation: 0}, 0); err == nil {
			t.Fatal("accepted /endobj name as endobj keyword")
		}
	})
}

func testPDFLengthResolver(content []byte) *pdfLengthResolver {
	return &pdfLengthResolver{content: content, offsets: map[pdfReference]int64{}}
}

func requirePDFXRefResourceLimit(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, errPDFXRefResourceLimit) {
		t.Fatalf("xref error = %v, want xref resource limit", err)
	}
}

func testLinkedPDFXRefStreams(t *testing.T, rows int64, widths string, compressed bool) []byte {
	t.Helper()
	rowSize := int64(0)
	for _, width := range widths {
		if width >= '0' && width <= '9' {
			rowSize += int64(width - '0')
		}
	}
	payload := make([]byte, rows*rowSize)
	var content bytes.Buffer
	content.WriteString("%PDF-1.5\n")
	previous := 0
	for section := 0; section < 2; section++ {
		offset := content.Len()
		dictionary := fmt.Sprintf("/Size %d /W %s", rows, widths)
		if section > 0 {
			dictionary += fmt.Sprintf(" /Prev %d", previous)
		}
		content.Write(testPDFXRefStreamObject(t, section+1, dictionary, payload, compressed))
		previous = offset
	}
	fmt.Fprintf(&content, "startxref\n%d\n%%%%EOF\n", previous)
	return content.Bytes()
}

func testPDFXRefStreamObject(t *testing.T, number int, dictionary string, payload []byte, compressed bool) []byte {
	t.Helper()
	data := payload
	if compressed {
		var output bytes.Buffer
		writer := zlib.NewWriter(&output)
		if _, err := writer.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		data = output.Bytes()
		dictionary += " /Filter /FlateDecode"
	}
	var content bytes.Buffer
	fmt.Fprintf(&content, "%d 0 obj\n<< /Type /XRef %s /Length %d >>\nstream\n", number, dictionary, len(data))
	content.Write(data)
	content.WriteString("\nendstream\nendobj\n")
	return content.Bytes()
}
