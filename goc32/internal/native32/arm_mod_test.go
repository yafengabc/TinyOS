package native32

import (
	"strings"
	"testing"
)

const guardedRemAddIR = `
define i32 @f() {
entry:
  %i = alloca i32
  %acc = alloca i32
  store i32 0, ptr %i
  store i32 0, ptr %acc
  br label %head
head:
  %a = load i32, ptr %i
  %c = icmp slt i32 %a, 100
  br i1 %c, label %body, label %exit
body:
  %o = load i32, ptr %acc
  %x = load i32, ptr %i
  %r = srem i32 %x, 7
  %s = add i32 %o, %r
  store i32 %s, ptr %acc
  %m = load i32, ptr %i
  %n = add i32 %m, 1
  store i32 %n, ptr %i
  br label %head
exit:
  %v = load i32, ptr %acc
  ret i32 %v
}
`

const negativeStartRemAddIR = `
define i32 @f() {
entry:
  %i = alloca i32
  %acc = alloca i32
  store i32 -1, ptr %i
  store i32 0, ptr %acc
  br label %head
head:
  %a = load i32, ptr %i
  %c = icmp slt i32 %a, 100
  br i1 %c, label %body, label %exit
body:
  %o = load i32, ptr %acc
  %x = load i32, ptr %i
  %r = srem i32 %x, 7
  %s = add i32 %o, %r
  store i32 %s, ptr %acc
  %m = load i32, ptr %i
  %n = add i32 %m, 1
  store i32 %n, ptr %i
  br label %head
exit:
  %v = load i32, ptr %acc
  ret i32 %v
}
`

func TestArmEmitICmpUsesIT(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(i32 %a, i32 %b) {
entry:
  %c = icmp slt i32 %a, %b
  %z = zext i1 %c to i32
  ret i32 %z
}
`)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitARM(m, "cortex-m33")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "\tit lt\n") {
		t.Fatalf("wide icmp did not use branchless IT block:\n%s", asm)
	}
	if strings.Contains(asm, "movw r0, #1") {
		t.Fatalf("branchless icmp still emits branchy fallback labels:\n%s", asm)
	}
	if strings.Contains(asm, "goc32itset") {
		t.Fatalf("conditional-set pseudo instruction was not expanded:\n%s", asm)
	}
}

func TestArmModAddPlanFusesGuardedLoop(t *testing.T) {
	m, err := ParseModule(guardedRemAddIR)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[0]
	plan := armPlanModAdd(f, findDirectAllocas(f))
	if len(plan.fused) != 1 {
		t.Fatalf("fused srem+add = %d, want 1 (nonneg=%v)", len(plan.fused), plan.nonneg)
	}
	if plan.extra[7] != 0 || plan.extra[0x92492493] == 0 {
		t.Fatalf("extra candidates = %v, want divisor 7 and magic 0x92492493", plan.extra)
	}
	asm, err := EmitARM(m, "cortex-m33")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "umull") {
		t.Fatalf("expected unsigned magic multiply in output:\n%s", asm)
	}
	if !strings.Contains(asm, "mls ") {
		t.Fatalf("expected fused remainder mls in output:\n%s", asm)
	}
}

func TestHoistColdCandidateSkipsEvictableSlotForR12(t *testing.T) {
	m, err := ParseModule(guardedRemAddIR)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[0]
	plan := armPlanModAdd(f, findDirectAllocas(f))
	sel, evicted := hoistInto(f, []string{"r10"}, []hoistSel{{reg: "r7", sym: "t3"}, {reg: "r12"}}, plan.extra)
	if len(evicted) != 0 {
		t.Fatalf("cold divisor must not evict a register variable: %v", evicted)
	}
	found := false
	for _, h := range sel {
		if h.reg == "r12" && h.val == 7 {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected divisor 7 in r12, got %v", sel)
	}
}

func TestArmModAddPlanRejectsNegativeStart(t *testing.T) {
	m, err := ParseModule(negativeStartRemAddIR)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[0]
	plan := armPlanModAdd(f, findDirectAllocas(f))
	if len(plan.fused) != 0 {
		t.Fatalf("negative-initialized loop must not fuse: %d", len(plan.fused))
	}
}
