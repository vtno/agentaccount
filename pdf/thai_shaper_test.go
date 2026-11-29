package pdf

import "testing"

func TestThaiShaperMatchesHarfBuzz(t *testing.T) {
	fonts, err := loadFontRegistry()
	if err != nil {
		t.Fatalf("loadFontRegistry: %v", err)
	}

	type wantGlyph struct {
		xAdv int
		xOff int
		yOff int
		pua  bool
	}
	tests := []struct {
		name  string
		bold  bool
		input string
		want  []wantGlyph
	}{
		{
			name:  "invoice header bold ใบแจ้งหนี้",
			bold:  true,
			input: "ใบแจ้งหนี้",
			want: []wantGlyph{
				{xAdv: 331},                             // ใ
				{xAdv: 634},                             // บ
				{xAdv: 635},                             // แ
				{xAdv: 559},                             // จ
				{xAdv: 0, xOff: 6, yOff: 0},             // ้
				{xAdv: 571},                             // ง
				{xAdv: 622},                             // ห
				{xAdv: 646},                             // น
				{xAdv: 0, xOff: -2, yOff: 4},            // ี
				{xAdv: 0, xOff: -2, yOff: 4, pua: true}, // ้.small
			},
		},
		{
			name:  "tall stem vowel+tone ปี่ regular",
			bold:  false,
			input: "ปี่",
			want: []wantGlyph{
				{xAdv: 605},                               // ป
				{xAdv: 0, xOff: 0, yOff: 0, pua: true},    // ี.narrow
				{xAdv: 0, xOff: -138, yOff: 0, pua: true}, // ่.small
			},
		},
		{
			name:  "short above vowel+tone กิ้ regular",
			bold:  false,
			input: "กิ้",
			want: []wantGlyph{
				{xAdv: 600},                               // ก
				{xAdv: 0, xOff: -2, yOff: 0},              // ิ
				{xAdv: 0, xOff: -2, yOff: -59, pua: true}, // ้.small
			},
		},
		{
			name:  "sara am with tone น้ำ regular",
			bold:  false,
			input: "น้ำ",
			want: []wantGlyph{
				{xAdv: 613},                              // น
				{xAdv: 0, xOff: 0, yOff: 0},              // ํ
				{xAdv: 0, xOff: -29, yOff: 0, pua: true}, // ้.small
				{xAdv: 406},                              // า
			},
		},
		{
			name:  "kerning and marks ค่าใช้จ่าย regular",
			bold:  false,
			input: "ค่าใช้จ่าย",
			want: []wantGlyph{
				{xAdv: 614},                   // ค
				{xAdv: 0, xOff: -3, yOff: 0},  // ่
				{xAdv: 406},                   // า
				{xAdv: 277},                   // ใ (kerned before ช)
				{xAdv: 550},                   // ช
				{xAdv: 0, xOff: 16, yOff: -2}, // ้
				{xAdv: 532},                   // จ
				{xAdv: 0, xOff: 9, yOff: 0},   // ่
				{xAdv: 406},                   // า
				{xAdv: 594},                   // ย
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			style := ""
			if tc.bold {
				style = "B"
			}
			shaper := fonts.thaiShaper(style)
			got := shaper.shape(tc.input)
			var flat []shapedGlyph
			for _, cl := range got.clusters {
				flat = append(flat, cl.glyphs...)
			}
			if len(flat) != len(tc.want) {
				t.Fatalf("glyph count = %d, want %d: %+v", len(flat), len(tc.want), flat)
			}
			for i, w := range tc.want {
				g := flat[i]
				if g.xAdvance != w.xAdv || g.xOffset != w.xOff || g.yOffset != w.yOff {
					t.Errorf("glyph[%d] = (xAdv=%d xOff=%d yOff=%d), want (xAdv=%d xOff=%d yOff=%d)",
						i, g.xAdvance, g.xOffset, g.yOffset, w.xAdv, w.xOff, w.yOff)
				}
				isPUA := g.runeVal >= 0xE000 && g.runeVal <= 0xF8FF
				if isPUA != w.pua {
					t.Errorf("glyph[%d] rune=%U isPUA=%t, want %t", i, g.runeVal, isPUA, w.pua)
				}
			}
		})
	}
}
