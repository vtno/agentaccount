package pdf_test

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentaccount/pdf"
)

const updateSalesVisualGoldens = "AGENTACCOUNT_UPDATE_SALES_PDF_GOLDEN"

func TestSalesRendererVisualRegressionLongThaiMultipage(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("pdftoppm unavailable; visual regression inspection skipped")
	}
	data, err := pdf.NewRenderer().RenderSales(longMultipageSale(t), false)
	if err != nil {
		t.Fatal(err)
	}
	inspection := inspectPDF(t, data)
	if inspection.pages != 4 {
		t.Fatalf("visual fixture has %d pages, want 4", inspection.pages)
	}
	compact := compactPDFText(inspection.text)
	for _, expected := range []string{"ลูกค้าสมมุติชื่อยาว", "ผู้ออกเอกสารสมมุติชื่อยาว", "รายละเอียดบริการ", "LongUnbrokenEnglishAndไทย"} {
		if !strings.Contains(compact, compactPDFText(expected)) {
			t.Errorf("visual fixture is missing %q", expected)
		}
	}

	directory := t.TempDir()
	pdfPath := filepath.Join(directory, "sales-visual.pdf")
	if err := os.WriteFile(pdfPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(directory, "sales-visual")
	commandOutput(t, "pdftoppm", "-png", "-r", "72", pdfPath, prefix)
	for page := 1; page <= inspection.pages; page++ {
		actualPath := fmt.Sprintf("%s-%d.png", prefix, page)
		goldenPath := filepath.Join("testdata", fmt.Sprintf("sales-long-thai-multipage-%d.png", page))
		if os.Getenv(updateSalesVisualGoldens) == "1" {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			actual, err := os.ReadFile(actualPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(goldenPath, actual, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		assertVisualPNGEqual(t, goldenPath, actualPath)
	}
}

func assertVisualPNGEqual(t *testing.T, goldenPath, actualPath string) {
	t.Helper()
	golden := decodeVisualPNG(t, goldenPath)
	actual := decodeVisualPNG(t, actualPath)
	if actual.Bounds() != golden.Bounds() {
		t.Fatalf("visual regression %s: dimensions %v, want %v", actualPath, actual.Bounds(), golden.Bounds())
	}
	if !bytes.Equal(actual.Pix, golden.Pix) {
		changed := 0
		for i := range actual.Pix {
			if actual.Pix[i] != golden.Pix[i] {
				changed++
			}
		}
		t.Fatalf("visual regression %s differs from %s in %d channel bytes; inspect the rendered pages and deliberately regenerate with %s=1", actualPath, goldenPath, changed, updateSalesVisualGoldens)
	}
}

func decodeVisualPNG(t *testing.T, path string) *image.RGBA {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoded, _, err := image.Decode(file)
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	rgba := image.NewRGBA(decoded.Bounds())
	draw.Draw(rgba, decoded.Bounds(), decoded, decoded.Bounds().Min, draw.Src)
	return rgba
}
