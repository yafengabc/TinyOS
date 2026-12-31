// Package as is goc32's own assembler.  It reads the small GNU-as subset
// native32 emits (plus the three hand-written .S files in the TinyOS tree) and
// produces an obj.Object.  There is no ELF, no clang, and no external
// assembler in the path.
//
// The subset is deliberately closed: RV32IM + the pseudo-instructions in
// native32/rv32.go, and Thumb-1/Thumb-2 as emitted by native32/arm.go.  An
// instruction the emitters do not produce is a bug here, not a feature
// request - the error says so with a file:line.
package as

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"toscc/internal/obj"
)

// Arch selects the instruction set and the encodings.
type Arch int

const (
	RV32   Arch = iota
	Thumb1      // ARMv6-M: 16-bit Thumb only
	Thumb2      // ARMv7-M / ARMv8-M: Thumb plus a handful of 32-bit forms
)

// Opt is the assembler's input.
type Opt struct {
	Arch Arch
	File string
	RVC  bool // allow RV32C compressed encodings (targets with C extension)
	Zba  bool // allow RV32 Zba address-generation instructions
	Zbb  bool // allow RV32 Zbb bit-manipulation instructions
	Zbs  bool // allow RV32 Zbs single-bit instructions
	Zcb  bool // allow RV32 Zcb compressed bit/byte instructions
	Zcmp bool // allow RV32 Zcmp push/pop register-list instructions
}

// Assemble turns assembly text into one object.  It runs the usual two passes
// and repeats them while a long branch has to grow from 16 to 32 bits; each
// pass is cheap and the number of widenings is tiny.
func Assemble(src []byte, opt Opt) (*obj.Object, error) {
	lines, err := prepare(string(src))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", opt.File, err)
	}
	widen := map[int]bool{}
	short := map[int]bool{}
	for attempt := 0; attempt < 1024; attempt++ {
		a := &asm{
			arch: opt.Arch, file: opt.File, lines: lines, widen: widen, short: short,
			rvc: opt.RVC, optRVC: opt.RVC,
			zba: opt.Zba, zbb: opt.Zbb, zbs: opt.Zbs, zcb: opt.Zcb, zcmp: opt.Zcmp,
		}
		retry := false
		if err := a.pass(true); err != nil {
			if err != errRelaxRetry {
				return nil, err
			}
			retry = true
		}
		if !retry {
			if err := a.pass(false); err != nil {
				if err != errRelaxRetry {
					return nil, err
				}
				// A branch or compressed jump changed size during the emit
				// pass; symbol offsets computed by the sizing pass are now
				// stale for everything after it.  Stop immediately, update
				// the relaxation maps, and resize from scratch.
				retry = true
			}
		}
		if !retry && len(a.needWiden) == 0 && len(a.needShort) == 0 && len(a.needUnshort) == 0 {
			return a.obj, nil
		}
		if !retry && opt.Arch == Thumb1 && len(a.needWiden) > 0 {
			return nil, fmt.Errorf("%s: branch out of Thumb-1 range (the M0+ has no 32-bit B): line %d",
				opt.File, a.needWiden[0])
		}
		changed := false
		for _, n := range a.needWiden {
			if !widen[n] {
				widen[n] = true
				changed = true
			}
		}
		for _, n := range a.needShort {
			if !short[n] {
				short[n] = true
				changed = true
			}
		}
		for _, n := range a.needUnshort {
			if short[n] {
				delete(short, n)
				changed = true
			}
		}
		if !changed {
			return nil, fmt.Errorf("%s: branch relaxation did not converge", opt.File)
		}
	}
	return nil, fmt.Errorf("%s: branch relaxation did not converge", opt.File)
}

var errRelaxRetry = fmt.Errorf("relax retry")

type srcLine struct {
	n     int    // source line, 1-based
	label string // label defined on this line, if any
	text  string // instruction or directive with the label removed
}

var (
	labelRe   = regexp.MustCompile(`^([A-Za-z_.$][A-Za-z0-9_.$]*):\s*(.*)$`)
	numDefRe  = regexp.MustCompile(`^\s*([0-9]+):`)
	numRefRe  = regexp.MustCompile(`\b([0-9]+)([fb])\b`)
	directive = regexp.MustCompile(`^\.[A-Za-z0-9]`)
)

// prepare strips comments, renames numeric labels (1:, 1b, 1f), and splits
// labels off their lines.  Numeric labels are local to the file and only a
// handful of them exist (soft-float's tie comparisons), so renaming them up
// front keeps the rest of the assembler free of a special addressing mode.
func prepare(src string) ([]srcLine, error) {
	raw := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")

	// First pass: assign every numeric label a unique name, remembering the
	// line it appears on.
	names := map[int]string{}
	defs := map[string][]int{}
	for i, line := range raw {
		if m := numDefRe.FindStringSubmatch(line); m != nil {
			name := fmt.Sprintf(".Lnum%s_%d", m[1], i)
			names[i] = name
			defs[m[1]] = append(defs[m[1]], i)
		}
	}

	var out []srcLine
	inBlock := false
	for i, rawLine := range raw {
		line := rawLine
		// Block comments, including the multi-line ones in crt0*.S.
		for {
			if inBlock {
				j := strings.Index(line, "*/")
				if j < 0 {
					line = ""
					break
				}
				line = line[j+2:]
				inBlock = false
				continue
			}
			j := strings.Index(line, "/*")
			if j < 0 {
				break
			}
			k := strings.Index(line[j:], "*/")
			if k < 0 {
				line = line[:j]
				inBlock = true
				break
			}
			line = line[:j] + line[j+k+2:]
		}
		if j := strings.Index(line, "//"); j >= 0 {
			line = line[:j]
		}
		line = strings.TrimRight(line, " \t")

		if i < len(raw) && names[i] != "" {
			// Replace the numeric definition with its unique name.
			line = strings.Replace(line, strings.TrimSpace(strings.SplitN(line, ":", 2)[0])+":", names[i]+":", 1)
		}
		// Replace 1b/1f references.  A `b` suffix means the closest previous
		// definition, `f` the closest following one; both are resolved against
		// the line the reference is on.
		line = numRefRe.ReplaceAllStringFunc(line, func(s string) string {
			m := numRefRe.FindStringSubmatch(s)
			digit := m[1]
			list := defs[digit]
			if len(list) == 0 {
				return s
			}
			if m[2] == "b" {
				best := -1
				for _, d := range list {
					if d <= i {
						best = d
					}
				}
				if best >= 0 {
					return names[best]
				}
				return s
			}
			for _, d := range list {
				if d > i {
					return names[d]
				}
			}
			return s
		})

		// ARM's comment character.  Directives keep their @progbits / %note
		// suffixes, so only strip it from instruction lines.
		trimmed := strings.TrimSpace(line)
		label := ""
		text := trimmed

		// A label may be followed by an instruction on the same line.  Split
		// it off and recommit the remainder.  Directives never contain a ':'
		// in this subset, so the colon is what tells them apart.
		for {
			if text == "" {
				break
			}
			m := labelRe.FindStringSubmatch(text)
			if m == nil {
				break
			}
			label = m[1]
			text = strings.TrimSpace(m[2])
			break
		}
		if label == "" && !strings.HasPrefix(text, ".") {
			if j := strings.Index(text, "@"); j >= 0 {
				text = strings.TrimSpace(text[:j])
			}
			// RISC-V assembly uses # for comments; ARM immediates use #immm
			// directly, so only strip when # starts a comment word.
			if j := strings.Index(text, "# "); j >= 0 {
				text = strings.TrimSpace(text[:j])
			}
		}
		out = append(out, srcLine{n: i + 1, label: label, text: text})
	}
	return out, nil
}

type asm struct {
	arch                     Arch
	file                     string
	rvc                      bool
	optRVC                   bool
	zba, zbb, zbs, zcb, zcmp bool
	lines                    []srcLine

	secStack []*obj.Sec
	optStack []bool
	hiRelocs map[*obj.Sec]map[int]int

	obj  *obj.Object
	cur  *obj.Sec
	off  int
	offs map[*obj.Sec]int

	global    map[string]bool
	funcs     map[string]bool
	thumbNext bool
	emit      bool

	widen       map[int]bool
	needWiden   []int
	short       map[int]bool
	needShort   []int
	needUnshort []int
	line        int
}

// requestShort asks the outer layout loop to retry this instruction with the
// compressed RVC encoding.  Only forward targets need it; backward targets can
// be sized immediately.
func (a *asm) requestShort() {
	if a.emit && !a.short[a.line] {
		a.needShort = append(a.needShort, a.line)
	}
}

// requestUnshort asks the layout loop to drop a previously chosen 16-bit
// jump/branch encoding when later growth pushed its target out of RVC range.
func (a *asm) requestUnshort() {
	if a.short[a.line] {
		a.needUnshort = append(a.needUnshort, a.line)
	}
}

// encodeInsn dispatches to the instruction set selected at startup.
func (a *asm) encodeInsn(text string, off int, sizeOnly bool) ([]byte, bool, error) {
	if a.arch == RV32 {
		return a.rv32Insn(text, off, sizeOnly)
	}
	return a.thumbInsn(text, off, sizeOnly)
}

func (a *asm) errf(format string, args ...interface{}) error {
	return fmt.Errorf("%s:%d: %s", a.file, a.line, fmt.Sprintf(format, args...))
}

func (a *asm) pass(define bool) error {
	if define {
		a.obj = obj.New(a.file)
		a.global = map[string]bool{}
		a.funcs = map[string]bool{}
	} else {
		// Keep the symbols and sections from the sizing pass; only their
		// contents and relocations are produced now.
		for _, s := range a.obj.Secs {
			s.Data = nil
			s.Relocs = nil
		}
	}
	a.offs = map[*obj.Sec]int{}
	a.emit = !define
	a.thumbNext = false
	a.cur = nil
	a.off = 0
	a.secStack = nil
	a.optStack = nil
	a.rvc = a.optRVC
	a.hiRelocs = map[*obj.Sec]map[int]int{}

	for _, l := range a.lines {
		a.line = l.n
		if l.label != "" && define {
			if err := a.define(l.label); err != nil {
				return err
			}
		}
		if l.label != "" && !define {
			// Keep track of which symbol a .thumb_func applies to in this pass
			// as well: nothing is defined here, but the flag must not leak into
			// the next label's attributes.
		}
		text := strings.TrimSpace(l.text)
		if text == "" {
			continue
		}
		if directive.MatchString(text) {
			if err := a.doDirective(text, define); err != nil {
				return err
			}
			continue
		}
		if a.cur == nil {
			return a.errf("instruction outside any section: %s", text)
		}
		data, widen, err := a.encodeInsn(text, a.off, define)
		if err != nil {
			return err
		}
		if widen && !a.widen[a.line] {
			a.needWiden = append(a.needWiden, a.line)
			if !define {
				return errRelaxRetry
			}
		}
		if !define {
			a.put(data)
		}
		a.advance(len(data))
	}
	if a.cur != nil {
		a.finishSec()
	}
	return nil
}

func (a *asm) define(name string) error {
	if a.cur == nil {
		return a.errf("label %s outside any section", name)
	}
	s := a.obj.Sym(name)
	if s.Sec != nil {
		return a.errf("duplicate label %s", name)
	}
	fn := a.funcs[name]
	if a.arch != RV32 && a.thumbNext {
		fn = true
	}
	s.Sec = a.cur
	s.Value = a.off
	s.Global = a.global[name]
	s.Func = fn
	a.thumbNext = false
	return nil
}

func (a *asm) setSec(name string, flags, typ uint32, align int) {
	for _, s := range a.obj.Secs {
		if s.Name == name {
			a.switchSec(s)
			return
		}
	}
	a.switchSec(a.obj.Sec(name, flags, typ, align))
}

func (a *asm) switchSec(s *obj.Sec) {
	if a.cur != nil {
		a.finishSec()
	}
	a.cur = s
	if a.emit && s.Type != obj.SHT_NOBITS {
		a.off = len(s.Data)
	} else {
		a.off = a.offs[s]
	}
	if a.emit && s.Type != obj.SHT_NOBITS && len(s.Data) < a.off {
		s.Data = append(s.Data, make([]byte, a.off-len(s.Data))...)
	}
}

func (a *asm) finishSec() {
	if a.cur == nil {
		return
	}
	if a.emit && a.cur.Type != obj.SHT_NOBITS {
		a.off = len(a.cur.Data)
	}
	a.offs[a.cur] = a.off
	if a.off > a.cur.Size {
		a.cur.Size = a.off
	}
}

func (a *asm) advance(n int) { a.off += n }

func (a *asm) put(b []byte) {
	if a.cur == nil || len(b) == 0 {
		return
	}
	if a.cur.Type == obj.SHT_NOBITS {
		return
	}
	if len(a.cur.Data) < a.off {
		a.cur.Data = append(a.cur.Data, make([]byte, a.off-len(a.cur.Data))...)
	}
	a.cur.Data = append(a.cur.Data, b...)
}

func (a *asm) addReloc(k obj.RelKind, off int, sym string, add int64) {
	if !a.emit || a.cur == nil {
		return
	}
	a.cur.Relocs = append(a.cur.Relocs, obj.Reloc{Off: off, Kind: k, Sym: sym, Addend: add})
}

func (a *asm) addReloc2(k obj.RelKind, off int, sym, sym2 string, add int64) {
	if !a.emit || a.cur == nil {
		return
	}
	a.cur.Relocs = append(a.cur.Relocs, obj.Reloc{Off: off, Kind: k, Sym: sym, Sym2: sym2, Addend: add})
}

// addPCRelHi records an auipc %pcrel_hi(S+A) relocation and remembers its
// index in the current section so a later %pcrel_lo(label) can bind to it.
func (a *asm) addPCRelHi(off int, sym string, add int64) {
	if !a.emit || a.cur == nil {
		return
	}
	sec := a.cur
	idx := len(sec.Relocs)
	sec.Relocs = append(sec.Relocs, obj.Reloc{Off: off, Off2: -1, Kind: obj.RVPCRelHi, Sym: sym, Addend: add})
	m := a.hiRelocs[sec]
	if m == nil {
		m = map[int]int{}
		a.hiRelocs[sec] = m
	}
	m[off] = idx
}

// attachPCRelLo binds the instruction at loOff to the %pcrel_hi auipc whose
// label is hiLabel.  The hi label is defined immediately before the auipc.
func (a *asm) attachPCRelLo(hiLabel string, loOff int) error {
	if !a.emit {
		return nil
	}
	s, ok := a.obj.Syms[hiLabel]
	if !ok || s.Sec == nil {
		return a.errf("%%pcrel_lo refers to undefined label %q", hiLabel)
	}
	if s.Sec != a.cur {
		return a.errf("%%pcrel_lo label %q is in another section", hiLabel)
	}
	m := a.hiRelocs[s.Sec]
	idx, ok := m[s.Value]
	if !ok || idx < 0 || idx >= len(s.Sec.Relocs) || s.Sec.Relocs[idx].Kind != obj.RVPCRelHi {
		return a.errf("%%pcrel_lo label %q does not name an auipc %%pcrel_hi", hiLabel)
	}
	s.Sec.Relocs[idx].Off2 = loOff
	return nil
}

// doDirective handles the directives the emitters and the hand-written .S
// files use.  Unsupported ones are an error rather than being ignored: a
// silently dropped .section would put code in the wrong place, and a silently
// dropped .zero would corrupt every following offset.
func (a *asm) doDirective(text string, define bool) error {
	fields := strings.Fields(text)
	d := fields[0]
	rest := strings.TrimSpace(strings.TrimPrefix(text, d))

	switch d {
	case ".text":
		al := 4
		if a.optRVC {
			al = 2
		}
		a.setSec(".text", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, al)
	case ".data":
		a.setSec(".data", obj.SHF_ALLOC|obj.SHF_WRITE, obj.SHT_PROGBITS, 4)
	case ".bss":
		a.setSec(".bss", obj.SHF_ALLOC|obj.SHF_WRITE, obj.SHT_NOBITS, 4)
	case ".section":
		return a.sectionDirective(rest)
	case ".pushsection":
		a.secStack = append(a.secStack, a.cur)
		return a.sectionDirective(rest)
	case ".popsection":
		if len(a.secStack) == 0 {
			return a.errf(".popsection without .pushsection")
		}
		saved := a.secStack[len(a.secStack)-1]
		a.secStack = a.secStack[:len(a.secStack)-1]
		if saved == nil {
			if a.cur != nil {
				a.finishSec()
			}
			a.cur = nil
			a.off = 0
		} else {
			a.switchSec(saved)
		}
	case ".option":
		for _, opt := range strings.Fields(strings.ReplaceAll(rest, ",", " ")) {
			switch opt {
			case "push":
				a.optStack = append(a.optStack, a.rvc)
			case "pop":
				if len(a.optStack) == 0 {
					return a.errf(".option pop without .option push")
				}
				a.rvc = a.optStack[len(a.optStack)-1]
				a.optStack = a.optStack[:len(a.optStack)-1]
			case "rvc":
				a.rvc = true
			case "norvc":
				a.rvc = false
			case "relax", "norelax", "pic", "nopic":
				// Accepted for compatibility; this assembler always relaxes
				// through the linker and has no other PIC mode.
			default:
				return a.errf("unsupported .option %q", opt)
			}
		}
	case ".balign", ".p2align", ".align":
		arg, _ := cutField(rest, ',')
		n, err := strconv.Atoi(strings.TrimSpace(arg))
		if err != nil {
			return a.errf("bad %s operand %q", d, rest)
		}
		if d == ".p2align" {
			n = 1 << n
		}
		if n < 1 {
			n = 1
		}
		pad := (n - a.off%n) % n
		if a.cur != nil && n > a.cur.Align {
			a.cur.Align = n
		}
		if a.emit {
			fill := make([]byte, pad)
			if a.cur != nil && a.cur.Flags&obj.SHF_EXECINSTR != 0 && pad > 0 {
				if a.rvc {
					for i := 0; i+1 < pad; i += 2 {
						fill[i], fill[i+1] = 0x01, 0x00 // c.nop
					}
				} else {
					for i := 0; i+3 < pad; i += 4 {
						fill[i], fill[i+1], fill[i+2], fill[i+3] = 0x13, 0x00, 0x00, 0x00 // nop
					}
				}
			}
			a.put(fill)
		}
		a.advance(pad)
	case ".globl", ".global":
		for _, name := range strings.Fields(strings.ReplaceAll(rest, ",", " ")) {
			a.global[name] = true
		}
	case ".type":
		name, tail := cutField(rest, ',')
		name = strings.TrimSpace(name)
		if strings.Contains(tail, "function") {
			a.funcs[name] = true
		}
	case ".thumb_func":
		a.thumbNext = true
	case ".size", ".syntax", ".thumb", ".arm", ".ltorg", ".cpu", ".arch",
		".fpu", ".eabi_attribute", ".file", ".ident", ".code":
		// No effect on the bytes this assembler emits.
	case ".rvtblword":
		for _, v := range strings.Split(rest, ",") {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			e, err := parseExpr(v)
			if err != nil {
				return a.errf("%s: %v", d, err)
			}
			if !e.hasSym {
				return a.errf(".rvtblword needs a symbol")
			}
			a.addReloc(obj.RVTblOff, a.off, e.sym, e.add)
			if a.emit {
				a.put([]byte{0, 0})
			}
			a.advance(2)
		}
	case ".tbhword":
		for _, v := range strings.Split(rest, ",") {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			e, err := parseExpr(v)
			if err != nil {
				return a.errf("%s: %v", d, err)
			}
			if !e.hasSym {
				return a.errf(".tbhword needs a symbol")
			}
			a.addReloc(obj.ARMTBH, a.off, e.sym, e.add)
			if a.emit {
				a.put([]byte{0, 0})
			}
			a.advance(2)
		}
	case ".byte", ".hword", ".short", ".2byte", ".word", ".long", ".zero", ".space":
		vals := strings.Split(rest, ",")
		for _, v := range vals {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			if d == ".zero" || d == ".space" {
				n, err := strconv.Atoi(v)
				if err != nil {
					return a.errf("bad %s operand %q", d, v)
				}
				if a.emit {
					a.put(make([]byte, n))
				}
				a.advance(n)
				continue
			}
			size := 4
			switch d {
			case ".byte":
				size = 1
			case ".hword", ".short", ".2byte":
				size = 2
			}
			if s1, s2, add, ok, derr := parseTwoSym(v); ok {
				if size != 2 && size != 4 {
					return a.errf("%s cannot hold a symbol difference", d)
				}
				if derr != nil {
					return a.errf("%s: %v", d, derr)
				}
				kind := obj.RV16Diff
				if size == 4 {
					kind = obj.RV32Diff
				}
				a.addReloc2(kind, a.off, s1, s2, add)
				if a.emit {
					a.put(make([]byte, size))
				}
				a.advance(size)
				continue
			}
			e, err := parseExpr(v)
			if err != nil {
				return a.errf("%s: %v", d, err)
			}
			if e.hasSym {
				if size != 4 {
					return a.errf("%s with a symbol needs four bytes", d)
				}
				a.addReloc(obj.Abs32, a.off, e.sym, e.add)
				if a.emit {
					a.put(u32(uint32(e.add)))
				}
			} else if a.emit {
				switch size {
				case 1:
					a.put([]byte{byte(e.val)})
				case 2:
					a.put([]byte{byte(e.val), byte(e.val >> 8)})
				default:
					a.put(u32(uint32(e.val)))
				}
			}
			a.advance(size)
		}
	default:
		return a.errf("unsupported directive %s", d)
	}
	return nil
}

func (a *asm) sectionDirective(rest string) error {
	name, rest2 := cutField(rest, ',')
	name = strings.TrimSpace(name)
	if name == "" {
		return a.errf("bad section directive")
	}
	flags := uint32(0)
	typ := uint32(obj.SHT_PROGBITS)
	fl, rest3 := cutField(rest2, ',')
	fl = strings.Trim(strings.TrimSpace(fl), `"`)
	if strings.Contains(fl, "a") {
		flags |= obj.SHF_ALLOC
	}
	if strings.Contains(fl, "w") {
		flags |= obj.SHF_WRITE
	}
	if strings.Contains(fl, "x") {
		flags |= obj.SHF_EXECINSTR
	}
	t := strings.TrimSpace(rest3)
	t = strings.TrimPrefix(t, "%")
	t = strings.TrimPrefix(t, "@")
	switch t {
	case "nobits":
		typ = obj.SHT_NOBITS
	case "note":
		typ = obj.SHT_NOTE
	}
	align := 1
	if flags&obj.SHF_EXECINSTR != 0 {
		align = 4
		if a.optRVC {
			align = 2
		}
	}
	a.setSec(name, flags, typ, align)
	return nil
}

func isSymStartByte(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '.' || c == '$'
}

func isSymByte(c byte) bool {
	return isSymStartByte(c) || c >= '0' && c <= '9'
}

// parseTwoSym recognises "sym1-sym2" with an optional trailing numeric addend,
// the PC-relative table form toscc emits.  ok is false for ordinary single
// symbol expressions and plain numbers, which parseExpr handles.
func parseTwoSym(s string) (sym1, sym2 string, add int64, ok bool, err error) {
	s = strings.TrimSpace(s)
	if s == "" || !isSymStartByte(s[0]) {
		return "", "", 0, false, nil
	}
	i := 0
	for i < len(s) && isSymByte(s[i]) {
		i++
	}
	if i >= len(s) {
		return "", "", 0, false, nil
	}
	op := s[i]
	if op != '-' && op != '+' {
		return "", "", 0, false, fmt.Errorf("bad expression %q", s)
	}
	left := s[:i]
	rest := strings.TrimSpace(s[i+1:])
	if rest == "" || !isSymStartByte(rest[0]) {
		return "", "", 0, false, nil
	}
	j := 0
	for j < len(rest) && isSymByte(rest[j]) {
		j++
	}
	if j >= len(rest) {
		if op == '-' {
			return left, rest, 0, true, nil
		}
		return "", "", 0, false, nil
	}
	// Only A-B+n / A-B-n is meaningful; A+B by itself is not a difference.
	if op != '-' {
		return "", "", 0, false, nil
	}
	right := rest[:j]
	tail := strings.TrimSpace(rest[j:])
	n, nerr := strconv.ParseInt(tail, 0, 64)
	if nerr != nil {
		return "", "", 0, true, fmt.Errorf("bad expression %q", s)
	}
	return left, right, n, true, nil
}

func cutField(s string, sep byte) (string, string) {
	i := strings.IndexByte(s, sep)
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+1:]
}

// expr is a .word operand: a symbol with an optional addend, or a number.
type expr struct {
	sym    string
	add    int64
	hasSym bool
	val    uint64
}

func parseExpr(s string) (expr, error) {
	var e expr
	s = strings.TrimSpace(s)
	if s == "" {
		return e, fmt.Errorf("empty expression")
	}
	// Find a +/- that is not the leading sign.
	cut := -1
	for i := 1; i < len(s); i++ {
		if s[i] == '+' || s[i] == '-' {
			cut = i
			break
		}
	}
	name := s
	add := ""
	if cut >= 0 {
		name, add = s[:cut], s[cut:]
	}
	if name[0] >= '0' && name[0] <= '9' || name[0] == '-' && len(name) > 1 {
		v, err := strconv.ParseInt(name, 0, 64)
		if err != nil {
			u, uerr := strconv.ParseUint(strings.TrimPrefix(name, "+"), 0, 64)
			if uerr != nil {
				return e, fmt.Errorf("bad number %q", name)
			}
			e.val = u
		} else {
			e.val = uint64(v)
		}
		if add != "" {
			n, err := strconv.ParseInt(add, 0, 64)
			if err != nil {
				return e, fmt.Errorf("bad addend %q", add)
			}
			e.val = uint64(int64(e.val) + n)
		}
		return e, nil
	}
	if !isSymName(name) {
		return e, fmt.Errorf("bad expression %q", s)
	}
	e.hasSym = true
	e.sym = name
	if add != "" {
		n, err := strconv.ParseInt(add, 0, 64)
		if err != nil {
			return e, fmt.Errorf("bad addend %q", add)
		}
		e.add = n
	}
	return e, nil
}

func isSymName(s string) bool {
	if s == "" {
		return false
	}
	c := s[0]
	if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '.' || c == '$') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c = s[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
			c == '_' || c == '.' || c == '$') {
			return false
		}
	}
	return true
}

func u16(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }

func u32(v uint32) []byte {
	return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}
}

// splitOps splits an operand list on commas that are not inside [] or {}.
func splitOps(s string) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[', '{':
			depth++
		case ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if rest := strings.TrimSpace(s[start:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

// lookup resolves a label for an instruction.  In the sizing pass there are no
// targets yet, so callers get same=true and a zero address and must not range
// check.
func (a *asm) lookup(name string) (addr int, same, ok bool) {
	if !a.emit {
		return 0, true, true
	}
	s, ok := a.obj.Syms[name]
	if !ok || s.Sec == nil {
		return 0, false, false
	}
	return s.Value, s.Sec == a.cur, true
}

// branchTarget returns the byte offset from the end of the instruction
// (PC-relative base for Thumb) to a label, or a relocation when the target is
// in another section.
func (a *asm) branchTarget(name string, pcBase int) (int, bool) {
	addr, same, ok := a.lookup(name)
	if !ok {
		return 0, false
	}
	if !same {
		return 0, false
	}
	return addr - pcBase, true
}
