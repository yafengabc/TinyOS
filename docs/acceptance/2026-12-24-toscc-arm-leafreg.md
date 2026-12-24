# toscc/ARM: prologue-free leaf functions, and alloca bases in fused GEPs

Date: 2026-12-24
Change: `goc32/internal/native32/{arm.go,arm_gep.go,arm_leafreg.go,arm_leafreg_test.go}`
Target: `arm` (Thumb-2, Cortex-M33), TinyOS user programs
Board: ATK-DNRP2350AM, ARM SMP image, tick 1 kHz, `/dev/console` over USB CDC (COM26)

## What changed

1. **Leaf register promotion** (`arm_leafreg.go`, new).  After the peephole chain,
   a function whose body contains no `bl`/`blx` gives up its callee-saved
   registers and its frame entirely: the `push`/`pop` lists are renamed as a
   whole to caller-saved registers the body never mentions, the `push`/`pop`
   themselves and the `sub sp`/`add sp` alignment pair are deleted, and a
   `pop {..., pc}` becomes a plain `bx lr`.

   This mirrors the long-standing RV32 `rv32_leafreg.go`.  The rename is
   all-or-nothing: a partial rename would change the push size under a frame
   whose `[sp, #k]` offsets were already computed, and it would break the
   8-byte alignment the interrupt path assumes.  Only functions that never
   touch a stack slot qualify, for the same reason.

   Candidate pool is `r3, r2, r1` — deliberately low registers.  `r12` was
   tried first and rejected by the assembler (`movs`/`cbz` cannot take a high
   register), so a promotion target has to stay inside the narrow Thumb forms
   the body already uses.

   Promotion is skipped with `TOSCC_NO_ARMLEAFREG`.

2. **Alloca bases allowed in fused GEPs** (`arm_gep.go`).  `findFusedGEPs` no
   longer refuses a `VLocal` base that is a stack alloca: the base comes out of
   `loadValTo` as `add rT, sp, #off` and the indexed load/store consumes it,
   which is one instruction fewer than materialising base+index with a second
   `add`.

## Result (CoreMark 2000, same session, alternating)

| image | change | ticks | crcfinal |
|---|---|---|---|
| a9/a11 | slot-address fold (HEAD `ab1f8f1`) | 8197 | 0x4983 |
| a12 | + alloca GEP fusion only | 8199 | 0x4983 |
| a15 | + leaf promotion | **8184 / 8185** (two runs) | 0x4983 |
| a18 | leaf promotion, alloca GEP fusion reverted | 8191 / 8191 | 0x4983 |

`8184` against the 8197 baseline is −13 ticks (−0.16%): the leaf promotion is
worth roughly 7 ticks, the alloca GEP fusion the other 6.  Text 19492 → 19348 B,
image 12987 → 12951 B.  Six functions in the whole program lost their prologue
(push/pop count 230 → 224); `core_list_reverse` is now entirely
prologue-free (`mov r3, r0` / `cbz` / `ldr` / `str` / `bx lr`).

clang -O2 reference on the same board and parameters: 4086 ticks, CRC
`e9f5,e714,1fd7,8e3a,4983` — identical, so the code still produces the same
result as the reference compiler.

## Correctness

- `goc32/internal/native32`: `go vet ./...`, `go test -count=1 ./...` PASS
  (8 new unit tests for the promotion shape, including the `pop`-without-`pc`
  epilogue that the emitter actually produces).
- `scripts/toscc-behavior.py --arch arm`: `ALL TESTS PASS` (csc/rvm/rcc chains,
  cover/state/ready/small/args, coremark, floattest, mbench, smp, csa/pvm
  chains) — raw log `%TEMP%\beh_arm_a15.log`.
- Board: a15 CoreMark 2000 CRC `0x4983`, byte-identical to clang; image rebuilt
  after the revert below has the same SHA-256 as the one measured.

## Rejected in the same round

**Branch inversion** (`armInvertBranches`): rewrite `b<cond> .Lthen` +
`b .Lelse` + `.Lthen:` into `b<!cond> .Lelse` + `.Lthen:`, 25 sites in CoreMark.
Text only shrank 19492 → 19332 B, because the inverted conditional branch
stopped fitting the ±127 narrow encoding and the assembler widened it to
32 bits.  Board: a16 = 8198 / 8198 against a15 = 8184 / 8185, a consistent
+14 ticks.  The pass and its file were removed; the tree contains no trace of
it.  Lesson: on this target a branch-inversion cleanup has to keep the
narrow encoding to be worth anything, and it is not free even then.

## Not run

- T4 soak: NOT RUN (no soak run for a compiler codegen change of this size).
- RP2040 `scripts/rp2040/accept.py`: NOT RUN (RP2040 image not exercised; the
  change is to the generated user code, not to a board port).
- ESP32-C3: not applicable.
