package document_test

import (
	"bytes"
	"errors"
	"image"
	"image/png"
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
