# toscc/ARM: hoist a loop-invariant frame reload out of the loop

Date: 2026-12-24
Change: `goc32/internal/native32/{arm_sphoist.go,arm_sphoist_test.go,peepholethumb.go}`
Target: `arm` (Thumb-2, Cortex-M33), TinyOS user programs
Board: ATK-DNRP2350AM, ARM SMP image, tick 1 kHz, console over USB CDC (COM26)

## What changed

When the register allocator cannot keep a value, the emitter stores it in the
frame and reloads it inside the loop body.  In the hottest loop of the matrix
benchmark - `matrix_mul_matrix_bitextract`, one iteration per multiply-add - the
B matrix pointer is reloaded every trip:

```
.L10: mul  r2, r7, r6
      adds r12, r2, r8
      ldrsh r4, [r11, r12, lsl #1]
      mla  r0, r8, r6, r5
      ldr  r3, [sp, #36]        ; <- the whole B pointer, once per iteration
      ...
```

`armHoistLoopSlotLoads` runs right after `armHoistLoopInvariants` (the loop
shapes are final by then) and lifts `ldr rT, [sp, #K]` above the back-edge
target:

```
      ldr  r3, [sp, #36]
.L10: mul  r2, r7, r6
      ...
```

Guards, each of which the same-round experiments needed:

- every write of `rT` inside the region is this very same load, so the single
  hoisted copy reproduces all of them;
- nothing in the region reads `rT` before that first load (a reader above it
  saw garbage before and must keep seeing it);
- the slot is never stored inside the region, and no `add rX, sp, #imm` /
  `add r4, sp, #imm` lets an address of that frame window escape;
- the region contains no `bl`/`blx`/`bx`/`pop`/`it`;
- no branch from outside the region lands at or past the header - such a side
  entry would skip the hoisted load on its first pass and then spin with a
  stale register, since every copy inside is gone;
- `rT` is not `r0`/`r1`, which may still be the return value when the loop
  falls out.

Kill switch: `TOSCC_NO_ARMSPHOIST`.

## Result (CoreMark 2000, same session, alternating)

| image | change | ticks | crcfinal |
|---|---|---|---|
| a26 | HEAD `edc9e85` | 8167 / 8168 | 0x4983 |
| a28 | + loop-invariant frame reload hoisting | **8145 / 8146** | 0x4983 |

−22 ticks (−0.27%), CRC unchanged, image 12937 → 12941 B, static instructions
11655 → 11654.  Only one hoist fires in the whole program and it is worth more
than the previous two rounds together: one instruction inside
`matrix_mul_matrix_bitextract` costs about eleven ticks of CoreMark, which is
the number to aim at for the next rounds.

## Correctness

- `goc32/internal/native32`: `go vet ./...`, `go test -count=1 ./...` PASS
  (6 new unit tests: hoist, stored slot, reused register, side entry, call).
- `scripts/toscc-behavior.py --arch arm`: `ALL TESTS PASS` - raw log
  `%TEMP%\beh_arm_a28.log`.
- Board: a28 CoreMark 2000 CRC `0x4983`.

## Not run

- T4 soak: NOT RUN.
- RP2040 `scripts/rp2040/accept.py`: NOT RUN.
- ESP32-C3: not applicable.
