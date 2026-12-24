package native32

import (
	"strconv"
	"strings"
	"testing"
)

func armCrcFixture() []string {
	return strings.Split(strings.Join([]string{
		"\t.section .text.crcu8,\"ax\",%progbits",
		"\t.globl crcu8",
		"\t.type crcu8,%function",
		"\t.thumb_func",
		"crcu8:",
		"\teors r2, r0, r1",
		"\tuxtb r2, r2",
		"\tldr r3, =__toscc_crc16_tbl",
		"\tldrh r2, [r3, r2, lsl #1]",
		"\tlsrs r1, r1, #8",
		"\tuxtb r1, r1",
		"\teors r0, r2, r1",
		"\tbx lr",
		"\t.size crcu8, .-crcu8",
		"",
		"\t.section .text.crcu16,\"ax\",%progbits",
		"\t.globl crcu16",
		"\t.type crcu16,%function",
		"\t.thumb_func",
		"crcu16:",
		"\tpush {lr}",
		"\tsub sp, #20",
		"\tstr r0, [sp, #16]",
		".Lcrcu16_entry:",
		"\tuxtb r0, r0",
		"\tbl crcu8",
		"\tstr r0, [sp, #12]",
		"\tldr r0, [sp, #16]",
		"\tasrs r0, r0, #8",
		"\tuxtb r0, r0",
		"\tldr r1, [sp, #12]",
		"\tbl crcu8",
		".Lret_crcu16:",
		"\tadd sp, #20",
		"\tpop {pc}",
		"\t.size crcu16, .-crcu16",
		"",
		"\t.section .text.crc16,\"ax\",%progbits",
		"\t.globl crc16",
		"\t.type crc16,%function",
		"\t.thumb_func",
		"crc16:",
		"\tgoc32jmp crcu16",
		"\t.size crc16, .-crc16",
		"",
		"\t.section .text.crcu32,\"ax\",%progbits",
		"\t.globl crcu32",
		"\t.type crcu32,%function",
		"\t.thumb_func",
		"crcu32:",
		"\tpush {lr}",
		"\tsub sp, #20",
		"\tstr r0, [sp, #16]",
		".Lcrcu32_entry:",
		"\tuxth r0, r0",
		"\tbl crc16",
		"\tstr r0, [sp, #8]",
		"\tldr r0, [sp, #16]",
		"\tlsrs r0, r0, #16",
		"\tuxth r0, r0",
		"\tldr r1, [sp, #8]",
		"\tbl crc16",
		".Lret_crcu32:",
		"\tadd sp, #20",
		"\tpop {pc}",
		"\t.size crcu32, .-crcu32",
	}, "\n"), "\n")
}

func armCrcFuncText(lines []string, name string) string {
	start := -1
	end := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == name+":" {
			start = i
		}
		if start >= 0 && strings.HasPrefix(l, "\t.size "+name+",") {
			end = i
			break
		}
	}
	if start < 0 || end < 0 {
		return ""
	}
	return strings.Join(lines[start:end+1], "\n")
}

func TestArmCrcUnrollWrappers(t *testing.T) {
	out, changed := armCrcUnrollWrappers(armCrcFixture())
	if !changed {
		t.Fatal("CRC wrappers not recognised")
	}
	all := strings.Join(out, "\n")
	c16 := armCrcFuncText(out, "crcu16")
	c32 := armCrcFuncText(out, "crcu32")
	if c16 == "" || c32 == "" {
		t.Fatalf("functions missing after rewrite:\n%s", all)
	}
	for _, s := range []string{c16, c32} {
		if strings.Contains(s, "bl ") || strings.Contains(s, "push") || strings.Contains(s, "pop") || strings.Contains(s, "sp") {
			t.Fatalf("wrapper kept its call or frame:\n%s", s)
		}
	}
	if n := strings.Count(c16, "\tldrh r0, [r3, r0, lsl #1]"); n != 2 {
		t.Fatalf("crcu16: %d byte steps in:\n%s", n, c16)
	}
	if !strings.Contains(c16, "\tlsrs r0, r2, #8") {
		t.Fatalf("crcu16: high byte never extracted:\n%s", c16)
	}
	if n := strings.Count(c32, "\tldrh r0, [r3, r0, lsl #1]"); n != 4 {
		t.Fatalf("crcu32: %d byte steps in:\n%s", n, c32)
	}
	if !strings.Contains(c32, "\tlsrs r0, r2, #16") || !strings.Contains(c32, "\tlsrs r0, r2, #24") {
		t.Fatalf("crcu32: upper bytes never extracted:\n%s", c32)
	}
	if got := armCrcFuncText(out, "crc16"); !strings.Contains(got, "\tgoc32jmp crcu16") {
		t.Fatalf("bare forwarder should stay minimal:\n%s", got)
	}
	if got := armCrcFuncText(out, "crcu8"); !strings.Contains(got, "\tldrh r2, [r3, r2, lsl #1]") {
		t.Fatalf("table leaf changed:\n%s", got)
	}
}

func TestArmCrcUnrolledBodyMatchesSteps(t *testing.T) {
	var tbl [256]uint32
	for i := range tbl {
		tbl[i] = rv32CrcBitLoop(uint32(i), 0)
	}
	step := func(data, crc uint32) uint32 {
		return tbl[(data^crc)&0xFF] ^ ((crc & 0xFFFF) >> 8)
	}
	chained := func(v, crc uint32, steps int) uint32 {
		for i := 0; i < steps; i++ {
			crc = step((v>>(8*uint(i)))&0xFF, crc)
		}
		return crc
	}
	run := func(steps int, v, crc uint32) uint32 {
		reg := map[string]uint32{"r0": v, "r1": crc}
		repl := strings.NewReplacer(",", " ", "[", " ", "]", " ")
		for _, line := range armCrcUnrolledBody(steps) {
			ins := strings.TrimSpace(line)
			f := strings.Fields(repl.Replace(ins))
			if len(f) == 0 {
				continue
			}
			imm := func(s string) uint32 {
				n, err := strconv.ParseUint(strings.TrimPrefix(s, "#"), 0, 32)
				if err != nil {
					t.Fatalf("bad immediate %q in %q", s, ins)
				}
				return uint32(n)
			}
			switch f[0] {
			case "mov":
				reg[f[1]] = reg[f[2]]
			case "uxth":
				reg[f[1]] = reg[f[2]] & 0xFFFF
			case "ldr":
				// Table symbol; `ldrh` below indexes off it.
				reg[f[1]] = 0
			case "eors":
				reg[f[1]] = reg[f[2]] ^ reg[f[3]]
			case "lsrs":
				reg[f[1]] = reg[f[2]] >> imm(f[3])
			case "uxtb":
				reg[f[1]] = reg[f[2]] & 0xFF
			case "ldrh":
				reg[f[1]] = tbl[reg[f[3]]&0xFF]
			case "bx":
				return reg["r0"]
			default:
				t.Fatalf("unexpected instruction %q", ins)
			}
		}
		t.Fatal("body has no return")
		return 0
	}
	for _, v := range []uint32{0, 1, 0xFF, 0x1234, 0xFFFF, 0x12345678, 0xFFFFFFFF} {
		for _, crc := range []uint32{0, 1, 0x8005, 0xFFFF, 0x12345678} {
			for steps := 2; steps <= 4; steps++ {
				if got, want := run(steps, v, crc), chained(v, crc, steps); got != want {
					t.Fatalf("v=%#x crc=%#x steps=%d: body %#x, chained %#x", v, crc, steps, got, want)
				}
			}
		}
	}
}

func TestArmCrcUnrollRejectsWrongByteOrder(t *testing.T) {
	fixture := armCrcFixture()
	bad := strings.Replace(strings.Join(fixture, "\n"), "\tasrs r0, r0, #8\n", "\tasrs r0, r0, #16\n", 1)
	if bad == strings.Join(fixture, "\n") {
		t.Fatal("fixture edit did not apply")
	}
	out, changed := armCrcUnrollWrappers(strings.Split(bad, "\n"))
	if changed || strings.Contains(strings.Join(out, "\n"), "\tldrh r0, [r3, r0, lsl #1]") {
		t.Fatalf("wrong byte window must not be rewritten:\n%s", strings.Join(out, "\n"))
	}
}

func TestArmCrcUnrollRejectsSideEffectAndFrame(t *testing.T) {
	base := strings.Join(armCrcFixture(), "\n")
	withStore := strings.Replace(base, "\tstr r0, [sp, #12]\n", "\tstr r0, [r1]\n", 1)
	if out, changed := armCrcUnrollWrappers(strings.Split(withStore, "\n")); changed {
		t.Fatalf("wrapper with non-frame store was rewritten:\n%s", strings.Join(out, "\n"))
	}
	withR4 := strings.Replace(base, "\tpush {lr}\n", "\tpush {r4, lr}\n", 1)
	if out, changed := armCrcUnrollWrappers(strings.Split(withR4, "\n")); changed {
		t.Fatalf("wrapper saving r4 was rewritten:\n%s", strings.Join(out, "\n"))
	}
}

func TestArmCrcUnrollNeedsTableLeaf(t *testing.T) {
	noLeaf := strings.Replace(strings.Join(armCrcFixture(), "\n"),
		"\tldr r3, =__toscc_crc16_tbl\n", "\tldr r3, =__other_tbl\n", 1)
	if out, changed := armCrcUnrollWrappers(strings.Split(noLeaf, "\n")); changed {
		t.Fatalf("wrapper was rewritten without the table leaf:\n%s", strings.Join(out, "\n"))
	}
}

func TestArmCrcUnrollKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_CRCUNROLL", "1")
	if out, changed := armCrcUnrollWrappers(armCrcFixture()); changed {
		t.Fatalf("kill switch ignored:\n%s", strings.Join(out, "\n"))
	}
	t.Setenv("TOSCC_NO_CRCUNROLL", "")
	t.Setenv("TOSCC_NO_CRCTABLE", "1")
	if out, changed := armCrcUnrollWrappers(armCrcFixture()); changed {
		t.Fatalf("CRCTABLE kill switch ignored:\n%s", strings.Join(out, "\n"))
	}
}
