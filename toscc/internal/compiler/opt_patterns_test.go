package compiler

import (
	"strings"
	"testing"
)

func irFuncText(dump, name string) string {
	start := strings.Index(dump, "fn @"+name+"(")
	if start < 0 {
		return ""
	}
	rest := dump[start:]
	if end := strings.Index(rest[1:], "\nfn @"); end >= 0 {
		return rest[:end+1]
	}
	return rest
}

func makeKnownBitsLoopFunc(swMax int32) *Func {
	ty := Type{Kind: TypeInt}
	fn := &Func{VTypes: []Type{ty, ty, ty, ty}, Entry: 0}
	blk := func(id int, ins ...Instr) *Block { return &Block{ID: id, Instrs: ins} }
	blocks := []*Block{
		blk(0, Instr{Op: OpJmp, Then: 1}),
		blk(1,
			Instr{Op: OpPhi, Dst: 0, PhiArgs: []PhiArg{
				{Block: 0, Value: immOp(0)}, {Block: 5, Value: regOp(1)},
			}},
			Instr{Op: OpJmp, Then: 2}),
		blk(2,
			Instr{Op: OpCmp, Dst: 2, Cond: CmpEq, X: regOp(0), Y: immOp(0)},
			Instr{Op: OpBrCond, X: regOp(2), Then: 3, Else: 4}),
		blk(3, Instr{Op: OpJmp, Then: 5}),
		blk(4,
			Instr{Op: OpCmp, Dst: 3, Cond: CmpEq, X: regOp(0), Y: immOp(2)},
			Instr{Op: OpBrCond, X: regOp(3), Then: 6, Else: 5}),
		blk(5,
			Instr{Op: OpPhi, Dst: 1, PhiArgs: []PhiArg{
				{Block: 3, Value: immOp(1)},
				{Block: 4, Value: regOp(0)},
				{Block: 6, Value: immOp(5)},
			}},
			Instr{Op: OpJmp, Then: 1}),
		blk(6, Instr{Op: OpJmp, Then: 5}),
	}
	if swMax >= 0 {
		vals := make([]int32, swMax+1)
		targets := make([]int, swMax+1)
		for i := range vals {
			vals[i] = int32(i)
			targets[i] = i % int(swMax+1)
		}
		blocks[0].Instrs = append([]Instr{{Op: OpSwitch, X: regOp(0),
			SwitchVals: vals, SwitchTargets: targets, Else: 0}}, blocks[0].Instrs...)
	}
	fn.Blocks = blocks
	return fn
}

// TestKnownBitsOptimisticLoopPhiAndNarrowSeeds checks that loop-carried phis
// converge to the intersection of their incoming constant facts and that
// narrow unsigned parameters keep their zero-extended high bits.
func TestKnownBitsOptimisticLoopPhiAndNarrowSeeds(t *testing.T) {
	fn := makeKnownBitsLoopFunc(-1)
	kz, ko := computeKnownBits(fn)
	wantZero := ^uint32(5) // values are 0, 1 or 5
	for _, r := range []int{0, 1} {
		if kz[r] != wantZero || ko[r] != 0 {
			t.Fatalf("reg %d known bits zero=%#x one=%#x, want zero=%#x one=0", r, kz[r], ko[r], wantZero)
		}
	}

	// Known switch-range marking uses those loop-phi facts.
	fnIn := makeKnownBitsLoopFunc(9)
	markSwitchKnownRanges(fnIn)
	if !fnIn.Blocks[0].Instrs[0].SwitchNoBounds {
		t.Fatalf("switch over values 0..9 should have proven bounds")
	}
	fnOut := makeKnownBitsLoopFunc(4)
	markSwitchKnownRanges(fnOut)
	if fnOut.Blocks[0].Instrs[0].SwitchNoBounds {
		t.Fatalf("switch over values 0..4 should keep its bounds check")
	}

	narrow := &Func{VTypes: []Type{
		{Kind: TypeShort, Unsigned: true},
		{Kind: TypeChar, Unsigned: true},
	}}
	nz, no := computeKnownBits(narrow)
	if nz[0] != 0xffff0000 || no[0] != 0 || nz[1] != 0xffffff00 || no[1] != 0 {
		t.Fatalf("narrow seeds = (%#x,%#x) (%#x,%#x)", nz[0], no[0], nz[1], no[1])
	}
}

// TestBoolSelectCrcLoopAndNarrowParam exercises the branchless boolean-select
// rewrite, unsigned short parameter extension, and byte-counter countdown
// together on the canonical bitwise CRC loop.
func TestBoolSelectCrcLoopAndNarrowParam(t *testing.T) {
	src := `
typedef unsigned char u8;
typedef unsigned short u16;
u16 crcu8(u8 data, u16 crc) {
    u8 i = 0, x16 = 0, carry = 0;
    for (i = 0; i < 8; i++) {
        x16 = (u8)((data & 1) ^ ((u8)crc & 1));
        data >>= 1;
        if (x16 == 1) { crc ^= 0x4002; carry = 1; } else carry = 0;
        crc >>= 1;
        if (carry) crc |= 0x8000; else crc &= 0x7fff;
    }
    return crc;
}
volatile u8 vd;
volatile u16 vc;
void *volatile keep_crc = (void *)crcu8;
int main(void) {
    vd = 0xab; vc = 0x1234; if (crcu8(vd, vc) != 0x6852) return 1;
    vd = 0xff; vc = 0xffff; if (crcu8(vd, vc) != 0x00ff) return 2;
    vd = 0x80; vc = 0x0001; if (crcu8(vd, vc) != 0x60c0) return 3;
    return 0;
}
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		m, err := CompileSpeed(src, speed)
		if err != nil {
			t.Fatalf("speed=%v compile: %v", speed, err)
		}
		fn := irFuncText(DumpIR(m), "crcu8")
		if fn == "" {
			t.Fatalf("speed=%v missing crcu8", speed)
		}
		if got := strings.Count(fn, "\n  br "); got != 1 {
			t.Fatalf("speed=%v crcu8 has %d conditional branches, want only loop branch:\n%s", speed, got, fn)
		}
		if strings.Contains(fn, "16386") || strings.Contains(fn, "32768") || strings.Contains(fn, "ashr") {
			t.Fatalf("speed=%v crcu8 still has branchy/high-bit mask form:\n%s", speed, fn)
		}
	}
}

// TestReadOnlyLoopLoadReuse checks that a pure function loop reuses an
// already-available dominating load instead of reloading the same field on
// every iteration.
func TestReadOnlyLoopLoadReuse(t *testing.T) {
	src := `
volatile int vneedle;
volatile int vn;
int find_like(int *p, int needle, int n) {
    int first = p[0];
    if (first < 0) return first;
    for (int i = 0; i < n; i++) {
        if (p[0] == needle) return i;
    }
    return -1;
}
void *volatile keep_find = (void *)find_like;
int main(void) {
    int a[4];
    a[0] = 3; a[1] = 4; a[2] = 5; a[3] = 6;
    vneedle = 3; vn = 4;
    if (find_like(a, vneedle, vn) != 0) return 1;
    vneedle = 9;
    if (find_like(a, vneedle, vn) != -1) return 2;
    a[0] = -5;
    if (find_like(a, 0, vn) != -5) return 3;
    return 0;
}
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		m, err := CompileSpeed(src, speed)
		if err != nil {
			t.Fatalf("speed=%v compile: %v", speed, err)
		}
		fn := irFuncText(DumpIR(m), "find_like")
		if fn == "" {
			t.Fatalf("speed=%v missing find_like", speed)
		}
		if got := strings.Count(fn, "load4s"); got != 1 {
			t.Fatalf("speed=%v find_like has %d loads, want 1 reused load:\n%s", speed, got, fn)
		}
	}
}

// TestThreadImpliedCompareBranches checks that a path already proven x>0
// bypasses a nested x==0 test, while the opposite path still distinguishes
// zero from negative.
func TestThreadImpliedCompareBranches(t *testing.T) {
	src := `
volatile int sink;
int branchy(int x) {
    int r;
    if (x > 0) {
        if (x == 0) r = 1; else r = 2;
    } else {
        if (x == 0) r = 3; else r = 4;
    }
    return r;
}
void *volatile keep_branchy = (void *)branchy;
int main(void) {
    if (branchy(5) != 2) return 1;
    if (branchy(0) != 3) return 2;
    if (branchy(-1) != 4) return 3;
    sink = 0;
    return 0;
}
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		m, err := CompileSpeed(src, speed)
		if err != nil {
			t.Fatalf("speed=%v compile: %v", speed, err)
		}
		fn := irFuncText(DumpIR(m), "branchy")
		if fn == "" {
			t.Fatalf("speed=%v missing branchy", speed)
		}
		if got := strings.Count(fn, "cmp.eq"); got != 1 {
			t.Fatalf("speed=%v branchy has %d eq comparisons, want 1 after threading:\n%s", speed, got, fn)
		}
	}
}

// TestRV32SmallSwitchCompareChain checks that a small non-constant switch is
// emitted as a direct compare chain without a jump table, while runtime
// behaviour (including default) stays exact.
func TestRV32SmallSwitchCompareChain(t *testing.T) {
	src := `
volatile int sink;
int dense(int x) {
    switch (x) {
    case 0: sink += 1; break;
    case 1: sink += 2; break;
    case 2: sink += 3; break;
    case 3: sink += 4; break;
    case 4: sink += 5; break;
    case 5: sink += 6; break;
    default: sink += 9; break;
    }
    return sink;
}
int main(void) {
    sink = 0;
    dense(0); dense(1); dense(2); dense(3); dense(4); dense(5); dense(9);
    return sink == 30 ? 0 : 1;
}
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFTarget(t, src, speed, "rv32imac_zba_zbb_zbs_zcb_zcmp", RV32Options{
			Compressed: true, Zba: true, Zcmp: true, Zbb: true, Zbs: true,
		})
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		body := asmFunctionText(asm, "dense")
		if body == "" || strings.Contains(body, "_swtbl") || !strings.Contains(body, "\tbeq ") {
			t.Fatalf("speed=%v small switch should be a compare chain:\n%s", speed, body)
		}
	}
}
