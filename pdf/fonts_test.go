package pdf

import (
	"math"
	"testing"

	"github.com/go-pdf/fpdf"
)

func TestFontWidthMatchesFPDF(t *testing.T) {
	fonts, err := loadFontRegistry()
	if err != nil {
		t.Fatalf("loadFontRegistry: %v", err)
	}
	doc := fpdf.NewCustom(&fpdf.InitType{OrientationStr: "P", UnitStr: "mm", SizeStr: "A4"})
	fonts.registerDocumentFonts(doc)

	samples := []struct {
		family string
		text   string
	}{
		{fontNotoSans, "PURCHASE ORDER 1,234.56 -10.70 (THB) • €100 — test"},
		{fontNotoSans, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789/:#%"},
		{fontNotoSansThai, "ใบแจ้งหนี้ บริษัท ตัวอย่างสมมุติ จำกัด ฿ ๑๒๓๔"},
		{fontNotoSansThai, "กขคงจฉชซฌญฎฏฐฑฒณดตถทธนบปผฝพฟภมยรลวศษสหฬอฮะัาำิีึืุูเแโใไ็่้๊๋์"},
	}

	for _, style := range []string{"", "B"} {
		for _, size := range []float64{6.8, 8, 16} {
			for _, sample := range samples {
				doc.SetFont(sample.family, style, size)
				want := doc.GetStringWidth(sample.text)
				got := fonts.metrics(sample.family, style).stringWidth(sample.text, size)
				if math.Abs(got-want) > 1e-9 {
					t.Errorf("width mismatch (%s %q %.1fpt) for %q: got %.12f, want %.12f",
						sample.family, style, size, sample.text, got, want)
				}
			}
		}
	}
}

func TestSplitFontRunsAndCoverage(t *testing.T) {
	fonts, err := loadFontRegistry()
	if err != nil {
		t.Fatalf("loadFontRegistry: %v", err)
	}
	tests := []struct {
		name string
		text string
		want []fontRun
	}{
		{
			name: "pure english",
			text: "PURCHASE ORDER 2026-11-29",
			want: []fontRun{{family: fontNotoSans, text: "PURCHASE ORDER 2026-11-29"}},
		},
		{
			name: "pure thai keeps spaces and hyphens sticky",
			text: "บริษัท ตัวอย่าง-สมมุติ จำกัด",
			want: []fontRun{{family: fontNotoSansThai, text: "บริษัท ตัวอย่าง-สมมุติ จำกัด"}},
		},
		{
			name: "leading hyphen with numbers uses NotoSans",
			text: "-10.70",
			want: []fontRun{{family: fontNotoSans, text: "-10.70"}},
		},
		{
			name: "leading hyphen with thai uses NotoSansThai",
			text: "- หมายเหตุ",
			want: []fontRun{{family: fontNotoSansThai, text: "- หมายเหตุ"}},
		},
		{
			name: "page alias stays single NotoSans run",
			text: "Page 1 of {nb}",
			want: []fontRun{{family: fontNotoSans, text: "Page 1 of {nb}"}},
		},
		{
			name: "footer bullet stays in NotoSans",
			text: "Sales document • THB • Expected net",
			want: []fontRun{{family: fontNotoSans, text: "Sales document • THB • Expected net"}},
		},
		{
			name: "mixed thai and english switches cleanly",
			text: "ใบแจ้งหนี้ / INVOICE",
			want: []fontRun{
				{family: fontNotoSansThai, text: "ใบแจ้งหนี้ "},
				{family: fontNotoSans, text: "/ INVOICE"},
			},
		},
		{
			name: "baht symbol uses NotoSansThai then digits use NotoSans",
			text: "฿1,234.56",
			want: []fontRun{
				{family: fontNotoSansThai, text: "฿"},
				{family: fontNotoSans, text: "1,234.56"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := fonts.splitRuns(tc.text, "")
			if len(got) != len(tc.want) {
				t.Fatalf("splitRuns(%q) = %+v, want %+v", tc.text, got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("run[%d] = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}
