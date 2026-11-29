package pdf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

type thaiShaper struct {
	cmap           map[rune]uint16
	glyphToUnicode map[uint16]string
	puaForGID      map[uint16]rune
	puaToUnicode   map[rune]string
	hmtxAdvance    []int
	numGlyphs      int
	extendedTTF    []byte
	glyphClass     map[uint16]uint16
	markSets       []map[uint16]bool
	gsubLookups    []gsubLookup
	gsubOrder      []int
	gposLookups    []gposLookup
	gposOrder      []int
}

type shapedGlyph struct {
	gid         uint16
	runeVal     rune
	xAdvance    int
	hmtxAdvance int
	xOffset     int
	yOffset     int
}

type shapedCluster struct {
	origText        string
	needsActualText bool
	glyphs          []shapedGlyph
}

type shapedRun struct {
	rawRunes        string
	totalAdvance    int
	clusters        []shapedCluster
	needsPDFRewrite bool
}

func newThaiShaper(ttf []byte) (*thaiShaper, error) {
	tables, err := parseTTFTables(ttf)
	if err != nil {
		return nil, err
	}
	for _, req := range []string{"head", "hhea", "maxp", "cmap", "hmtx", "GDEF", "GSUB", "GPOS"} {
		if _, ok := tables[req]; !ok {
			return nil, fmt.Errorf("missing Thai OpenType table %q", req)
		}
	}

	head := tables["head"]
	hhea := tables["hhea"]
	maxp := tables["maxp"]
	if head.length < 20 || hhea.length < 36 || maxp.length < 6 {
		return nil, errors.New("truncated font header tables")
	}
	unitsPerEm := int(binary.BigEndian.Uint16(ttf[head.offset+18 : head.offset+20]))
	numHMetrics := int(binary.BigEndian.Uint16(ttf[hhea.offset+34 : hhea.offset+36]))
	numGlyphs := int(binary.BigEndian.Uint16(ttf[maxp.offset+4 : maxp.offset+6]))
	if unitsPerEm == 0 || numHMetrics == 0 || numGlyphs == 0 {
		return nil, errors.New("invalid font header counts")
	}

	hmtxTbl := tables["hmtx"]
	if hmtxTbl.length < numHMetrics*4 {
		return nil, errors.New("truncated hmtx table")
	}
	scale := 1000.0 / float64(unitsPerEm)
	hmtxAdvance := make([]int, numGlyphs)
	lastAdv := int(binary.BigEndian.Uint16(ttf[hmtxTbl.offset+(numHMetrics-1)*4 : hmtxTbl.offset+(numHMetrics-1)*4+2]))
	for gid := 0; gid < numGlyphs; gid++ {
		raw := lastAdv
		if gid < numHMetrics {
			raw = int(binary.BigEndian.Uint16(ttf[hmtxTbl.offset+gid*4 : hmtxTbl.offset+gid*4+2]))
		}
		hmtxAdvance[gid] = int(float64(raw)*scale + 0.5)
	}

	cmapTbl := tables["cmap"]
	runeToGID, err := parseCMAPFormat4(ttf[cmapTbl.offset : cmapTbl.offset+cmapTbl.length])
	if err != nil {
		return nil, err
	}

	s := &thaiShaper{
		cmap:           runeToGID,
		glyphToUnicode: make(map[uint16]string, len(runeToGID)),
		puaForGID:      make(map[uint16]rune),
		puaToUnicode:   make(map[rune]string),
		hmtxAdvance:    hmtxAdvance,
		numGlyphs:      numGlyphs,
	}
	for r, gid := range runeToGID {
		if gid != 0 {
			if _, exists := s.glyphToUnicode[gid]; !exists {
				s.glyphToUnicode[gid] = string(r)
			}
		}
	}

	gdefTbl := tables["GDEF"]
	if err := s.parseGDEF(ttf[gdefTbl.offset : gdefTbl.offset+gdefTbl.length]); err != nil {
		return nil, err
	}
	gsubTbl := tables["GSUB"]
	if err := s.parseGSUB(ttf[gsubTbl.offset : gsubTbl.offset+gsubTbl.length]); err != nil {
		return nil, err
	}
	gposTbl := tables["GPOS"]
	if err := s.parseGPOS(ttf[gposTbl.offset : gposTbl.offset+gposTbl.length]); err != nil {
		return nil, err
	}

	s.derivePUAMappings()
	s.extendedTTF, err = buildExtendedCMAPTTF(ttf, tables["cmap"], s.cmap, s.puaForGID)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *thaiShaper) derivePUAMappings() {
	// Derive canonical Unicode strings for unmapped GIDs via GSUB rules.
	unmapped := make(map[uint16]string)
	// First pass: ligatures from mapped glyphs (e.g. ฤๅ, ฦๅ).
	for _, idx := range s.gsubOrder {
		l := s.gsubLookups[idx]
		if l.ltype == 4 {
			for _, sub := range l.ligatures {
				for firstGID, sets := range sub {
					for _, lig := range sets {
						if _, mapped := s.glyphToUnicode[lig.ligature]; mapped {
							continue
						}
						if base, ok := s.glyphToUnicode[firstGID]; ok {
							var b strings.Builder
							b.WriteString(base)
							valid := true
							for _, comp := range lig.components {
								if u, ok := s.glyphToUnicode[comp]; ok {
									b.WriteString(u)
								} else {
									valid = false
									break
								}
							}
							if valid {
								unmapped[lig.ligature] = b.String()
							}
						}
					}
				}
			}
		}
	}
	// Iteratively propagate SingleSubst targets from known Unicode strings.
	for pass := 0; pass < 4; pass++ {
		changed := false
		for _, l := range s.gsubLookups {
			if l.ltype != 1 {
				continue
			}
			for _, sub := range l.single {
				for src, dst := range sub {
					if _, mapped := s.glyphToUnicode[dst]; mapped {
						continue
					}
					if _, exists := unmapped[dst]; exists {
						continue
					}
					if u, ok := s.glyphToUnicode[src]; ok {
						unmapped[dst] = u
						changed = true
					} else if u, ok := unmapped[src]; ok {
						unmapped[dst] = u
						changed = true
					}
				}
			}
		}
		if !changed {
			break
		}
	}

	gids := make([]int, 0, len(unmapped))
	for gid := range unmapped {
		gids = append(gids, int(gid))
	}
	sort.Ints(gids)
	nextPUA := rune(0xE000)
	for _, g := range gids {
		gid := uint16(g)
		pua := nextPUA
		nextPUA++
		s.puaForGID[gid] = pua
		s.puaToUnicode[pua] = unmapped[gid]
	}
}

func (s *thaiShaper) runeForGID(gid uint16) rune {
	if pua, ok := s.puaForGID[gid]; ok {
		return pua
	}
	if u, ok := s.glyphToUnicode[gid]; ok {
		r, _ := utf8.DecodeRuneInString(u)
		return r
	}
	return '\uFFFD'
}

type thaiClusterSpan struct {
	origText        string
	runes           []rune
	needsActualText bool
}

func splitThaiClusters(text string) []thaiClusterSpan {
	runes := []rune(text)
	var clusters []thaiClusterSpan
	for i := 0; i < len(runes); {
		start := i
		r := runes[i]
		i++
		if isThaiBaseOrConsonant(r) {
			for i < len(runes) && isThaiCombiningOrAm(runes[i]) {
				i++
			}
		}
		orig := string(runes[start:i])
		spanRunes := append([]rune(nil), runes[start:i]...)
		needsActual := false
		for k, ch := range spanRunes {
			if ch == '\u0E33' {
				needsActual = true
				if k > 1 && isThaiUpperOrToneMark(spanRunes[k-1]) {
					markStart := k - 1
					for markStart > 1 && isThaiUpperOrToneMark(spanRunes[markStart-1]) {
						markStart--
					}
					marks := append([]rune(nil), spanRunes[markStart:k]...)
					reordered := append([]rune(nil), spanRunes[:markStart]...)
					reordered = append(reordered, '\u0E4D')
					reordered = append(reordered, marks...)
					reordered = append(reordered, '\u0E32')
					reordered = append(reordered, spanRunes[k+1:]...)
					spanRunes = reordered
				} else {
					reordered := append([]rune(nil), spanRunes[:k]...)
					reordered = append(reordered, '\u0E4D', '\u0E32')
					reordered = append(reordered, spanRunes[k+1:]...)
					spanRunes = reordered
				}
				break
			}
		}
		if (r == '\u0E24' || r == '\u0E26') && i < len(runes) && runes[i] == '\u0E45' {
			spanRunes = append(spanRunes, runes[i])
			i++
			orig = string(runes[start:i])
			needsActual = true
		}
		clusters = append(clusters, thaiClusterSpan{
			origText:        orig,
			runes:           spanRunes,
			needsActualText: needsActual,
		})
	}
	return clusters
}

func (s *thaiShaper) shape(text string) shapedRun {
	if text == "" {
		return shapedRun{}
	}
	clusters := splitThaiClusters(text)
	type glyphSlot struct {
		gid        uint16
		clusterIdx int
	}
	slots := make([]glyphSlot, 0, len(text))
	for ci, cl := range clusters {
		for _, r := range cl.runes {
			gid := s.cmap[r]
			slots = append(slots, glyphSlot{gid: gid, clusterIdx: ci})
		}
	}

	// Run GSUB (ccmp + liga).
	for _, lookupIdx := range s.gsubOrder {
		l := s.gsubLookups[lookupIdx]
		gids := make([]uint16, len(slots))
		cidxs := make([]int, len(slots))
		for i, sl := range slots {
			gids[i] = sl.gid
			cidxs[i] = sl.clusterIdx
		}
		outGIDs, outCIdxs := s.applyGSUBLookup(l, gids, cidxs)
		slots = make([]glyphSlot, len(outGIDs))
		for i := range outGIDs {
			slots[i] = glyphSlot{gid: outGIDs[i], clusterIdx: outCIdxs[i]}
		}
	}

	// Initialize glyph positions from hmtx.
	pos := make([]shapedGlyph, len(slots))
	for i, sl := range slots {
		adv := 0
		if int(sl.gid) < len(s.hmtxAdvance) {
			adv = s.hmtxAdvance[sl.gid]
		}
		pos[i] = shapedGlyph{
			gid:         sl.gid,
			runeVal:     s.runeForGID(sl.gid),
			xAdvance:    adv,
			hmtxAdvance: adv,
		}
	}

	// Run GPOS (mark, dist, kern, mkmk).
	gids := make([]uint16, len(slots))
	for i, sl := range slots {
		gids[i] = sl.gid
	}
	for _, lookupIdx := range s.gposOrder {
		s.applyGPOSLookup(s.gposLookups[lookupIdx], gids, pos)
	}

	// Group shaped glyphs back into clusters.
	out := shapedRun{
		clusters: make([]shapedCluster, len(clusters)),
	}
	for i, cl := range clusters {
		out.clusters[i] = shapedCluster{
			origText:        cl.origText,
			needsActualText: cl.needsActualText,
		}
		if cl.needsActualText {
			out.needsPDFRewrite = true
		}
	}
	var rawBuf strings.Builder
	for i, g := range pos {
		ci := slots[i].clusterIdx
		out.clusters[ci].glyphs = append(out.clusters[ci].glyphs, g)
		rawBuf.WriteRune(g.runeVal)
		out.totalAdvance += g.xAdvance
		if g.xOffset != 0 || g.yOffset != 0 || g.xAdvance != g.hmtxAdvance {
			out.needsPDFRewrite = true
		}
	}
	for i := range out.clusters {
		markCount := 0
		for _, g := range out.clusters[i].glyphs {
			if g.xAdvance == 0 {
				markCount++
			}
		}
		// Multi-mark clusters (e.g. ชื่, นี้) can place upper marks left of vowel marks,
		// causing PDF text extractors to reorder marks by visual x coordinate.
		if markCount >= 2 {
			out.clusters[i].needsActualText = true
			out.needsPDFRewrite = true
		}
	}
	out.rawRunes = rawBuf.String()
	return out
}

func isThaiBaseOrConsonant(r rune) bool {
	return (r >= '\u0E01' && r <= '\u0E2E') || r == '\u0E2F'
}

func isThaiCombiningOrAm(r rune) bool {
	return r == '\u0E31' || r == '\u0E33' || (r >= '\u0E34' && r <= '\u0E3A') || (r >= '\u0E47' && r <= '\u0E4E') || r == '\u0331'
}

func isThaiUpperOrToneMark(r rune) bool {
	return r == '\u0E31' || (r >= '\u0E34' && r <= '\u0E37') || (r >= '\u0E47' && r <= '\u0E4E')
}

// --- OpenType GDEF / GSUB / GPOS parsing & execution ---

func (s *thaiShaper) isSkipped(gid, flag, markSet uint16) bool {
	cls := s.glyphClass[gid]
	if flag&0x0008 != 0 && cls == 3 {
		return true
	}
	if flag&0x0010 != 0 && cls == 3 {
		if int(markSet) < len(s.markSets) && !s.markSets[markSet][gid] {
			return true
		}
	}
	return false
}

func (s *thaiShaper) parseGDEF(data []byte) error {
	s.glyphClass = make(map[uint16]uint16)
	if len(data) < 12 {
		return errors.New("truncated GDEF")
	}
	ver := binary.BigEndian.Uint32(data[0:4])
	gclassOff := int(binary.BigEndian.Uint16(data[4:6]))
	if gclassOff > 0 {
		cls, err := parseClassDef(data, gclassOff)
		if err != nil {
			return err
		}
		s.glyphClass = cls
	}
	if ver >= 0x00010002 && len(data) >= 14 {
		msetsOff := int(binary.BigEndian.Uint16(data[12:14]))
		if msetsOff > 0 && msetsOff+4 <= len(data) {
			count := int(binary.BigEndian.Uint16(data[msetsOff+2 : msetsOff+4]))
			if msetsOff+4+4*count <= len(data) {
				s.markSets = make([]map[uint16]bool, count)
				for i := 0; i < count; i++ {
					covOff := msetsOff + int(binary.BigEndian.Uint32(data[msetsOff+4+4*i:msetsOff+8+4*i]))
					cov, err := parseCoverageSet(data, covOff)
					if err != nil {
						return err
					}
					s.markSets[i] = cov
				}
			}
		}
	}
	return nil
}

type gsubLigature struct {
	components []uint16
	ligature   uint16
}

type gsubContextRule struct {
	input   []uint16
	records [][2]uint16
}

type gsubChainSubtable struct {
	backtrack []map[uint16]bool
	input     []map[uint16]bool
	lookahead []map[uint16]bool
	records   [][2]uint16
}

type gsubLookup struct {
	ltype     uint16
	flag      uint16
	markSet   uint16
	single    []map[uint16]uint16
	multiple  []map[uint16][]uint16
	ligatures []map[uint16][]gsubLigature
	context   []map[uint16][]gsubContextRule
	chain     []gsubChainSubtable
}

func (s *thaiShaper) parseGSUB(data []byte) error {
	if len(data) < 10 {
		return errors.New("truncated GSUB")
	}
	featOff := int(binary.BigEndian.Uint16(data[6:8]))
	lookupOff := int(binary.BigEndian.Uint16(data[8:10]))

	selected, err := parseFeatureLookups(data, featOff, map[string]bool{"ccmp": true, "liga": true})
	if err != nil {
		return err
	}
	s.gsubOrder = selected

	if lookupOff+2 > len(data) {
		return errors.New("truncated GSUB lookup list")
	}
	count := int(binary.BigEndian.Uint16(data[lookupOff : lookupOff+2]))
	s.gsubLookups = make([]gsubLookup, count)
	for i := 0; i < count; i++ {
		loff := lookupOff + int(binary.BigEndian.Uint16(data[lookupOff+2+2*i:lookupOff+4+2*i]))
		if loff+6 > len(data) {
			return errors.New("truncated GSUB lookup")
		}
		l := gsubLookup{
			ltype: binary.BigEndian.Uint16(data[loff : loff+2]),
			flag:  binary.BigEndian.Uint16(data[loff+2 : loff+4]),
		}
		scnt := int(binary.BigEndian.Uint16(data[loff+4 : loff+6]))
		if l.flag&0x0010 != 0 && loff+6+2*scnt+2 <= len(data) {
			l.markSet = binary.BigEndian.Uint16(data[loff+6+2*scnt : loff+8+2*scnt])
		}
		for j := 0; j < scnt; j++ {
			soff := loff + int(binary.BigEndian.Uint16(data[loff+6+2*j:loff+8+2*j]))
			if err := parseGSUBSubtable(data, soff, &l); err != nil {
				return err
			}
		}
		s.gsubLookups[i] = l
	}
	return nil
}

func parseGSUBSubtable(data []byte, soff int, l *gsubLookup) error {
	if soff+4 > len(data) {
		return errors.New("truncated GSUB subtable")
	}
	fmtID := binary.BigEndian.Uint16(data[soff : soff+2])
	switch l.ltype {
	case 1:
		cov, err := parseCoverageList(data, soff+int(binary.BigEndian.Uint16(data[soff+2:soff+4])))
		if err != nil {
			return err
		}
		m := make(map[uint16]uint16, len(cov))
		if fmtID == 1 {
			delta := int(int16(binary.BigEndian.Uint16(data[soff+4 : soff+6])))
			for _, g := range cov {
				m[g] = uint16((int(g) + delta) & 0xFFFF)
			}
		} else if fmtID == 2 {
			cnt := int(binary.BigEndian.Uint16(data[soff+4 : soff+6]))
			for k := 0; k < cnt && k < len(cov); k++ {
				m[cov[k]] = binary.BigEndian.Uint16(data[soff+6+2*k : soff+8+2*k])
			}
		}
		l.single = append(l.single, m)
	case 2:
		cov, err := parseCoverageList(data, soff+int(binary.BigEndian.Uint16(data[soff+2:soff+4])))
		if err != nil {
			return err
		}
		cnt := int(binary.BigEndian.Uint16(data[soff+4 : soff+6]))
		m := make(map[uint16][]uint16, cnt)
		for k := 0; k < cnt && k < len(cov); k++ {
			sqOff := soff + int(binary.BigEndian.Uint16(data[soff+6+2*k:soff+8+2*k]))
			gc := int(binary.BigEndian.Uint16(data[sqOff : sqOff+2]))
			seq := make([]uint16, gc)
			for p := 0; p < gc; p++ {
				seq[p] = binary.BigEndian.Uint16(data[sqOff+2+2*p : sqOff+4+2*p])
			}
			m[cov[k]] = seq
		}
		l.multiple = append(l.multiple, m)
	case 4:
		cov, err := parseCoverageList(data, soff+int(binary.BigEndian.Uint16(data[soff+2:soff+4])))
		if err != nil {
			return err
		}
		cnt := int(binary.BigEndian.Uint16(data[soff+4 : soff+6]))
		m := make(map[uint16][]gsubLigature, cnt)
		for k := 0; k < cnt && k < len(cov); k++ {
			lsOff := soff + int(binary.BigEndian.Uint16(data[soff+6+2*k:soff+8+2*k]))
			lcnt := int(binary.BigEndian.Uint16(data[lsOff : lsOff+2]))
			ligs := make([]gsubLigature, 0, lcnt)
			for p := 0; p < lcnt; p++ {
				ligOff := lsOff + int(binary.BigEndian.Uint16(data[lsOff+2+2*p:lsOff+4+2*p]))
				ligGID := binary.BigEndian.Uint16(data[ligOff : ligOff+2])
				ccnt := int(binary.BigEndian.Uint16(data[ligOff+2 : ligOff+4]))
				comps := make([]uint16, max(0, ccnt-1))
				for c := 0; c < len(comps); c++ {
					comps[c] = binary.BigEndian.Uint16(data[ligOff+4+2*c : ligOff+6+2*c])
				}
				ligs = append(ligs, gsubLigature{components: comps, ligature: ligGID})
			}
			m[cov[k]] = ligs
		}
		l.ligatures = append(l.ligatures, m)
	case 5:
		if fmtID == 1 {
			cov, err := parseCoverageList(data, soff+int(binary.BigEndian.Uint16(data[soff+2:soff+4])))
			if err != nil {
				return err
			}
			cnt := int(binary.BigEndian.Uint16(data[soff+4 : soff+6]))
			m := make(map[uint16][]gsubContextRule, cnt)
			for k := 0; k < cnt && k < len(cov); k++ {
				rsOff := soff + int(binary.BigEndian.Uint16(data[soff+6+2*k:soff+8+2*k]))
				rcnt := int(binary.BigEndian.Uint16(data[rsOff : rsOff+2]))
				rules := make([]gsubContextRule, 0, rcnt)
				for p := 0; p < rcnt; p++ {
					rOff := rsOff + int(binary.BigEndian.Uint16(data[rsOff+2+2*p:rsOff+4+2*p]))
					gcnt := int(binary.BigEndian.Uint16(data[rOff : rOff+2]))
					scnt := int(binary.BigEndian.Uint16(data[rOff+2 : rOff+4]))
					inp := make([]uint16, max(0, gcnt-1))
					for g := 0; g < len(inp); g++ {
						inp[g] = binary.BigEndian.Uint16(data[rOff+4+2*g : rOff+6+2*g])
					}
					recs := make([][2]uint16, scnt)
					recBase := rOff + 4 + 2*len(inp)
					for sIdx := 0; sIdx < scnt; sIdx++ {
						recs[sIdx] = [2]uint16{
							binary.BigEndian.Uint16(data[recBase+4*sIdx : recBase+4*sIdx+2]),
							binary.BigEndian.Uint16(data[recBase+4*sIdx+2 : recBase+4*sIdx+4]),
						}
					}
					rules = append(rules, gsubContextRule{input: inp, records: recs})
				}
				m[cov[k]] = rules
			}
			l.context = append(l.context, m)
		}
	case 6:
		if fmtID == 3 {
			chain, err := parseChainFormat3(data, soff)
			if err != nil {
				return err
			}
			l.chain = append(l.chain, chain)
		}
	}
	return nil
}

func (s *thaiShaper) applyGSUBLookup(l gsubLookup, gids []uint16, cidxs []int) ([]uint16, []int) {
	switch l.ltype {
	case 1:
		for i, g := range gids {
			if s.isSkipped(g, l.flag, l.markSet) {
				continue
			}
			for _, sub := range l.single {
				if repl, ok := sub[g]; ok {
					gids[i] = repl
					break
				}
			}
		}
		return gids, cidxs
	case 2:
		outG := make([]uint16, 0, len(gids))
		outC := make([]int, 0, len(cidxs))
		for i, g := range gids {
			replaced := false
			if !s.isSkipped(g, l.flag, l.markSet) {
				for _, sub := range l.multiple {
					if seq, ok := sub[g]; ok {
						for _, sg := range seq {
							outG = append(outG, sg)
							outC = append(outC, cidxs[i])
						}
						replaced = true
						break
					}
				}
			}
			if !replaced {
				outG = append(outG, g)
				outC = append(outC, cidxs[i])
			}
		}
		return outG, outC
	case 4:
		outG := make([]uint16, 0, len(gids))
		outC := make([]int, 0, len(cidxs))
		for i := 0; i < len(gids); {
			matched := false
			if !s.isSkipped(gids[i], l.flag, l.markSet) {
				for _, sub := range l.ligatures {
					if ligs, ok := sub[gids[i]]; ok {
						for _, lig := range ligs {
							positions, ok := s.matchForwardGlyphs(gids, i, lig.components, l.flag, l.markSet)
							if ok {
								outG = append(outG, lig.ligature)
								outC = append(outC, cidxs[i])
								// Skip consumed components (no intervening marks expected for ฤๅ/ฦๅ).
								i = positions[len(positions)-1] + 1
								matched = true
								break
							}
						}
					}
					if matched {
						break
					}
				}
			}
			if !matched {
				outG = append(outG, gids[i])
				outC = append(outC, cidxs[i])
				i++
			}
		}
		return outG, outC
	case 5:
		for i := 0; i < len(gids); i++ {
			if s.isSkipped(gids[i], l.flag, l.markSet) {
				continue
			}
			for _, sub := range l.context {
				if rules, ok := sub[gids[i]]; ok {
					for _, rule := range rules {
						positions, ok := s.matchForwardGlyphs(gids, i, rule.input, l.flag, l.markSet)
						if ok {
							allPos := append([]int{i}, positions...)
							s.applyNestedSubst(allPos, rule.records, gids)
							break
						}
					}
				}
			}
		}
		return gids, cidxs
	case 6:
		for i := 0; i < len(gids); i++ {
			if s.isSkipped(gids[i], l.flag, l.markSet) {
				continue
			}
			for _, sub := range l.chain {
				if positions, ok := s.matchChain(gids, i, sub, l.flag, l.markSet); ok {
					s.applyNestedSubst(positions, sub.records, gids)
					break
				}
			}
		}
		return gids, cidxs
	default:
		return gids, cidxs
	}
}

func (s *thaiShaper) applyNestedSubst(positions []int, records [][2]uint16, gids []uint16) {
	for _, rec := range records {
		seqIdx, lookupIdx := int(rec[0]), int(rec[1])
		if seqIdx >= len(positions) || lookupIdx >= len(s.gsubLookups) {
			continue
		}
		pos := positions[seqIdx]
		nl := s.gsubLookups[lookupIdx]
		if nl.ltype == 1 {
			for _, sub := range nl.single {
				if repl, ok := sub[gids[pos]]; ok {
					gids[pos] = repl
					break
				}
			}
		}
	}
}

func (s *thaiShaper) matchForwardGlyphs(gids []uint16, start int, expected []uint16, flag, markSet uint16) ([]int, bool) {
	positions := make([]int, 0, len(expected))
	cur := start
	for _, want := range expected {
		cur++
		for cur < len(gids) && s.isSkipped(gids[cur], flag, markSet) {
			cur++
		}
		if cur >= len(gids) || gids[cur] != want {
			return nil, false
		}
		positions = append(positions, cur)
	}
	return positions, true
}

func (s *thaiShaper) matchChain(gids []uint16, start int, sub gsubChainSubtable, flag, markSet uint16) ([]int, bool) {
	if len(sub.input) == 0 || !sub.input[0][gids[start]] {
		return nil, false
	}
	positions := []int{start}
	cur := start
	for k := 1; k < len(sub.input); k++ {
		cur++
		for cur < len(gids) && s.isSkipped(gids[cur], flag, markSet) {
			cur++
		}
		if cur >= len(gids) || !sub.input[k][gids[cur]] {
			return nil, false
		}
		positions = append(positions, cur)
	}
	// Backtrack: sub.backtrack[0] is immediately before input[0], backtrack[1] before that, etc.
	bCur := start
	for k := 0; k < len(sub.backtrack); k++ {
		bCur--
		for bCur >= 0 && s.isSkipped(gids[bCur], flag, markSet) {
			bCur--
		}
		if bCur < 0 || !sub.backtrack[k][gids[bCur]] {
			return nil, false
		}
	}
	// Lookahead: sub.lookahead[0] follows last input glyph.
	lCur := cur
	for k := 0; k < len(sub.lookahead); k++ {
		lCur++
		for lCur < len(gids) && s.isSkipped(gids[lCur], flag, markSet) {
			lCur++
		}
		if lCur >= len(gids) || !sub.lookahead[k][gids[lCur]] {
			return nil, false
		}
	}
	return positions, true
}

type gposValue struct {
	xPlacement int
	yPlacement int
	xAdvance   int
	yAdvance   int
}

type gposAnchor struct {
	x int
	y int
}

type gposMarkRecord struct {
	class  int
	anchor gposAnchor
}

type gposMarkBaseSubtable struct {
	markCov    map[uint16]int
	baseCov    map[uint16]int
	marks      []gposMarkRecord
	baseMatrix [][]gposAnchor
}

type gposPairPosSubtable struct {
	pairs  map[[2]uint16]gposValue
	class1 map[uint16]uint16
	class2 map[uint16]uint16
	cov    map[uint16]bool
	matrix [][]gposValue
}

type gposLookup struct {
	ltype    uint16
	flag     uint16
	markSet  uint16
	single   []map[uint16]gposValue
	pair     []gposPairPosSubtable
	markBase []gposMarkBaseSubtable
	markMark []gposMarkBaseSubtable
	chain    []gsubChainSubtable
}

func (s *thaiShaper) parseGPOS(data []byte) error {
	if len(data) < 10 {
		return errors.New("truncated GPOS")
	}
	featOff := int(binary.BigEndian.Uint16(data[6:8]))
	lookupOff := int(binary.BigEndian.Uint16(data[8:10]))

	selected, err := parseFeatureLookups(data, featOff, map[string]bool{"dist": true, "kern": true, "mark": true, "mkmk": true})
	if err != nil {
		return err
	}
	s.gposOrder = selected

	if lookupOff+2 > len(data) {
		return errors.New("truncated GPOS lookup list")
	}
	count := int(binary.BigEndian.Uint16(data[lookupOff : lookupOff+2]))
	s.gposLookups = make([]gposLookup, count)
	for i := 0; i < count; i++ {
		loff := lookupOff + int(binary.BigEndian.Uint16(data[lookupOff+2+2*i:lookupOff+4+2*i]))
		if loff+6 > len(data) {
			return errors.New("truncated GPOS lookup")
		}
		l := gposLookup{
			ltype: binary.BigEndian.Uint16(data[loff : loff+2]),
			flag:  binary.BigEndian.Uint16(data[loff+2 : loff+4]),
		}
		scnt := int(binary.BigEndian.Uint16(data[loff+4 : loff+6]))
		if l.flag&0x0010 != 0 && loff+6+2*scnt+2 <= len(data) {
			l.markSet = binary.BigEndian.Uint16(data[loff+6+2*scnt : loff+8+2*scnt])
		}
		for j := 0; j < scnt; j++ {
			soff := loff + int(binary.BigEndian.Uint16(data[loff+6+2*j:loff+8+2*j]))
			if err := parseGPOSSubtable(data, soff, &l); err != nil {
				return err
			}
		}
		s.gposLookups[i] = l
	}
	return nil
}

func parseGPOSSubtable(data []byte, soff int, l *gposLookup) error {
	if soff+4 > len(data) {
		return errors.New("truncated GPOS subtable")
	}
	fmtID := binary.BigEndian.Uint16(data[soff : soff+2])
	switch l.ltype {
	case 1:
		cov, err := parseCoverageList(data, soff+int(binary.BigEndian.Uint16(data[soff+2:soff+4])))
		if err != nil {
			return err
		}
		vf := binary.BigEndian.Uint16(data[soff+4 : soff+6])
		m := make(map[uint16]gposValue, len(cov))
		if fmtID == 1 {
			val, _ := readGPOSValue(data, soff+6, vf)
			for _, g := range cov {
				m[g] = val
			}
		}
		l.single = append(l.single, m)
	case 2:
		covList, err := parseCoverageList(data, soff+int(binary.BigEndian.Uint16(data[soff+2:soff+4])))
		if err != nil {
			return err
		}
		vf1 := binary.BigEndian.Uint16(data[soff+4 : soff+6])
		vf2 := binary.BigEndian.Uint16(data[soff+6 : soff+8])
		vf1Size := gposValueSize(vf1)
		vf2Size := gposValueSize(vf2)
		if fmtID == 1 {
			cnt := int(binary.BigEndian.Uint16(data[soff+8 : soff+10]))
			pairs := make(map[[2]uint16]gposValue)
			for k := 0; k < cnt && k < len(covList); k++ {
				psOff := soff + int(binary.BigEndian.Uint16(data[soff+10+2*k:soff+12+2*k]))
				pCnt := int(binary.BigEndian.Uint16(data[psOff : psOff+2]))
				p := psOff + 2
				recSize := 2 + vf1Size + vf2Size
				for m := 0; m < pCnt; m++ {
					second := binary.BigEndian.Uint16(data[p : p+2])
					v1, _ := readGPOSValue(data, p+2, vf1)
					pairs[[2]uint16{covList[k], second}] = v1
					p += recSize
				}
			}
			l.pair = append(l.pair, gposPairPosSubtable{pairs: pairs})
		} else if fmtID == 2 {
			c1, err := parseClassDef(data, soff+int(binary.BigEndian.Uint16(data[soff+8:soff+10])))
			if err != nil {
				return err
			}
			c2, err := parseClassDef(data, soff+int(binary.BigEndian.Uint16(data[soff+10:soff+12])))
			if err != nil {
				return err
			}
			c1Cnt := int(binary.BigEndian.Uint16(data[soff+12 : soff+14]))
			c2Cnt := int(binary.BigEndian.Uint16(data[soff+14 : soff+16]))
			covSet := make(map[uint16]bool, len(covList))
			for _, g := range covList {
				covSet[g] = true
			}
			matrix := make([][]gposValue, c1Cnt)
			p := soff + 16
			for i := 0; i < c1Cnt; i++ {
				matrix[i] = make([]gposValue, c2Cnt)
				for j := 0; j < c2Cnt; j++ {
					v1, adv := readGPOSValue(data, p, vf1)
					p = adv + vf2Size
					matrix[i][j] = v1
				}
			}
			l.pair = append(l.pair, gposPairPosSubtable{cov: covSet, class1: c1, class2: c2, matrix: matrix})
		}
	case 4, 6:
		markCovList, err := parseCoverageList(data, soff+int(binary.BigEndian.Uint16(data[soff+2:soff+4])))
		if err != nil {
			return err
		}
		baseCovList, err := parseCoverageList(data, soff+int(binary.BigEndian.Uint16(data[soff+4:soff+6])))
		if err != nil {
			return err
		}
		classCount := int(binary.BigEndian.Uint16(data[soff+6 : soff+8]))
		markArrayOff := soff + int(binary.BigEndian.Uint16(data[soff+8:soff+10]))
		baseArrayOff := soff + int(binary.BigEndian.Uint16(data[soff+10:soff+12]))

		markCov := make(map[uint16]int, len(markCovList))
		for idx, g := range markCovList {
			markCov[g] = idx
		}
		baseCov := make(map[uint16]int, len(baseCovList))
		for idx, g := range baseCovList {
			baseCov[g] = idx
		}

		mCnt := int(binary.BigEndian.Uint16(data[markArrayOff : markArrayOff+2]))
		marks := make([]gposMarkRecord, mCnt)
		for k := 0; k < mCnt; k++ {
			cls := int(binary.BigEndian.Uint16(data[markArrayOff+2+4*k : markArrayOff+4+4*k]))
			aOff := markArrayOff + int(binary.BigEndian.Uint16(data[markArrayOff+4+4*k:markArrayOff+6+4*k]))
			marks[k] = gposMarkRecord{class: cls, anchor: readAnchor(data, aOff)}
		}

		bCnt := int(binary.BigEndian.Uint16(data[baseArrayOff : baseArrayOff+2]))
		matrix := make([][]gposAnchor, bCnt)
		for b := 0; b < bCnt; b++ {
			matrix[b] = make([]gposAnchor, classCount)
			for c := 0; c < classCount; c++ {
				recOff := baseArrayOff + 2 + (b*classCount+c)*2
				rel := int(binary.BigEndian.Uint16(data[recOff : recOff+2]))
				if rel > 0 {
					matrix[b][c] = readAnchor(data, baseArrayOff+rel)
				}
			}
		}
		sub := gposMarkBaseSubtable{markCov: markCov, baseCov: baseCov, marks: marks, baseMatrix: matrix}
		if l.ltype == 4 {
			l.markBase = append(l.markBase, sub)
		} else {
			l.markMark = append(l.markMark, sub)
		}
	case 8:
		if fmtID == 3 {
			chain, err := parseChainFormat3(data, soff)
			if err != nil {
				return err
			}
			l.chain = append(l.chain, chain)
		}
	}
	return nil
}

func (s *thaiShaper) applyGPOSLookup(l gposLookup, gids []uint16, pos []shapedGlyph) {
	switch l.ltype {
	case 2:
		for i := 0; i < len(gids); i++ {
			if s.isSkipped(gids[i], l.flag, l.markSet) {
				continue
			}
			j := i + 1
			for j < len(gids) && s.isSkipped(gids[j], l.flag, l.markSet) {
				j++
			}
			if j >= len(gids) {
				continue
			}
			for _, sub := range l.pair {
				if sub.pairs != nil {
					if v, ok := sub.pairs[[2]uint16{gids[i], gids[j]}]; ok {
						pos[i].xAdvance += v.xAdvance
						pos[i].xOffset += v.xPlacement
						pos[i].yOffset += v.yPlacement
						break
					}
				} else if sub.cov[gids[i]] {
					c1 := int(sub.class1[gids[i]])
					c2 := int(sub.class2[gids[j]])
					if c1 < len(sub.matrix) && c2 < len(sub.matrix[c1]) {
						v := sub.matrix[c1][c2]
						if v != (gposValue{}) {
							pos[i].xAdvance += v.xAdvance
							pos[i].xOffset += v.xPlacement
							pos[i].yOffset += v.yPlacement
							break
						}
					}
				}
			}
		}
	case 4:
		for i, g := range gids {
			if s.glyphClass[g] != 3 {
				continue
			}
			// Find preceding base glyph.
			baseIdx := i - 1
			for baseIdx >= 0 && s.glyphClass[gids[baseIdx]] == 3 {
				baseIdx--
			}
			if baseIdx < 0 {
				continue
			}
			for _, sub := range l.markBase {
				mIdx, okM := sub.markCov[g]
				bIdx, okB := sub.baseCov[gids[baseIdx]]
				if !okM || !okB {
					continue
				}
				mr := sub.marks[mIdx]
				if mr.class < len(sub.baseMatrix[bIdx]) {
					ba := sub.baseMatrix[bIdx][mr.class]
					advanceBetween := 0
					for k := baseIdx; k < i; k++ {
						advanceBetween += pos[k].xAdvance
					}
					pos[i].xOffset = (ba.x - mr.anchor.x) - advanceBetween
					pos[i].yOffset = ba.y - mr.anchor.y
					break
				}
			}
		}
	case 6:
		for i, g := range gids {
			if s.glyphClass[g] != 3 {
				continue
			}
			// Find immediately preceding mark within the same base cluster respecting markFilteringSet.
			m1Idx := -1
			for j := i - 1; j >= 0; j-- {
				if s.glyphClass[gids[j]] != 3 {
					break
				}
				if s.isSkipped(gids[j], l.flag, l.markSet) {
					continue
				}
				m1Idx = j
				break
			}
			if m1Idx < 0 {
				continue
			}
			for _, sub := range l.markMark {
				idx2, ok2 := sub.markCov[g]
				idx1, ok1 := sub.baseCov[gids[m1Idx]]
				if !ok1 || !ok2 {
					continue
				}
				mr := sub.marks[idx2]
				if mr.class < len(sub.baseMatrix[idx1]) {
					a1 := sub.baseMatrix[idx1][mr.class]
					advanceBetween := 0
					for k := m1Idx; k < i; k++ {
						advanceBetween += pos[k].xAdvance
					}
					pos[i].xOffset = pos[m1Idx].xOffset + (a1.x - mr.anchor.x) - advanceBetween
					pos[i].yOffset = pos[m1Idx].yOffset + (a1.y - mr.anchor.y)
					break
				}
			}
		}
	case 8:
		for i := 0; i < len(gids); i++ {
			for _, sub := range l.chain {
				if positions, ok := s.matchChain(gids, i, sub, l.flag, l.markSet); ok {
					for _, rec := range sub.records {
						seqIdx, lookupIdx := int(rec[0]), int(rec[1])
						if seqIdx < len(positions) && lookupIdx < len(s.gposLookups) {
							p := positions[seqIdx]
							nl := s.gposLookups[lookupIdx]
							if nl.ltype == 1 {
								for _, single := range nl.single {
									if v, ok := single[gids[p]]; ok {
										pos[p].xOffset += v.xPlacement
										pos[p].yOffset += v.yPlacement
										pos[p].xAdvance += v.xAdvance
										break
									}
								}
							}
						}
					}
					break
				}
			}
		}
	}
}

func readAnchor(data []byte, off int) gposAnchor {
	if off+6 > len(data) {
		return gposAnchor{}
	}
	return gposAnchor{
		x: int(int16(binary.BigEndian.Uint16(data[off+2 : off+4]))),
		y: int(int16(binary.BigEndian.Uint16(data[off+4 : off+6]))),
	}
}

func gposValueSize(vf uint16) int {
	n := 0
	for b := uint16(0); b < 8; b++ {
		if vf&(1<<b) != 0 {
			n += 2
		}
	}
	return n
}

func readGPOSValue(data []byte, off int, vf uint16) (gposValue, int) {
	var v gposValue
	p := off
	readNext := func() int {
		if p+2 > len(data) {
			return 0
		}
		val := int(int16(binary.BigEndian.Uint16(data[p : p+2])))
		p += 2
		return val
	}
	if vf&0x0001 != 0 {
		v.xPlacement = readNext()
	}
	if vf&0x0002 != 0 {
		v.yPlacement = readNext()
	}
	if vf&0x0004 != 0 {
		v.xAdvance = readNext()
	}
	if vf&0x0008 != 0 {
		v.yAdvance = readNext()
	}
	for b := uint16(4); b < 8; b++ {
		if vf&(1<<b) != 0 {
			p += 2
		}
	}
	return v, p
}

func parseFeatureLookups(data []byte, featOff int, wanted map[string]bool) ([]int, error) {
	if featOff+2 > len(data) {
		return nil, errors.New("truncated feature list")
	}
	cnt := int(binary.BigEndian.Uint16(data[featOff : featOff+2]))
	seen := make(map[int]bool)
	for i := 0; i < cnt; i++ {
		rec := featOff + 2 + i*6
		if rec+6 > len(data) {
			return nil, errors.New("truncated feature record")
		}
		tag := string(data[rec : rec+4])
		if !wanted[tag] {
			continue
		}
		foff := featOff + int(binary.BigEndian.Uint16(data[rec+4:rec+6]))
		if foff+4 > len(data) {
			return nil, errors.New("truncated feature table")
		}
		lcnt := int(binary.BigEndian.Uint16(data[foff+2 : foff+4]))
		for k := 0; k < lcnt; k++ {
			idx := int(binary.BigEndian.Uint16(data[foff+4+2*k : foff+6+2*k]))
			seen[idx] = true
		}
	}
	order := make([]int, 0, len(seen))
	for idx := range seen {
		order = append(order, idx)
	}
	sort.Ints(order)
	return order, nil
}

func parseChainFormat3(data []byte, soff int) (gsubChainSubtable, error) {
	var out gsubChainSubtable
	p := soff + 2
	readCovArray := func() ([]map[uint16]bool, error) {
		if p+2 > len(data) {
			return nil, errors.New("truncated chain coverage count")
		}
		cnt := int(binary.BigEndian.Uint16(data[p : p+2]))
		p += 2
		res := make([]map[uint16]bool, cnt)
		for i := 0; i < cnt; i++ {
			covOff := soff + int(binary.BigEndian.Uint16(data[p:p+2]))
			p += 2
			set, err := parseCoverageSet(data, covOff)
			if err != nil {
				return nil, err
			}
			res[i] = set
		}
		return res, nil
	}
	var err error
	if out.backtrack, err = readCovArray(); err != nil {
		return out, err
	}
	if out.input, err = readCovArray(); err != nil {
		return out, err
	}
	if out.lookahead, err = readCovArray(); err != nil {
		return out, err
	}
	if p+2 > len(data) {
		return out, errors.New("truncated chain subst count")
	}
	scnt := int(binary.BigEndian.Uint16(data[p : p+2]))
	p += 2
	out.records = make([][2]uint16, scnt)
	for i := 0; i < scnt; i++ {
		out.records[i] = [2]uint16{
			binary.BigEndian.Uint16(data[p : p+2]),
			binary.BigEndian.Uint16(data[p+2 : p+4]),
		}
		p += 4
	}
	return out, nil
}

func parseCoverageList(data []byte, off int) ([]uint16, error) {
	if off+4 > len(data) {
		return nil, errors.New("truncated coverage table")
	}
	fmtID := binary.BigEndian.Uint16(data[off : off+2])
	cnt := int(binary.BigEndian.Uint16(data[off+2 : off+4]))
	switch fmtID {
	case 1:
		res := make([]uint16, cnt)
		for i := 0; i < cnt; i++ {
			res[i] = binary.BigEndian.Uint16(data[off+4+2*i : off+6+2*i])
		}
		return res, nil
	case 2:
		var res []uint16
		for i := 0; i < cnt; i++ {
			rec := off + 4 + i*6
			startG := binary.BigEndian.Uint16(data[rec : rec+2])
			endG := binary.BigEndian.Uint16(data[rec+2 : rec+4])
			for g := int(startG); g <= int(endG); g++ {
				res = append(res, uint16(g))
			}
		}
		return res, nil
	default:
		return nil, fmt.Errorf("unsupported coverage format %d", fmtID)
	}
}

func parseCoverageSet(data []byte, off int) (map[uint16]bool, error) {
	list, err := parseCoverageList(data, off)
	if err != nil {
		return nil, err
	}
	set := make(map[uint16]bool, len(list))
	for _, g := range list {
		set[g] = true
	}
	return set, nil
}

func parseClassDef(data []byte, off int) (map[uint16]uint16, error) {
	if off+4 > len(data) {
		return nil, errors.New("truncated ClassDef")
	}
	fmtID := binary.BigEndian.Uint16(data[off : off+2])
	out := make(map[uint16]uint16)
	switch fmtID {
	case 1:
		startG := int(binary.BigEndian.Uint16(data[off+2 : off+4]))
		cnt := int(binary.BigEndian.Uint16(data[off+4 : off+6]))
		for i := 0; i < cnt; i++ {
			cls := binary.BigEndian.Uint16(data[off+6+2*i : off+8+2*i])
			if cls != 0 {
				out[uint16(startG+i)] = cls
			}
		}
	case 2:
		cnt := int(binary.BigEndian.Uint16(data[off+2 : off+4]))
		for i := 0; i < cnt; i++ {
			rec := off + 4 + i*6
			startG := int(binary.BigEndian.Uint16(data[rec : rec+2]))
			endG := int(binary.BigEndian.Uint16(data[rec+2 : rec+4]))
			cls := binary.BigEndian.Uint16(data[rec+4 : rec+6])
			if cls != 0 {
				for g := startG; g <= endG; g++ {
					out[uint16(g)] = cls
				}
			}
		}
	default:
		return nil, fmt.Errorf("unsupported ClassDef format %d", fmtID)
	}
	return out, nil
}

func buildExtendedCMAPTTF(orig []byte, _ ttfTable, baseMap map[rune]uint16, puaMap map[uint16]rune) ([]byte, error) {
	combined := make(map[rune]uint16, len(baseMap)+len(puaMap))
	for r, gid := range baseMap {
		combined[r] = gid
	}
	for gid, r := range puaMap {
		combined[r] = gid
	}
	cmapBytes := encodeCMAPFormat4(combined)

	out := append([]byte(nil), orig...)
	for len(out)%4 != 0 {
		out = append(out, 0)
	}
	newOff := len(out)
	out = append(out, cmapBytes...)
	for len(out)%4 != 0 {
		out = append(out, 0)
	}

	numTables := int(binary.BigEndian.Uint16(out[4:6]))
	for i := 0; i < numTables; i++ {
		rec := 12 + i*16
		if string(out[rec:rec+4]) == "cmap" {
			binary.BigEndian.PutUint32(out[rec+4:rec+8], sfntChecksum(cmapBytes))
			binary.BigEndian.PutUint32(out[rec+8:rec+12], uint32(newOff))
			binary.BigEndian.PutUint32(out[rec+12:rec+16], uint32(len(cmapBytes)))
			return out, nil
		}
	}
	return nil, errors.New("cmap table directory entry not found")
}

func encodeCMAPFormat4(mapping map[rune]uint16) []byte {
	type pair struct {
		cp  uint16
		gid uint16
	}
	pairs := make([]pair, 0, len(mapping))
	for r, gid := range mapping {
		if r > 0 && r < 0xFFFF && gid != 0 {
			pairs = append(pairs, pair{cp: uint16(r), gid: gid})
		}
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].cp < pairs[j].cp })

	type seg struct {
		start uint16
		end   uint16
		delta int16
	}
	var segs []seg
	for _, p := range pairs {
		delta := int16(int(p.gid) - int(p.cp))
		if len(segs) > 0 {
			last := &segs[len(segs)-1]
			if p.cp == last.end+1 && delta == last.delta {
				last.end = p.cp
				continue
			}
		}
		segs = append(segs, seg{start: p.cp, end: p.cp, delta: delta})
	}
	segs = append(segs, seg{start: 0xFFFF, end: 0xFFFF, delta: 1})

	segCount := len(segs)
	searchRange := 1
	entrySelector := 0
	for searchRange*2 <= segCount {
		searchRange *= 2
		entrySelector++
	}
	searchRange *= 2
	rangeShift := segCount*2 - searchRange
	subLen := 16 + 8*segCount

	// Header (4) + 1 encoding record (8) + format 4 subtable (subLen)
	buf := make([]byte, 12+subLen)
	binary.BigEndian.PutUint16(buf[0:2], 0)
	binary.BigEndian.PutUint16(buf[2:4], 1)
	binary.BigEndian.PutUint16(buf[4:6], 3) // Microsoft
	binary.BigEndian.PutUint16(buf[6:8], 1) // Unicode BMP
	binary.BigEndian.PutUint32(buf[8:12], 12)

	sub := buf[12:]
	binary.BigEndian.PutUint16(sub[0:2], 4)
	binary.BigEndian.PutUint16(sub[2:4], uint16(subLen))
	binary.BigEndian.PutUint16(sub[4:6], 0)
	binary.BigEndian.PutUint16(sub[6:8], uint16(segCount*2))
	binary.BigEndian.PutUint16(sub[8:10], uint16(searchRange))
	binary.BigEndian.PutUint16(sub[10:12], uint16(entrySelector))
	binary.BigEndian.PutUint16(sub[12:14], uint16(rangeShift))

	endOff := 14
	startOff := 16 + 2*segCount
	deltaOff := 16 + 4*segCount
	for i, s := range segs {
		binary.BigEndian.PutUint16(sub[endOff+2*i:endOff+2*i+2], s.end)
		binary.BigEndian.PutUint16(sub[startOff+2*i:startOff+2*i+2], s.start)
		binary.BigEndian.PutUint16(sub[deltaOff+2*i:deltaOff+2*i+2], uint16(s.delta))
	}
	return buf
}

func sfntChecksum(data []byte) uint32 {
	var sum uint32
	for i := 0; i < len(data); i += 4 {
		var b [4]byte
		copy(b[:], data[i:min(i+4, len(data))])
		sum += binary.BigEndian.Uint32(b[:])
	}
	return sum
}
