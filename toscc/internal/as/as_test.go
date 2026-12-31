package as

import (
	"encoding/binary"
	"strings"
	"testing"

	"toscc/internal/obj"
)

func assemble(t *testing.T, arch Arch, body string) []byte {
	t.Helper()
	src := body
	if arch != RV32 {
		src = ".syntax unified\n.thumb\n" + body
	}
	o, err := Assemble([]byte(src), Opt{Arch: arch, File: "test.s"})
	if err != nil {
		t.Fatalf("%v", err)
	}
	var out []byte
	for _, s := range o.Secs {
		if s.Flags&obj.SHF_ALLOC != 0 && s.Type != obj.SHT_NOBITS {
			// Only the first section carries the instructions under test.
			if len(out) == 0 {
				out = append(out, s.Data...)
			}
		}
	}
	return out
}

func hex(b []byte) string {
	const digits = "0123456789abcdef"
	var sb strings.Builder
	for _, c := range b {
		sb.WriteByte(digits[c>>4])
		sb.WriteByte(digits[c&15])
	}
	return sb.String()
}

func TestRV32Encodings(t *testing.T) {
	cases := []struct{ insn, want string }{
		{"addi sp, sp, -16", "130101ff"},
		{"sw ra, 12(sp)", "23261100"},
		{"lw a0, 0(a1)", "03a50500"},
		{"lbu a0, 3(a1)", "03c53500"},
		{"sw ra, 12(sp)", "23261100"},
		{"ret", "67800000"},
		{"mul a0, a1, a2", "3385c502"},
		{"mulh a0, a1, a2", "3395c502"},
		{"mulhsu a0, a1, a2", "33a5c502"},
		{"mulhu a0, a1, a2", "33b5c502"},
		{"seqz a0, a1", "13b51500"},
		{"ecall", "73000000"},
		// li falls back to lui+addi when the immediate does not fit in 12 bits.
		{"li a0, 0xf800", "3705010013050580"},
	}
	for _, c := range cases {
		got := hex(assemble(t, RV32, "\t.text\n\t"+c.insn+"\n"))
		if got != c.want {
			t.Errorf("%s: got %s want %s", c.insn, got, c.want)
		}
	}
}

func TestRV32SameSectionCallIsJal(t *testing.T) {
	got := hex(assemble(t, RV32, "\t.text\n\t.globl f\nf:\n\tcall f\n\tret\n"))
	if got != "ef00000067800000" {
		t.Fatalf("same-section call = %s, want single JAL", got)
	}
	// Forward same-section call keeps the two-word auipc+jalr form so the
	// sizing and emission passes agree on its size.
	got = hex(assemble(t, RV32, "\t.text\n\t.globl f\nf:\n\tcall later\n\tret\nlater:\n\tret\n"))
	if len(got) != 32 {
		t.Fatalf("forward same-section call size = %d hex digits, want 32:\n%s", len(got), got)
	}
}

func TestRV32WideConditionalBranchRelaxesThroughJal(t *testing.T) {
	// Conditional branches reach only +/-4 KiB; a large function's switch or
	// outer-loop branch must relax to the inverted short branch over a JAL.
	// Forward target: branch sits at 0 and skips 8 bytes, JAL sits at 4.
	body := "\t.text\n\tbeq a0, a1, target\n" + strings.Repeat("\tnop\n", 1100) +
		"target:\n\tret\n"
	out := assemble(t, RV32, body)
	if len(out) != 8+1100*4+4 {
		t.Fatalf("wide branch size = %d, want %d", len(out), 8+1100*4+4)
	}
	if got, want := binary.LittleEndian.Uint32(out[0:4]), encB(8, 11, 10, 1); got != want {
		t.Fatalf("long-branch skip = %#x, want %#x", got, want)
	}
	if got, want := binary.LittleEndian.Uint32(out[4:8]), encJ(1100*4+4, 0); got != want {
		t.Fatalf("long-branch jal = %#x, want %#x", got, want)
	}

	// Backward target far behind the branch.
	body = "\t.text\n\ttarget:\n\tret\n" + strings.Repeat("\tnop\n", 1100) +
		"\tbne a2, a3, target\n"
	out = assemble(t, RV32, body)
	n := len(out)
	if got, want := binary.LittleEndian.Uint32(out[n-8:n-4]), encB(8, 13, 12, 0); got != want {
		t.Fatalf("backward skip = %#x, want %#x", got, want)
	}
	targetOff := 0
	jalOff := n - 4
	if got, want := binary.LittleEndian.Uint32(out[n-4:]), encJ(int64(targetOff-jalOff), 0); got != want {
		t.Fatalf("backward jal = %#x, want %#x", got, want)
	}
}

func TestRV32RVCEncodings(t *testing.T) {
	cases := []struct{ insn, want string }{
		{"ret", "8280"},
		{"addi sp, sp, -16", "4111"},
		{"mv s2, a0", "2a89"},
		{"li s0, 0", "0144"},
		{"li a1, 2", "8945"},
		{"add s0, s0, a1", "2e94"},
		{"sw a3, 0(a0)", "14c1"},
		{"lw a0, 0(s0)", "0840"},
		// Nonzero CL-format offsets: the immediate is split across three
		// fields of the byte offset (uimm[5:3], uimm[2], uimm[6]).
		{"sw a5, 4(a4)", "5cc3"},
		{"sw a5, 64(a4)", "3cc3"},
		{"sw a5, 124(a4)", "7cdf"},
		{"lw a5, 4(a4)", "5c43"},
		{"lw a5, 64(a4)", "3c43"},
		{"lw a5, 124(a4)", "7c5f"},
		{"sw a0, 252(sp)", "aadf"},
		{"lw a0, 252(sp)", "7e55"},
		{"sw ra, 12(sp)", "06c6"},
		{"lw ra, 12(sp)", "b240"},
		{"lw ra, 28(sp)", "f240"},
		{"addi sp, sp, -48", "7971"},
		{"sub a0, a0, a1", "0d8d"},
		{"xor a2, a2, a3", "358e"},
		{"or a4, a4, a5", "5d8f"},
		{"and s0, s0, s1", "658c"},
		{"slli s0, s0, 3", "0e04"},
		{"srli s0, s0, 3", "0d80"},
		{"srai s0, s0, 3", "0d84"},
		{"andi a0, a0, 7", "1d89"},
		{"addi a0, sp, 16", "0808"},
		{"addi a1, sp, 4", "4c00"},
		{"addi a1, sp, 8", "2c00"},
		{"addi a1, sp, 12", "6c00"},
		{"addi a1, sp, 20", "4c08"},
		{"nop", "0100"},
		{"ebreak", "0290"},
		{"jalr x0, a0, 0", "0285"},
		{"jalr ra, a1, 0", "8295"},
		{"li a0, 4096", "0565"},
		{"li a0, 8197", "09651505"},
		{"li s1, -131072", "8174"},
		{"mv a0, zero", "0145"},
		{"add a0, zero, a1", "2e85"},
		{"add s2, s2, s3", "4e99"},
		{"add a0, a1, zero", "2e85"},
		{"add a0, zero, zero", "0145"},
	}
	for _, c := range cases {
		o, err := Assemble([]byte("\t.text\n\t"+c.insn+"\n"), Opt{Arch: RV32, File: "test.s", RVC: true})
		if err != nil {
			t.Fatalf("%s: %v", c.insn, err)
		}
		var out []byte
		for _, s := range o.Secs {
			if s.Flags&obj.SHF_ALLOC != 0 && s.Type != obj.SHT_NOBITS && len(out) == 0 {
				out = append(out, s.Data...)
			}
		}
		if got := hex(out); got != c.want {
			t.Errorf("%s RVC: got %s want %s", c.insn, got, c.want)
		}
	}
}

func TestRV32RVCBranchHelperEncodings(t *testing.T) {
	if got := rvCB(-36, 10, 0); got != 0xdd71 {
		t.Errorf("c.beqz(-36) = %#x want 0xdd71", got)
	}
	if got := rvCB(-38, 10, 1); got != 0xfd69 {
		t.Errorf("c.bnez(-38) = %#x want 0xfd69", got)
	}
	if got := rvCJ(-40); got != 0xbfe1 {
		t.Errorf("c.j(-40) = %#x want 0xbfe1", got)
	}
}

func TestRV32RVCCompressForwardBranches(t *testing.T) {
	check := func(name, src string, wantLen int, wantKind obj.RelKind) {
		t.Helper()
		o, err := Assemble([]byte(src), Opt{Arch: RV32, File: "t.s", RVC: true})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sec := o.Secs[0]
		if len(sec.Data) != wantLen {
			t.Fatalf("%s: size = %d, want %d (%x)", name, len(sec.Data), wantLen, sec.Data)
		}
		found := false
		for _, r := range sec.Relocs {
			if r.Kind == wantKind {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s: relocs = %+v, want kind %d", name, sec.Relocs, wantKind)
		}
	}
	check("beqz", "\t.text\n\tbeqz a0, later\n\tnop\nlater:\n\tret\n", 6, obj.RVCB)
	check("bnez", "\t.text\n\tbnez a0, later\n\tnop\nlater:\n\tret\n", 6, obj.RVCB)
	check("j", "\t.text\n\tj later\n\tnop\nlater:\n\tret\n", 6, obj.RVCJ)
	check("jal", "\t.text\n\tjal ra, later\n\tnop\nlater:\n\tret\n", 6, obj.RVCJ)
	// A non-low register cannot use C.BEQZ and must stay 32-bit.
	check("high-reg beqz", "\t.text\n\tbeqz s2, later\n\tnop\nlater:\n\tret\n", 8, obj.RVBranch)
}

func TestRV32RVCSameSectionCallUsesCJal(t *testing.T) {
	o, err := Assemble([]byte("\t.text\n\t.globl f\nf:\n\tcall f\n\tret\n"), Opt{Arch: RV32, File: "t.s", RVC: true})
	if err != nil {
		t.Fatal(err)
	}
	sec := o.Secs[0]
	if got := hex(sec.Data); got != "01208280" {
		t.Fatalf("RVC self call = %s, want c.jal + c.jr ra", got)
	}
	if len(sec.Relocs) != 1 || sec.Relocs[0].Kind != obj.RVCJ {
		t.Fatalf("RVC self call relocs = %+v, want one RVCJ", sec.Relocs)
	}
}

func TestRV32RVCAlignFillNop(t *testing.T) {
	o, err := Assemble([]byte("\t.text\n\taddi sp, sp, -16\n\t.balign 4\n\tret\n"), Opt{Arch: RV32, File: "t.s", RVC: true})
	if err != nil {
		t.Fatal(err)
	}
	var out []byte
	for _, s := range o.Secs {
		if s.Flags&obj.SHF_ALLOC != 0 && s.Type != obj.SHT_NOBITS && len(out) == 0 {
			out = append(out, s.Data...)
		}
	}
	if got := hex(out); got != "411101008280" {
		t.Fatalf("RVC align fill = %s, want 411101008280", got)
	}
}

func TestThumb1Encodings(t *testing.T) {
	cases := []struct{ insn, want string }{
		{"push {r4, lr}", "10b5"},
		{"pop {r4, pc}", "10bd"},
		{"movs r0, #0", "0020"},
		{"adds r0, r5, #1", "681c"},
		{"ldr r0, [sp, #4]", "0198"},
		{"str r0, [sp, #4]", "0190"},
		{"cmp r0, #32", "2028"},
		{"uxtb r0, r0", "c0b2"},
		{"lsls r1, r0, #2", "8100"},
		{"add r3, sp, #80", "14ab"},
		{"add sp, #112", "1cb0"},
		{"sub sp, #16", "84b0"},
		{"add r0, sp, #48", "0ca8"},
		// High-register ADD: the ARM emitter uses it after loading a large
		// frame offset into a low register (rcc/rvm with multi-KiB frames).
		{"add r4, sp", "6c44"},
		// Single-register LDMIA/STMIA with writeback act as post-increment
		// word load/store in pointerized loops.
		{"stmia r2!, {r0}", "01c2"},
		{"ldmia r2!, {r1}", "02ca"},
		{"stmia r2!, {r0, r1, r3}", "0bc2"},
		{"ldmia r2!, {r0, r1, r3}", "0bca"},
	}
	for _, c := range cases {
		got := hex(assemble(t, Thumb1, "\t.text\n\t"+c.insn+"\n"))
		if got != c.want {
			t.Errorf("%s: got %s want %s", c.insn, got, c.want)
		}
	}
}

func TestThumb2Encodings(t *testing.T) {
	cases := []struct{ insn, want string }{
		// 32-bit forms that native32 emits once the wide allocator picks r8+.
		{"adds r0, r8, #1", "18f10100"},
		{"ldr r8, [sp, #176]", "ddf8b080"},
		{"str r10, [sp, #132]", "cdf884a0"},
		{"cmp r10, #1", "baf1010f"},
		// add rd,sp,#imm must use the 32-bit T3 form for high rd (clang).
		{"add r10, sp, #48", "0df1300a"},
		{"add r11, sp, #84", "0df1540b"},
		// Modified immediate: cmp r5,#256 is a rotated 0x80, not plain imm12.
		{"cmp r5, #256", "b5f5807f"},
		{"cmp r10, #256", "baf5807f"},
		{"cmp r5, r11", "5d45"},
		{"cmp r11, r5", "ab45"},
		{"adds r0, r5, r5, lsl #1", "15eb4500"},
		{"adds r2, r10, r2", "1aeb0202"},
		{"adds r3, r10, r3", "1aeb0303"},
		{"adds r8, r5, r6, lsl #2", "15eb8608"},
		{"subs r0, r1, r2, lsl #3", "b1ebc200"},
		{"adds r2, r1, r0, lsl #4", "11eb0012"},
		{"movw r1, #4660", "41f23421"},
		{"movt r1, #43981", "caf6cd31"},
		{"mvn r0, #0", "6ff00000"},
		{"mvn r8, #0", "6ff00008"},
		{"mvn r0, #1", "6ff00100"},
		{"mvn r3, #0xf0", "6ff0f003"},
		{"mov r8, #0x80000000", "4ff00048"},
		{"mov r0, #0x80000000", "4ff00040"},
		// Long multiply / multiply-accumulate / shift forms (clang enc4.s).
		{"umull r1, r2, r0, r1", "a0fb0112"},
		{"smull r1, r2, r0, r1", "80fb0112"},
		{"mla r3, r1, r2, r0", "01fb0203"},
		{"mls r3, r1, r2, r0", "01fb1203"},
		{"smmla r1, r1, r0, r0", "51fb0001"},
		{"smmul r1, r0, r1", "50fb01f1"},
		{"smmul r8, r9, r10", "59fb0af8"},
		{"rsb r1, r1, r1, lsl #3", "c1ebc101"},
		{"rsbs r4, r5, r6, lsl #2", "d5eb8604"},
		// Register-offset loads/stores.
		{"ldr r2, [r0, r5, lsl #2]", "50f82520"},
		{"str r2, [r0, r5, lsl #2]", "40f82520"},
		{"ldr r2, [r0, r5]", "50f80520"},
		{"ldrb r2, [r0, r5]", "10f80520"},
		{"strb r2, [r0, r5]", "00f80520"},
		{"ldrh r2, [r0, r5, lsl #1]", "30f81520"},
		{"strh r2, [r0, r5, lsl #1]", "20f81520"},
		{"ldrsb r1, [r2, #3]", "92f90310"},
		{"ldrsh r1, [r2, #4]", "b2f90410"},
		{"ldrsh r1, [r2, r3, lsl #1]", "32f91310"},
		{"ldrsb r1, [r2, r3, lsl #2]", "12f92310"},
		{"uxtb r9, r1", "5ffa81f9"},
		{"uxth r9, r1", "1ffa81f9"},
		{"sxtb r9, r1", "4ffa81f9"},
		{"sxth r9, r1", "0ffa81f9"},
		{"ands r0, r6, #3", "16f00300"},
		{"and r0, r6, #3", "06f00300"},
		{"ands r0, r6, r1", "16ea0100"},
		{"and r8, r9, r10", "09ea0a08"},
		{"orrs r0, r6, #1", "56f00100"},
		{"orrs r0, r6, r1", "56ea0100"},
		{"eors r0, r6, r1", "96ea0100"},
		{"orrs r0, r6, #0x80000000", "56f00040"},
		{"orr r0, r9, #0x80000000", "49f00040"},
		{"orr r0, r9, #0x5a5a5a5a", "49f05a30"},
		// Thumb-2 IT block prefixes (same encodings as the ARM ARM / clang).
		{"it eq", "08bf"},
		{"ite ne", "14bf"},
		{"itt ne", "1cbf"},
		{"itt eq", "04bf"},
		{"ite eq", "0cbf"},
		{"ittt ne", "1ebf"},
		// Thumb-2 PUSH/POP: the assembler picks the wide form once the list
		// reaches r8, so a Thumb-2 prologue stays two instructions even when
		// the allocator has run out of low registers.  clang's bytes for the
		// same lists.
		{"push {r4, r5, r6, r7, lr}", "f0b5"},
		{"pop {r4, r5, r6, r7, pc}", "f0bd"},
		{"push {r4, r5, r6, r7, r8, lr}", "2de9f041"},
		{"push {r4, r5, r6, r7, r8, r9, r10, r11, lr}", "2de9f04f"},
		{"pop {r4, r5, r6, r7, r8, r9, r10, r11, pc}", "bde8f08f"},
		{"push {r8, r9}", "2de90003"},
		{"pop {r10, r11}", "bde8000c"},
		// Thumb-2 32-bit LDMIA/STMIA with high base/registers and optional writeback.
		{"ldmia r9!, {r0, r1, r2, r3}", "b9e80f00"},
		{"stmia r8!, {r0, r1, r2, r3}", "a8e80f00"},
		{"ldmia r8, {r0, r1}", "98e80300"},
		{"stmia r9!, {r0, r1, r8}", "a9e80301"},
		// Bitfield extract (bytes from clang for cortex-m33).
		{"ubfx r0, r0, #2, #4", "c0f38300"},
		{"ubfx r0, r0, #5, #7", "c0f34610"},
		{"ubfx r0, r0, #11, #2", "c0f3c120"},
		{"sbfx r0, r0, #0, #4", "40f30300"},
		{"ubfx r4, r10, #2, #4", "caf38304"},
	}
	for _, c := range cases {
		got := hex(assemble(t, Thumb2, "\t.text\n\t"+c.insn+"\n"))
		if got != c.want {
			t.Errorf("%s: got %s want %s", c.insn, got, c.want)
		}
	}
}

func TestThumb2TbhTbbEncodings(t *testing.T) {
	cases := []struct{ insn, want string }{
		{"tbh [pc, r1, lsl #1]", "dfe811f0"},
		{"tbb [pc, r1]", "dfe801f0"},
	}
	for _, c := range cases {
		got := hex(assemble(t, Thumb2, "\t.text\n\t"+c.insn+"\n"))
		if got != c.want {
			t.Errorf("%s: got %s want %s", c.insn, got, c.want)
		}
	}
}

func TestThumb2TbhwordDirective(t *testing.T) {
	src := ".syntax unified\n.thumb\n.text\nf:\n\ttbh [pc, r1, lsl #1]\n\t.tbhword target+4\ntarget:\n\tbx lr\n"
	o, err := Assemble([]byte(src), Opt{Arch: Thumb2, File: "t.s"})
	if err != nil {
		t.Fatal(err)
	}
	sec := o.Secs[0]
	if got := hex(sec.Data[:6]); got != "dfe811f00000" {
		t.Fatalf("tbh bytes = %s, want dfe811f00000", got)
	}
	if len(sec.Relocs) != 1 {
		t.Fatalf("relocs = %+v, want one", sec.Relocs)
	}
	r := sec.Relocs[0]
	if r.Kind != obj.ARMTBH || r.Off != 4 || r.Sym != "target" || r.Addend != 4 {
		t.Fatalf("reloc = %+v, want ARMTBH off 4 target+4", r)
	}
}

func TestRV32RvtblwordDirective(t *testing.T) {
	src := "\t.text\nf:\n\t.rvtblword target+2\ntarget:\n\tret\n"
	o, err := Assemble([]byte(src), Opt{Arch: RV32, File: "t.s"})
	if err != nil {
		t.Fatal(err)
	}
	sec := o.Secs[0]
	if len(sec.Relocs) != 1 {
		t.Fatalf("relocs = %+v, want one", sec.Relocs)
	}
	r := sec.Relocs[0]
	if r.Kind != obj.RVTblOff || r.Off != 0 || r.Sym != "target" || r.Addend != 2 {
		t.Fatalf("reloc = %+v, want RVTblOff off 0 target+2", r)
	}
}

func TestThumb2RelaxedBranchStaysWide(t *testing.T) {
	// A branch marked for widening by an earlier relaxation round must still
	// emit four bytes after the settled layout would fit the 16-bit form.
	// Otherwise the emit pass shrinks it, later labels drift from the symbol
	// table built during sizing, and branch targets land four bytes late.
	for _, insn := range []string{"beq .L0", "b .L0"} {
		lines, err := prepare("\t.text\n\t" + insn + "\n.L0:\n\tnop\n")
		if err != nil {
			t.Fatal(err)
		}
		a := &asm{arch: Thumb2, file: "relax.s", lines: lines, widen: map[int]bool{2: true}}
		if err := a.pass(true); err != nil {
			t.Fatal(err)
		}
		a.emit = true
		a.line = 2
		data, need, err := a.encodeInsn(insn, 0, false)
		if err != nil {
			t.Fatalf("%s: %v", insn, err)
		}
		if len(data) != 4 || need {
			t.Errorf("%s: widened branch emitted %d bytes (needWiden=%v), want 4", insn, len(data), need)
		}
	}
}

func TestThumb2RelaxedBranchDoesNotShiftLiteral(t *testing.T) {
	// The first sizing pass sizes the forward branch as 16-bit; when it
	// proves out of range the emit pass widens it.  If that widened branch
	// shifts a following literal without retrying the sizing pass, the
	// literal symbol offset is stale and a near ldr gets a negative
	// displacement ("too far from its ldr").
	body := "\t.text\n\tb far\n\tldr r0, lit\n\t.balign 4\nlit:\n\t.word 0x12345678\n" +
		"\t.zero 2100\nfar:\n\tnop\n"
	out := assemble(t, Thumb2, body)
	if len(out) != 4+2+2+4+2100+2 {
		t.Fatalf("relaxed branch function size = %d, want %d", len(out), 4+2+2+4+2100+2)
	}
}

func TestThumb2HighRegisterLiteralLoad(t *testing.T) {
	// 16-bit LDR literal can only name r0-r7.  A high destination used to
	// overflow that field and silently load r2 instead.
	got := assemble(t, Thumb2, "\t.text\n\tnop\n\tldr r10, =0x12345678\n\t.ltorg\n")
	if len(got) < 12 || hex(got[:12]) != "00bfdff804a001e078563412" {
		t.Fatalf("high literal load: %s", hex(got))
	}
	// Explicit literal labels take the same Thumb-2 form when rt is high.
	got = assemble(t, Thumb2, "\t.text\n\tldr r10, .Lw\n\t.balign 4\n.Lw:\n\t.word 0x12345678\n")
	if hex(got) != "dff800a078563412" {
		t.Fatalf("high literal label load: %s", hex(got))
	}
}

func TestArmLiteralIsAlignedDown(t *testing.T) {
	// The ldr literal base is Align(PC,4), which rounds down.  A literal after
	// a one-instruction prefix therefore needs imm8=1, not 0; getting this
	// wrong loads the branch instruction instead of the address.
	got := assemble(t, Thumb2, "\t.text\n\tnop\n\tldr r0, =0x12345678\n\t.ltorg\n")
	if len(got) < 8 {
		t.Fatalf("short output: %s", hex(got))
	}
	// ldr r0,[pc,#4] = 0x4801 follows nop (0xbf00).
	if hex(got[:4]) != "00bf0148" {
		t.Fatalf("literal load: %s", hex(got[:4]))
	}
}

func TestThumb2HardwareDivideEncodings(t *testing.T) {
	/* Reference: clang -target arm-none-eabi -mcpu=cortex-m33 -c and
	   arm-none-eabi-objdump -d.  Byte order is little-endian halfwords. */
	cases := []struct{ insn, want string }{
		{"udiv r0, r0, r1", "b0fbf1f0"},
		{"sdiv r0, r0, r1", "90fbf1f0"},
		{"udiv r2, r4, r5", "b4fbf5f2"},
		{"sdiv r3, r1, r6", "91fbf6f3"},
		{"mul r2, r4, r5", "04fb05f2"},
	}
	for _, c := range cases {
		got := hex(assemble(t, Thumb2, "\t.text\n\t"+c.insn+"\n"))
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.insn, got, c.want)
		}
	}
}

func TestThumb2ITBlockPredication(t *testing.T) {
	body := "\t.text\n\tcmp r10, #0\n\tite eq\n\tstreq r9, [sp, #4]\n\tstrne r9, [r10]\n\tbx lr\n"
	got := hex(assemble(t, Thumb2, body))
	want := "baf1000f0cbfcdf80490caf800907047"
	if got != want {
		t.Fatalf("IT block predication = %s, want %s", got, want)
	}
}

func TestThumb2PostIndexEncodings(t *testing.T) {
	cases := []struct{ insn, want string }{
		{"ldrsh r4, [r11], #2", "3bf9024b"},
		{"ldrsh r4, [r11], #-2", "3bf90249"},
		{"ldrsh r12, [r11], #2", "3bf902cb"},
		{"ldrh r4, [r11], #2", "3bf8024b"},
		{"ldr r4, [r11], #4", "5bf8044b"},
		{"str r4, [r11], #4", "4bf8044b"},
		{"ldrb r4, [r11], #1", "1bf8014b"},
		{"strb r4, [r11], #1", "0bf8014b"},
	}
	for _, c := range cases {
		got := hex(assemble(t, Thumb2, "\t.text\n\t"+c.insn+"\n"))
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.insn, got, c.want)
		}
	}
	src := ".syntax unified\n.thumb\n\t.text\n\tldrsh r4, [r11], #2\n"
	if _, err := Assemble([]byte(src), Opt{Arch: Thumb1, File: "test.s"}); err == nil {
		t.Fatal("Thumb-1 must reject post-index immediate")
	}
}

func TestThumb1RejectsHardwareDivide(t *testing.T) {
	for _, insn := range []string{"udiv r0, r0, r1", "sdiv r0, r0, r1", "mul r2, r4, r5"} {
		src := ".syntax unified\n.thumb\n\t.text\n\t" + insn + "\n"
		if _, err := Assemble([]byte(src), Opt{Arch: Thumb1, File: "test.s"}); err == nil {
			t.Errorf("%s: expected ARMv6-M to reject the instruction", insn)
		}
	}
}

func TestThumbCbzCbnz(t *testing.T) {
	got := hex(assemble(t, Thumb2, "\t.text\n\tcbz r0, L1\n\tcbnz r5, L2\n\tnop\nL1:\n\tnop\nL2:\n\tnop\n"))
	want := "08b10db900bf00bf00bf"
	if got != want {
		t.Fatalf("cbz/cbnz = %s, want %s", got, want)
	}
	if _, err := Assemble([]byte(".syntax unified\n.thumb\n.text\n\tcbz r8, L1\nL1:\n\tnop\n"), Opt{Arch: Thumb2, File: "test.s"}); err == nil {
		t.Fatal("cbz high register accepted")
	}
	if _, err := Assemble([]byte(".syntax unified\n.thumb\n.text\n\torrs r0, r9, #0x80000001\n"), Opt{Arch: Thumb2, File: "test.s"}); err == nil {
		t.Fatal("non-encodable modified immediate accepted")
	}
}

func TestThumbLdrpcPcRelativeLoad(t *testing.T) {
	src := ".syntax unified\n.thumb\n\t.text\n\tldrpc r0, target\n\tnop\ntarget:\n\tnop\n"
	o, err := Assemble([]byte(src), Opt{Arch: Thumb2, File: "pc.s"})
	if err != nil {
		t.Fatal(err)
	}
	var text *obj.Sec
	for _, s := range o.Secs {
		if s.Flags&obj.SHF_ALLOC != 0 && s.Type == obj.SHT_PROGBITS {
			text = s
			break
		}
	}
	if text == nil || len(text.Data) < 12 {
		t.Fatalf("no text section or short data: %+v", text)
	}
	if got := hex(text.Data[:12]); got != "dff80400784401e000000000" {
		t.Fatalf("aligned ldrpc bytes = %s", got)
	}
	if len(text.Relocs) != 1 {
		t.Fatalf("relocs = %+v, want one", text.Relocs)
	}
	r := text.Relocs[0]
	if r.Kind != obj.ARMPCRelWord || r.Off != 8 || r.Sym != "target" || r.Addend != 0 {
		t.Fatalf("ldrpc reloc = %+v", r)
	}

	src = ".syntax unified\n.thumb\n\t.text\n\tnop\n\tldrpc r10, target\n\tnop\ntarget:\n\tnop\n"
	o, err = Assemble([]byte(src), Opt{Arch: Thumb2, File: "pc.s"})
	if err != nil {
		t.Fatal(err)
	}
	text = nil
	for _, s := range o.Secs {
		if s.Flags&obj.SHF_ALLOC != 0 && s.Type == obj.SHT_PROGBITS {
			text = s
			break
		}
	}
	if text == nil || len(text.Data) < 16 {
		t.Fatalf("no text section or short unaligned data: %+v", text)
	}
	if got := hex(text.Data[:16]); got != "00bf00bfdff804a0fa4401e000000000" {
		t.Fatalf("unaligned ldrpc bytes = %s", got)
	}
	if len(text.Relocs) != 1 || text.Relocs[0].Kind != obj.ARMPCRelWord || text.Relocs[0].Off != 12 {
		t.Fatalf("unaligned ldrpc relocs = %+v", text.Relocs)
	}
}

func TestRV32ExtensionEncodings(t *testing.T) {
	all := Opt{Arch: RV32, File: "ext.s", RVC: true, Zba: true, Zbb: true, Zbs: true, Zcb: true, Zcmp: true}
	cases := []struct{ insn, want string }{
		{"sh1add a0, a1, a2", "33a5c520"},
		{"sh2add a0, a1, a2", "33c5c520"},
		{"sh3add a0, a1, a2", "33e5c520"},
		{"andn a0, a1, a2", "33f5c540"},
		{"orn a0, a1, a2", "33e5c540"},
		{"xnor a0, a1, a2", "33c5c540"},
		{"min a0, a1, a2", "33c5c50a"},
		{"minu a0, a1, a2", "33d5c50a"},
		{"max a0, a1, a2", "33e5c50a"},
		{"maxu a0, a1, a2", "33f5c50a"},
		{"zext.h a0, a1", "33c50508"},
		{"sext.b a0, a1", "13954560"},
		{"sext.h a0, a1", "13955560"},
		{"rori a0, a1, 5", "13d55560"},
		{"bset a0, a1, a2", "3395c528"},
		{"bclr a0, a1, a2", "3395c548"},
		{"binv a0, a1, a2", "3395c568"},
		{"bext a0, a1, a2", "33d5c548"},
		{"bseti a0, a1, 13", "1395d528"},
		{"bclri a0, a1, 13", "1395d548"},
		{"binvi a0, a1, 13", "1395d568"},
		{"bexti a0, a1, 13", "13d5d548"},
		{"cm.push {ra, s0-s2}, -32", "76b8"},
		{"cm.popret {ra, s0-s2}, 32", "76be"},
		{"cm.pop {ra, s0-s11}, 112", "feba"},
		{"cm.mvsa01 s2, s7", "3ead"},
		{"cm.mva01s s2, s7", "7ead"},
		{"lbu a0, 1(a1)", "c881"},
		{"lhu a0, 2(a1)", "a885"},
		{"lh a0, 2(a1)", "e885"},
		{"sb a0, 1(a1)", "c889"},
		{"sh a0, 2(a1)", "a88d"},
		{"mul a0, a0, a1", "4d9d"},
		{"zext.b a0, a0", "619d"},
		{"not a0, a0", "759d"},
		{"zext.h a0, a0", "699d"},
		{"sext.b a0, a0", "659d"},
		{"sext.h a0, a0", "6d9d"},
	}
	for _, c := range cases {
		o, err := Assemble([]byte("\t.text\n\t"+c.insn+"\n"), all)
		if err != nil {
			t.Fatalf("%s: %v", c.insn, err)
		}
		if got := hex(o.Secs[0].Data); got != c.want {
			t.Errorf("%s: got %s want %s", c.insn, got, c.want)
		}
	}
}

func TestRV32PushPopSectionsAndOptions(t *testing.T) {
	src := `	.text
	.option push
	.option norvc
	ret
	.option pop
	ret
	.pushsection .rodata,"a",@progbits
	.2byte 0x1234
	.popsection
	.2byte 0x0001
`
	o, err := Assemble([]byte(src), Opt{Arch: RV32, File: "dir.s", RVC: true})
	if err != nil {
		t.Fatal(err)
	}
	var text, rodata []byte
	for _, sec := range o.Secs {
		switch sec.Name {
		case ".text":
			text = sec.Data
		case ".rodata":
			rodata = sec.Data
		}
	}
	// norvc ret is 4 bytes, rvc ret is c.jr ra (2), then .2byte c.nop.
	if got := hex(text); got != "6780000082800100" {
		t.Fatalf(".text = %s, want 6780000082800100", got)
	}
	if got := hex(rodata); got != "3412" {
		t.Fatalf(".rodata = %s, want 3412", got)
	}
}

func TestRV32PCRelAndSymbolDifferenceRelocs(t *testing.T) {
	src := `	.section .text.entry,"ax",@progbits
.Lanchor:
.Lhi:
	auipc a0, %pcrel_hi(.Ldata)
	addi a0, a0, %pcrel_lo(.Lhi)
.Lhi2:
	auipc a2, %pcrel_hi(.Ldata)
	lw a1, %pcrel_lo(.Lhi2)(a2)
.Lend:
	ret
	.pushsection .rodata,"a",@progbits
.Ltbl:
	.short .Lend-.Lanchor
	.word .Lend-.Ltbl
	.popsection
	.pushsection .rvdata,"aw",@progbits
.Ldata:
	.word 0x11223344
	.popsection
`
	o, err := Assemble([]byte(src), Opt{Arch: RV32, File: "rel.s", RVC: false})
	if err != nil {
		t.Fatal(err)
	}
	var kinds = map[obj.RelKind]int{}
	var pcrel *obj.Reloc
	var shortDiff, wordDiff *obj.Reloc
	for _, sec := range o.Secs {
		for i := range sec.Relocs {
			r := &sec.Relocs[i]
			kinds[r.Kind]++
			switch r.Kind {
			case obj.RVPCRelHi:
				pcrel = r
			case obj.RV16Diff:
				shortDiff = r
			case obj.RV32Diff:
				wordDiff = r
			}
		}
	}
	if pcrel == nil || pcrel.Sym != ".Ldata" || pcrel.Off2 != pcrel.Off+4 {
		t.Fatalf("pcrel_hi reloc = %+v", pcrel)
	}
	if shortDiff == nil || shortDiff.Sym != ".Lend" || shortDiff.Sym2 != ".Lanchor" {
		t.Fatalf("short diff reloc = %+v", shortDiff)
	}
	if wordDiff == nil || wordDiff.Sym != ".Lend" || wordDiff.Sym2 != ".Ltbl" {
		t.Fatalf("word diff reloc = %+v", wordDiff)
	}
	for _, sec := range o.Secs {
		if sec.Name == ".rodata" && hex(sec.Data) != "000000000000" {
			t.Fatalf(".rodata placeholders = %s", hex(sec.Data))
		}
	}
}
