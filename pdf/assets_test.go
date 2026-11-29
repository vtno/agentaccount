package pdf_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"agentaccount/document"
	"agentaccount/pdf"
	"agentaccount/sales"
)

func pdfAssetPNG(t *testing.T) document.AssetImage {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, 4, 2))
	picture.Set(0, 0, color.RGBA{R: 255, A: 255})
	var content bytes.Buffer
	if err := png.Encode(&content, picture); err != nil {
		t.Fatal(err)
	}
	return document.AssetImage{MediaType: "image/png", Data: content.Bytes()}
}

func TestPurchaseRendererEmbedsProvidedAssets(t *testing.T) {
	order := issuedOrder()
	asset := pdfAssetPNG(t)
	order.Assets = document.DocumentAssets{Logo: asset, Signature: asset, Stamp: asset}
	order.Issuer.IncludeSignature = true
	order.Issuer.IncludeStamp = true
	data, err := pdf.NewRenderer().Render(order)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("/Subtype /Image")) {
		t.Fatal("PDF contains no embedded company image")
	}
	inspection := inspectPDF(t, data)
	if inspection.pages < 1 || !bytes.Contains(data, []byte("%PDF-")) {
		t.Fatalf("invalid rendered PDF: %+v", inspection)
	}
}

func TestSalesRendererEmbedsProvidedAssets(t *testing.T) {
	record := issuedSale(t, sales.TypeInvoice)
	asset := pdfAssetPNG(t)
	record.Assets = document.DocumentAssets{Logo: asset, Signature: asset, Stamp: asset}
	record.Issuer.IncludeSignature = true
	record.Issuer.IncludeStamp = true
	data, err := pdf.NewRenderer().RenderSales(record, false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("/Subtype /Image")) {
		t.Fatal("PDF contains no embedded company image")
	}
	if inspection := inspectPDF(t, data); inspection.pages != 1 {
		t.Fatalf("pages = %d", inspection.pages)
	}
}

func TestSalesDraftRendererWithLogoKeepsDraftLabel(t *testing.T) {
	record := saleDraft(t, sales.TypeInvoice)
	record.Assets = document.DocumentAssets{Logo: pdfAssetPNG(t)}
	data, err := pdf.NewRenderer().RenderSales(record, false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("/Subtype /Image")) {
		t.Fatal("draft sales PDF contains no embedded logo")
	}
	inspection := inspectPDF(t, data)
	if inspection.pages != 1 || !strings.Contains(inspection.text, "DRAFT") {
		t.Fatalf("draft sales PDF inspection = %+v", inspection)
	}
}
