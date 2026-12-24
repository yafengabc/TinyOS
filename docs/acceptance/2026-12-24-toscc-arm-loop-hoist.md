# toscc/ARM: hoist loop-invariant `mul` / `adds` out of the innermost loop

Date: 2026-12-24
Change: `goc32/internal/native32/{arm_loophoist.go,arm_loophoist_test.go,peepholethumb.go}`
Target: `arm` (Thumb-2, Cortex-M33), TinyOS user programs
Board: ATK-DNRP2350AM, ARM SMP image, tick 1 kHz, console over USB CDC (COM26)

## What changed

`armHoistLoopInvariants` runs at the end of the peephole chain, after rotation,
pointerization and unrolling have fixed the loop shapes.  It looks for a
backward branch (the shape every earlier pass leaves behind), takes the region
from the branch target to the branch, and lifts a loop-invariant definition
above it:

```
.L10: mul  r2, r7, r6      ; r7, r6 unused as destinations anywhere in the loop
      add  r12, r2, r5
      ...
```
becomes
```
      mul  r2, r7, r6
.L10: add  r12, r2, r5
      ...
```

Guards, all of which had to be there for the pass to be safe:

- the destination is a volatile register (`r0-r3`, `r12`) and every write of it
  inside the loop is this very same instruction - otherwise the copy that the
  loop re-does for another purpose would be destroyed;
- the source registers are never written inside the loop;
- no branch from outside the loop lands at or inside it (a side entry would
  skip the hoisted definition on its first pass);
- no `bl`/`blx`/`pop` inside the loop (a call clobbers the volatile register);
- for `adds`, which sets flags, a flag-setting instruction must sit between the
  insertion point and the first conditional branch.  A rotated loop has its
  exit test above the body label, so this usually holds; if not, the `adds`
  stays where it was.

Kill switch: `TOSCC_NO_ARMLOOPHOIST`.

## Result (CoreMark 2000, same session, alternating)

| image | change | ticks | crcfinal |
|---|---|---|---|
| a15 | HEAD `e615da1` | 8184 / 8185 | 0x4983 |
| a22/a23 | + loop-invariant hoisting | **8171 / 8172** | 0x4983 |

−13 ticks (−0.16%), CRC unchanged.  Text 19348 → 19268 B, image 12951 →
12932 B.  Instruction counts: `core_state.s` 503 → 488, `core_matrix.s`
514 → 513.

The matrix inner loop itself did **not** change: it reuses `r2` for the
`ldrsh` result, so `mul r2, r7, r6` fails the "every write is this
instruction" rule.  What did hoist are the address chains in
`matrix_mul_vect`, `core_init_matrix` and `core_init_state`.

## Correctness

- `goc32/internal/native32`: `go vet ./...`, `go test -count=1 ./...` PASS
  (6 unit tests: hoist, clobbered destination, side entry, call, flag kill,
  kill switch).
- `scripts/toscc-behavior.py --arch arm`: `ALL TESTS PASS` - raw log
  `%TEMP%\beh_arm_a22.log`.
- Board: a22 CoreMark 2000 CRC `0x4983`, identical to clang.

## Rejected in the same round (all removed, no residue)

1. **Branch inversion** (`b<cond> .Lthen` + `b .Lelse` + `.Lthen:` → inverted
   single branch), 25 sites: text 19492 → 19332 B only, because the inverted
   conditional branch left the ±127 narrow encoding and widened to 32 bits.
   Board a16 = 8198 / 8198 against a15 = 8184 / 8185: **+14 ticks**.
2. **Parameter register threshold 3 → 2**: gives `core_state_transition` a
   register for its `char **start` parameter and removes both stack accesses
   (`push {r5..r9}` + `mov r9, r0` instead of `str`/`ldr [sp,#16]`), but the
   extra callee-saved push/pop costs more than the two loads save.  Board a20 =
   8196 / 8197 against a15 = 8184 / 8185: **+12 ticks**.
3. **Folding `adds rT, rB, rI, lsl #k` into the access mode**: the hot shapes
   all clobber one of the three operands (`ldr r12, [r3]` overwrites the index,
   `ldr r0, [r4]` overwrites the base), so nothing folded in CoreMark and the
   text size did not move.  Dropped.

## Not run

- T4 soak: NOT RUN.
- RP2040 `scripts/rp2040/accept.py`: NOT RUN.
- ESP32-C3: not applicable.
