package compiler

import (
	"fmt"
	"sort"
	"strings"
)

// outlineFunctionSequences replaces repeated function prologue/epilogue
// instruction blocks with calls/jumps to shared outlined helpers.
//
// A repeated prologue is outlined as a function entered with "jal t3, helper"
// and returning with "jr t3". A repeated shared epilogue (already ending in
// ret) is tail-jumped with "j helper", since the outlined helper restores the
// original ra and returns directly to the function's caller. This mirrors the
// prologue/epilogue outlining clang -Oz performs for size.
func outlineFunctionSequences(code string) string {
	lines := strings.Split(code, "\n")
	type site struct {
		kind       string // "pro" or "epi"
		start, end int    // marker line indices (exclusive content start/end)
		content    string
	}
	var sites []site
	// Parse marker pairs. Markers are emitted as comment lines around the
	// exact prologue/epilogue instruction block.
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		var kind, endMarker string
		switch t {
		case "# __RV_PRO_BEGIN":
			kind, endMarker = "pro", "# __RV_PRO_END"
		case "# __RV_EPI_BEGIN":
			kind, endMarker = "epi", "# __RV_EPI_END"
		default:
			continue
		}
		j := i + 1
		for j < len(lines) && strings.TrimSpace(lines[j]) != endMarker {
			j++
		}
		if j >= len(lines) {
			continue
		}
		content := strings.Join(lines[i+1:j], "\n")
		if strings.TrimSpace(content) != "" {
			sites = append(sites, site{kind: kind, start: i, end: j, content: content})
		}
		i = j
	}
	if len(sites) < 2 {
		return stripOutlineMarkers(code)
	}
	// Group sites by exact block text (separately for prologue/epilogue).
	type groupInfo struct {
		kind    string
		content string
		sites   []site
	}
	groups := map[string]*groupInfo{}
	var order []string
	for _, s := range sites {
		key := s.kind + "\n" + s.content
		g := groups[key]
		if g == nil {
			g = &groupInfo{kind: s.kind, content: s.content}
			groups[key] = g
			order = append(order, key)
		}
		g.sites = append(g.sites, s)
	}
	// Decide which groups are profitable. Estimate instruction bytes with the
	// same conservative RV32C helper used for layout selection.
	labelFor := map[string]string{}
	var helpers strings.Builder
	helperSeq := 0
	contentBytes := func(kind, content string) int {
		units := estimateBodyBytesLegacy(content)
		b := (units + 9) / 10
		if b == 0 {
			b = 1
		}
		return b
	}
	for _, key := range order {
		g := groups[key]
		n := len(g.sites)
		if n < 2 {
			continue
		}
		l := contentBytes(g.kind, g.content)
		savings := 0
		if g.kind == "pro" {
			// Cost: helper L + jr t3 (2), each site jal t3 (4).
			savings = n*l - (l + 2 + 4*n)
		} else {
			// Conservative: helper L, each site jump costs up to 4 bytes.
			savings = n*l - (l + 4*n)
		}
		if savings < 4 {
			continue
		}
		label := fmt.Sprintf(".Lrvout_%s%d", g.kind, helperSeq)
		helperSeq++
		labelFor[key] = label
		fmt.Fprintf(&helpers, "\t.section .text.rvout.pro%d,\"ax\",@progbits\n", helperSeq-1)
		helpers.WriteString("\t.p2align 1\n")
		helpers.WriteString(label + ":\n")
		helpers.WriteString(g.content)
		if !strings.HasSuffix(g.content, "\n") {
			helpers.WriteString("\n")
		}
		if g.kind == "pro" {
			helpers.WriteString("\tjr t3\n")
		}
	}
	if len(labelFor) == 0 {
		return stripOutlineMarkers(code)
	}
	siteKey := func(s site) string { return s.kind + "\n" + s.content }
	// Build output replacing marker pairs that belong to outlined groups.
	var out strings.Builder
	i := 0
	for i < len(lines) {
		line := lines[i]
		found := false
		for _, s := range sites {
			if i != s.start {
				continue
			}
			found = true
			key := siteKey(s)
			if label := labelFor[key]; label != "" {
				if s.kind == "pro" {
					out.WriteString("\tjal t3, " + label)
				} else {
					out.WriteString("\tj " + label)
				}
				out.WriteByte('\n')
			} else {
				out.WriteString(lines[i])
				out.WriteByte('\n')
				if s.end > s.start+1 {
					out.WriteString(strings.Join(lines[s.start+1:s.end], "\n"))
					out.WriteByte('\n')
				}
				out.WriteString(lines[s.end])
				out.WriteByte('\n')
			}
			i = s.end + 1
			break
		}
		if found {
			continue
		}
		// Drop any stray marker lines.
		t := strings.TrimSpace(line)
		if t == "# __RV_PRO_BEGIN" || t == "# __RV_PRO_END" ||
			t == "# __RV_EPI_BEGIN" || t == "# __RV_EPI_END" {
			i++
			continue
		}
		out.WriteString(line)
		out.WriteByte('\n')
		i++
	}
	res := strings.TrimSuffix(out.String(), "\n")
	if helpers.Len() > 0 {
		res += "\n" + helpers.String()
	}
	return res
}

func stripOutlineMarkers(code string) string {
	lines := strings.Split(code, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == "# __RV_PRO_BEGIN" || t == "# __RV_PRO_END" ||
			t == "# __RV_EPI_BEGIN" || t == "# __RV_EPI_END" {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// outlineRepeatedStraightLine finds repeated straight-line instruction
// sequences (outside the prologue/epilogue helpers already outlined) and
// replaces them with calls to shared helpers. The link register is t3, which
// is reserved as scratch by the RV32 backend; sequences mentioning t3,
// control flow or labels are never candidates so that t3 is not live through
// the outlined body and the helper can return with jr t3.
func outlineRepeatedStraightLine(code string) string {
	lines := strings.Split(code, "\n")
	// Mark lines belonging to already-outlined prologue/epilogue helpers.
	inBoundaryHelper := false
	isInst := func(line string) bool {
		if !strings.HasPrefix(line, "\t") {
			return false
		}
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "#") {
			return false
		}
		return true
	}
	stopOps := map[string]bool{
		"jal": true, "call": true, "tailcall": true, "j": true, "ret": true, "jr": true,
		"beq": true, "bne": true, "blt": true, "bge": true, "bltu": true, "bgeu": true,
		"beqz": true, "bnez": true, "bltz": true, "bgez": true, "blez": true, "bgtz": true,
		"jalr": true,
	}
	eligible := make([]bool, len(lines))
	// A segment is a straight-line region between labels/directives/control
	// flow. If any instruction in the segment mentions t3, discard the entire
	// segment as a candidate: t3 is used as the outlined helper link register
	// and codegen occasionally has a t3 definition use across intervening
	// instructions (e.g. large array base offsets).
	var seg []int
	tainted := false
	flushSeg := func() {
		if len(seg) > 0 && !tainted {
			for _, idx := range seg {
				eligible[idx] = true
			}
		}
		seg = seg[:0]
		tainted = false
	}
	for i, line := range lines {
		if !strings.HasPrefix(line, "\t") {
			s := strings.TrimSpace(line)
			if strings.HasSuffix(s, ":") && strings.HasPrefix(s, ".Lrvout_") {
				inBoundaryHelper = true
			}
			if inBoundaryHelper || !isInst(line) {
				flushSeg()
				continue
			}
		}
		if inBoundaryHelper || !isInst(line) {
			flushSeg()
			continue
		}
		s := strings.TrimSpace(line)
		op := strings.Fields(s)[0]
		if stopOps[op] {
			flushSeg()
			continue
		}
		if strings.Contains(s, "t3") {
			tainted = true
		}
		seg = append(seg, i)
	}
	flushSeg()
	// Build runs of consecutive eligible lines.
	type run struct{ idx []int }
	var runs []run
	for i := 0; i < len(lines); {
		if !eligible[i] {
			i++
			continue
		}
		var r run
		for i < len(lines) && eligible[i] {
			r.idx = append(r.idx, i)
			i++
		}
		runs = append(runs, r)
	}
	if len(runs) == 0 {
		return code
	}
	const maxL = 24
	used := make([]bool, len(lines))
	type chosenRange struct {
		start, end int
		label      string
	}
	rangeOf := map[int]chosenRange{}
	type cand struct {
		key   string
		len   int
		locs  [][2]int
		score int
	}
	all := map[string]*cand{}
	for L := 3; L <= maxL; L++ {
		for ri, r := range runs {
			for off := 0; off+L <= len(r.idx); off++ {
				ok := true
				for k := 0; k < L; k++ {
					if used[r.idx[off+k]] {
						ok = false
						break
					}
				}
				if !ok {
					continue
				}
				patLines := make([]string, L)
				for k := 0; k < L; k++ {
					patLines[k] = lines[r.idx[off+k]]
				}
				key := strings.Join(patLines, "\n")
				c := all[key]
				if c == nil {
					c = &cand{key: key, len: L}
					all[key] = c
				}
				c.locs = append(c.locs, [2]int{ri, off})
			}
		}
	}
	var cands []*cand
	for _, c := range all {
		if len(c.locs) < 2 {
			continue
		}
		save := (len(c.locs)-1)*2*c.len - 2 - 4*len(c.locs)
		if save >= 4 {
			c.score = save
			cands = append(cands, c)
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		if cands[i].len != cands[j].len {
			return cands[i].len > cands[j].len
		}
		return cands[i].key < cands[j].key
	})
	var helpers strings.Builder
	seqNo := 0
	for _, c := range cands {
		var avail [][2]int
		for _, loc := range c.locs {
			r := runs[loc[0]]
			start := loc[1]
			ok := true
			for k := 0; k < c.len; k++ {
				if used[r.idx[start+k]] {
					ok = false
					break
				}
			}
			if ok {
				avail = append(avail, loc)
			}
		}
		if len(avail) < 2 {
			continue
		}
		save := (len(avail)-1)*2*c.len - 2 - 4*len(avail)
		if save < 4 {
			continue
		}
		label := fmt.Sprintf(".Loutseq%d", seqNo)
		seqNo++
		fmt.Fprintf(&helpers, "\t.section .text.rvout.seq%d,\"ax\",@progbits\n", seqNo-1)
		helpers.WriteString("\t.p2align 1\n")
		helpers.WriteString(label + ":\n")
		helpers.WriteString(c.key + "\n")
		helpers.WriteString("\tjr t3\n")
		for _, loc := range avail {
			r := runs[loc[0]]
			start := r.idx[loc[1]]
			end := r.idx[loc[1]+c.len-1]
			for k := 0; k < c.len; k++ {
				used[r.idx[loc[1]+k]] = true
			}
			rangeOf[start] = chosenRange{start: start, end: end, label: label}
		}
	}
	if len(rangeOf) == 0 {
		return code
	}
	var out strings.Builder
	for i := 0; i < len(lines); {
		if r, ok := rangeOf[i]; ok {
			out.WriteString("\tjal t3, " + r.label + "\n")
			i = r.end + 1
			continue
		}
		out.WriteString(lines[i])
		out.WriteByte('\n')
		i++
	}
	res := strings.TrimSuffix(out.String(), "\n")
	if helpers.Len() > 0 {
		res += "\n" + helpers.String()
	}
	return res
}

// outlineRepeatedTails extracts repeated straight-line tails ending in an
// unconditional jump or ret. Because the outlined helper is entered with a
// tail jump (j helper), no link register is needed and the helper ends with
// the original jump/ret.
func outlineRepeatedTails(code string) string {
	lines := strings.Split(code, "\n")
	isInst := func(line string) bool {
		if !strings.HasPrefix(line, "\t") {
			return false
		}
		s := strings.TrimSpace(line)
		return s != "" && !strings.HasPrefix(s, ".") && !strings.HasPrefix(s, "#")
	}
	stopOps := map[string]bool{
		"jal": true, "call": true, "tailcall": true, "j": true, "ret": true, "jr": true,
		"beq": true, "bne": true, "blt": true, "bge": true, "bltu": true, "bgeu": true,
		"beqz": true, "bnez": true, "bltz": true, "bgez": true, "blez": true, "bgtz": true,
		"jalr": true,
	}
	const maxTail = 8
	type cand struct {
		key   string
		len   int
		locs  [][2]int // start,end inclusive source line indices
		score int
	}
	all := map[string]*cand{}
	for i, line := range lines {
		if !isInst(line) {
			continue
		}
		s := strings.TrimSpace(line)
		op := strings.Fields(s)[0]
		if op != "j" && op != "ret" {
			continue
		}
		// Collect up to maxTail instructions immediately preceding this tail.
		minStart := i
		for k := 0; k < maxTail && i-k-1 >= 0; k++ {
			prev := lines[i-k-1]
			if !isInst(prev) {
				break
			}
			pop := strings.Fields(strings.TrimSpace(prev))[0]
			if stopOps[pop] {
				break
			}
			minStart = i - k - 1
		}
		for start := minStart; start <= i; start++ {
			// Ensure every line in [start,i] is a regular instruction except
			// the final terminator.
			ok := true
			for j := start; j < i; j++ {
				if !isInst(lines[j]) {
					ok = false
					break
				}
				opj := strings.Fields(strings.TrimSpace(lines[j]))[0]
				if stopOps[opj] {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			L := i - start + 1
			if L < 2 {
				continue
			}
			pat := strings.Join(lines[start:i+1], "\n")
			c := all[pat]
			if c == nil {
				c = &cand{key: pat, len: L}
				all[pat] = c
			}
			c.locs = append(c.locs, [2]int{start, i})
		}
	}
	var cands []*cand
	for _, c := range all {
		if len(c.locs) < 2 {
			continue
		}
		// Lower bound: each line >= 2 bytes; replacement j helper <= 4 bytes.
		save := (len(c.locs)-1)*2*c.len - 4*len(c.locs)
		if save >= 4 {
			c.score = save
			cands = append(cands, c)
		}
	}
	if len(cands) == 0 {
		return code
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		if cands[i].len != cands[j].len {
			return cands[i].len > cands[j].len
		}
		return cands[i].key < cands[j].key
	})
	used := make([]bool, len(lines))
	type rep struct {
		start, end int
		label      string
	}
	repl := map[int]rep{}
	var helpers strings.Builder
	seq := 0
	for _, c := range cands {
		var avail [][2]int
		for _, loc := range c.locs {
			ok := true
			for k := loc[0]; k <= loc[1]; k++ {
				if used[k] {
					ok = false
					break
				}
			}
			if ok {
				avail = append(avail, loc)
			}
		}
		if len(avail) < 2 {
			continue
		}
		save := (len(avail)-1)*2*c.len - 4*len(avail)
		if save < 4 {
			continue
		}
		label := fmt.Sprintf(".Louttail%d", seq)
		seq++
		fmt.Fprintf(&helpers, "\t.section .text.rvout.tail%d,\"ax\",@progbits\n", seq-1)
		helpers.WriteString("\t.p2align 1\n")
		helpers.WriteString(label + ":\n")
		helpers.WriteString(c.key + "\n")
		for _, loc := range avail {
			for k := loc[0]; k <= loc[1]; k++ {
				used[k] = true
			}
			repl[loc[0]] = rep{start: loc[0], end: loc[1], label: label}
		}
	}
	if len(repl) == 0 {
		return code
	}
	var out strings.Builder
	for i := 0; i < len(lines); {
		if r, ok := repl[i]; ok {
			out.WriteString("\tj " + r.label + "\n")
			i = r.end + 1
			continue
		}
		out.WriteString(lines[i])
		out.WriteByte('\n')
		i++
	}
	res := strings.TrimSuffix(out.String(), "\n")
	res += "\n" + helpers.String()
	return res
}
