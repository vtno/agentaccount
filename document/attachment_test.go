package document_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"strings"
	"testing"

	"agentaccount/document"
)

func TestDetectMediaTypeUsesContent(t *testing.T) {
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	mediaType, err := document.DetectMediaType(imageBytes.Bytes(), true)
	if err != nil || mediaType != "image/png" {
		t.Fatalf("media type = %q, %v", mediaType, err)
	}
	if err := document.ValidateContent(mediaType, bytes.NewReader(imageBytes.Bytes())); err != nil {
		t.Fatal(err)
	}
	if _, err := document.DetectMediaType([]byte("<html><script>alert(1)</script>"), false); !errors.Is(err, document.ErrInvalidMedia) {
		t.Fatalf("HTML error = %v", err)
	}
	if err := document.ValidateContent("image/png", bytes.NewReader(imageBytes.Bytes()[:20])); !errors.Is(err, document.ErrInvalidMedia) {
		t.Fatalf("truncated image error = %v", err)
	}
}

func TestPDFValidationRejectsActiveAndIncompleteContent(t *testing.T) {
	valid := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	if _, err := document.DetectMediaType(valid, false); err != nil {
		t.Fatal(err)
	}
	if err := document.ValidateContent("application/pdf", bytes.NewReader(valid)); err != nil {
		t.Fatal(err)
	}
	for _, content := range [][]byte{
		[]byte("%PDF-1.4\nwithout trailer"),
		[]byte("%PDF-1.4\n/JavaScript (alert)\n%%EOF"),
	} {
		if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); !errors.Is(err, document.ErrInvalidMedia) {
			t.Fatalf("content %q error = %v", content, err)
		}
	}
}

func TestPDFValidationRejectsEscapedActiveNames(t *testing.T) {
	content := completePDF(
		[]byte("<< /Type /Catalog /Pages 3 0 R /OpenAction 2 0 R >>"),
		[]byte("<< /S /Java#53cript /J#53 (app.alert('blocked')) >>"),
		[]byte("<< /Type /Pages /Count 1 /Kids [4 0 R] >>"),
		[]byte("<< /Type /Page /Parent 3 0 R /MediaBox [0 0 1 1] /Resources << >> >>"),
	)
	if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); !errors.Is(err, document.ErrInvalidMedia) {
		t.Fatalf("escaped OpenAction error = %v", err)
	}
	for _, name := range []string{
		"JavaScript", "JS", "J#53", "Launch", "EmbeddedFile", "Laun#63h", "Embedded#46ile",
		"EmbeddedFiles", "EF", "SubmitForm", "ImportData", "GoToR", "GoToE",
	} {
		content := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog /" + name + " true >>\nendobj\n%%EOF\n")
		if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); !errors.Is(err, document.ErrInvalidMedia) {
			t.Fatalf("active name %q error = %v", name, err)
		}
	}
	embeddedBypass := completePDF(
		[]byte("<< /Type /Catalog /Pages 2 0 R /Names << /EmbeddedFiles 4 0 R >> >>"),
		[]byte("<< /Type /Pages /Count 1 /Kids [3 0 R] >>"),
		[]byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 1 1] /Resources << >> >>"),
		[]byte("<< /Names [(payload.exe) << /EF << /F 5 0 R >> >>] >>"),
		[]byte("<< /Length 4 >>\nstream\nMZ!!\nendstream"),
	)
	if err := document.ValidateContent("application/pdf", bytes.NewReader(embeddedBypass)); !errors.Is(err, document.ErrInvalidMedia) {
		t.Fatalf("embedded file bypass error = %v", err)
	}
}

func TestPDFValidationRejectsActiveNamesInObjectStreams(t *testing.T) {
	content := activePDFObjectStream(t, "/Flate#44ecode", "")
	if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); !errors.Is(err, document.ErrInvalidMedia) {
		t.Fatalf("compressed escaped OpenAction error = %v", err)
	}
}

func TestPDFValidationAllowsPassiveObjectStreams(t *testing.T) {
	content := pdfObjectStream(t, "/FlateDecode", "", []byte("2 0 << /Title (Passive object stream) >>"), false)
	if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); err != nil {
		t.Fatalf("passive object stream error = %v", err)
	}
}

func TestPDFValidationResolvesObjectStreamIndirectLengths(t *testing.T) {
	t.Run("passive", func(t *testing.T) {
		content := pdfObjectStream(t, "/FlateDecode", "5 0 R", []byte("2 0 << /Title (Passive indirect object stream) >>"), false)
		if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); err != nil {
			t.Fatalf("passive indirect object stream error = %v", err)
		}
	})
	t.Run("active", func(t *testing.T) {
		content := activePDFObjectStream(t, "/FlateDecode", "5 0 R")
		if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); !errors.Is(err, document.ErrInvalidMedia) {
			t.Fatalf("active indirect object stream error = %v", err)
		}
	})
}

func TestPDFValidationRejectsUnsupportedObjectStreamFilters(t *testing.T) {
	content := activePDFObjectStream(t, "/LZWDecode", "")
	if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); !errors.Is(err, document.ErrInvalidMedia) {
		t.Fatalf("unsupported object stream error = %v", err)
	}
}

func TestPDFValidationAllowsPassiveStringsCommentsAndStreams(t *testing.T) {
	streamData := []byte("/JavaScript /JS /Launch /EmbeddedFile\x00\xff")
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(streamData); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	var content bytes.Buffer
	content.WriteString(`%PDF-1.4
% /JavaScript in a comment is passive.
1 0 obj
<< /Type /Catalog >>
endobj
2 0 obj
<< /Title (Documentation mentions /JavaScript, /J#53, /Launch, and /EmbeddedFile.) >>
endobj
3 0 obj
`)
	fmt.Fprintf(&content, "<< /Length %d /Filter /FlateDecode >>\nstream\n", compressed.Len())
	content.Write(compressed.Bytes())
	content.WriteString("\nendstream\nendobj\ntrailer\n<< /Root 1 0 R /Info 2 0 R >>\n%%EOF\n")
	if err := document.ValidateContent("application/pdf", bytes.NewReader(content.Bytes())); err != nil {
		t.Fatalf("passive PDF error = %v", err)
	}
}

func TestPDFValidationResolvesIndirectStreamLengths(t *testing.T) {
	payload := []byte("<metadata>before endstream\n/JavaScript\nafter</metadata>")
	for _, test := range []struct {
		name         string
		lengthObject []byte
	}{
		{name: "plain integer", lengthObject: []byte(fmt.Sprint(len(payload)))},
		{name: "signed integer with comment", lengthObject: []byte(fmt.Sprintf(" +%d %% length", len(payload)))},
	} {
		t.Run(test.name, func(t *testing.T) {
			content := passiveIndirectLengthPDF(payload, test.lengthObject)
			if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); err != nil {
				t.Fatalf("indirect-length metadata stream error = %v", err)
			}
		})
	}
	t.Run("malformed numeric object", func(t *testing.T) {
		content := passiveIndirectLengthPDF(payload, []byte("not-a-number"))
		if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); !errors.Is(err, document.ErrInvalidMedia) {
			t.Fatalf("malformed length object error = %v", err)
		}
	})
}

func passiveIndirectLengthPDF(payload, lengthObject []byte) []byte {
	var stream bytes.Buffer
	stream.WriteString("<< /Type /Metadata /Subtype /XML /Length 5 0 R >>\nstream\n")
	stream.Write(payload)
	stream.WriteString("\nendstream")
	return completePDF(
		[]byte("<< /Type /Catalog /Pages 2 0 R /Metadata 4 0 R >>"),
		[]byte("<< /Type /Pages /Count 1 /Kids [3 0 R] >>"),
		[]byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 1 1] /Resources << >> >>"),
		stream.Bytes(),
		lengthObject,
	)
}

func completePDF(objects ...[]byte) []byte {
	var content bytes.Buffer
	content.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for index, object := range objects {
		offsets[index] = content.Len()
		fmt.Fprintf(&content, "%d 0 obj\n", index+1)
		content.Write(object)
		content.WriteString("\nendobj\n")
	}
	xrefOffset := content.Len()
	fmt.Fprintf(&content, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&content, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&content, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return content.Bytes()
}

func activePDFObjectStream(t *testing.T, filter, length string) []byte {
	t.Helper()
	return pdfObjectStream(t, filter, length, []byte("2 0 << /S /Java#53cript /J#53 (app.alert('blocked')) >>"), true)
}

func pdfObjectStream(t *testing.T, filter, length string, objects []byte, openAction bool) []byte {
	t.Helper()
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(objects); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if length == "" {
		length = fmt.Sprint(compressed.Len())
	}
	var content bytes.Buffer
	content.WriteString("%PDF-1.5\n")
	offsets := map[int]int{}
	writeObject := func(number int, writeBody func()) {
		offsets[number] = content.Len()
		fmt.Fprintf(&content, "%d 0 obj\n", number)
		writeBody()
		content.WriteString("\nendobj\n")
	}
	writeObject(1, func() {
		content.WriteString("<< /Type /Catalog /Pages 6 0 R")
		if openAction {
			content.WriteString(" /OpenAction 2 0 R")
		}
		content.WriteString(" >>")
	})
	writeObject(3, func() {
		fmt.Fprintf(&content, "<< /Type /Obj#53tm /N 1 /First 4 /Length %s /Filter %s >>\nstream\n", length, filter)
		content.Write(compressed.Bytes())
		content.WriteString("\nendstream")
	})
	size := 8
	if length == "5 0 R" {
		writeObject(5, func() {
			fmt.Fprint(&content, compressed.Len())
		})
	}
	writeObject(6, func() {
		content.WriteString("<< /Type /Pages /Count 1 /Kids [7 0 R] >>")
	})
	writeObject(7, func() {
		content.WriteString("<< /Type /Page /Parent 6 0 R /MediaBox [0 0 1 1] /Resources << >> >>")
	})
	offsets[4] = content.Len()
	xref := make([]byte, size*7)
	setXRefEntry(xref, 0, 0, 0, 65535)
	setXRefEntry(xref, 1, 1, uint32(offsets[1]), 0)
	setXRefEntry(xref, 2, 2, 3, 0)
	setXRefEntry(xref, 3, 1, uint32(offsets[3]), 0)
	setXRefEntry(xref, 4, 1, uint32(offsets[4]), 0)
	if length == "5 0 R" {
		setXRefEntry(xref, 5, 1, uint32(offsets[5]), 0)
	}
	setXRefEntry(xref, 6, 1, uint32(offsets[6]), 0)
	setXRefEntry(xref, 7, 1, uint32(offsets[7]), 0)
	fmt.Fprintf(&content, "4 0 obj\n<< /Type /XRef /Size %d /Root 1 0 R /W [1 4 2] /Length %d >>\nstream\n", size, len(xref))
	content.Write(xref)
	content.WriteString("\nendstream\nendobj\n")
	fmt.Fprintf(&content, "startxref\n%d\n%%%%EOF\n", offsets[4])
	return content.Bytes()
}

func setXRefEntry(content []byte, index int, kind byte, field2 uint32, field3 uint16) {
	entry := content[index*7 : (index+1)*7]
	entry[0] = kind
	binary.BigEndian.PutUint32(entry[1:5], field2)
	binary.BigEndian.PutUint16(entry[5:7], field3)
}

func TestPDFValidationRejectsExcessObjectStreamAggregateBytesAndCount(t *testing.T) {
	t.Run("aggregate decoded bytes", func(t *testing.T) {
		halfPlusOne := bytes.Repeat([]byte(" "), int(document.EvidenceMaxBytes/2+1))
		var compressed bytes.Buffer
		writer := zlib.NewWriter(&compressed)
		if _, err := writer.Write(halfPlusOne); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		streamObj := fmt.Sprintf("<< /Type /ObjStm /N 0 /First 0 /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", compressed.Len(), compressed.String())
		content := completePDF(
			[]byte("<< /Type /Catalog >>"),
			[]byte(streamObj),
			[]byte(streamObj),
		)
		if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); !errors.Is(err, document.ErrInvalidMedia) {
			t.Fatalf("aggregate ObjStm bytes error = %v", err)
		}
	})
	t.Run("object stream count", func(t *testing.T) {
		var compressed bytes.Buffer
		writer := zlib.NewWriter(&compressed)
		if _, err := writer.Write([]byte("<< /Title (ok) >>")); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		streamObj := []byte(fmt.Sprintf("<< /Type /ObjStm /N 1 /First 0 /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", compressed.Len(), compressed.String()))
		objects := make([][]byte, 66)
		objects[0] = []byte("<< /Type /Catalog >>")
		for i := 1; i < len(objects); i++ {
			objects[i] = streamObj
		}
		content := completePDF(objects...)
		if err := document.ValidateContent("application/pdf", bytes.NewReader(content)); !errors.Is(err, document.ErrInvalidMedia) {
			t.Fatalf("excess ObjStm count error = %v", err)
		}
	})
}

func TestImageValidationRejectsOversizedDimensionsBeforeDecoding(t *testing.T) {
	var valid bytes.Buffer
	if err := png.Encode(&valid, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	ihdrBomb := bytes.Clone(valid.Bytes())
	binary.BigEndian.PutUint32(ihdrBomb[16:20], 20000)
	binary.BigEndian.PutUint32(ihdrBomb[20:24], 20000)
	checksum := crc32.ChecksumIEEE(ihdrBomb[12:29])
	binary.BigEndian.PutUint32(ihdrBomb[29:33], checksum)
	err := document.ValidateContent("image/png", bytes.NewReader(ihdrBomb))
	if !errors.Is(err, document.ErrInvalidMedia) || !strings.Contains(err.Error(), "dimensions") {
		t.Fatalf("oversized PNG dimensions error = %v", err)
	}
}

func TestAssetKinds(t *testing.T) {
	for _, kind := range []document.AssetKind{document.AssetLogo, document.AssetSignature, document.AssetStamp} {
		if !document.ValidAssetKind(kind) {
			t.Fatalf("valid kind %q rejected", kind)
		}
	}
	if document.ValidAssetKind("svg") {
		t.Fatal("unknown asset kind accepted")
	}
}
