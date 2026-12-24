# toscc/ARM: forward `mov` copies into consumers and producer destinations

Date: 2026-12-24
Change: `goc32/internal/native32/{arm_movprop.go,arm_movprop_test.go,peepholethumb.go}`
Target: `arm` (Thumb-2, Cortex-M33), TinyOS user programs
Board: ATK-DNRP2350AM, ARM SMP image, tick 1 kHz, console over USB CDC (COM26)

## What changed

The emitter moves values between registers with `mov` far more often than it
needs to, because it computes into a fixed scratch register and then copies to
the home the allocator picked.  Two shapes cover almost all of it, and both are
in the hottest loop of the matrix benchmark:

```
mul  r0, r4, r12          mul  r1, r0
mov  r10, r0        ->    ldrsh r12, [r3, r1, lsl #1]
adds r2, r2, #1           mla  r0, r4, r1, r12
```

`armPropagateMoves` rewrites them, one copy at a time, to fixpoint:

- `armForwardCopyInto` - `mov rD, rS` whose single consumer copies `rD` into an
  addressing index (`ldrsh r12, [r3, r1, lsl #1]`), an `mla` multiplier or
  accumulator slot, or a plain 2-operand `adds`/`cmp`, and `rD` is dead after
  that consumer: the consumer reads `rS` directly and the `mov` goes away.
  `mla Rd, Rn, Rm, Ra` additionally requires `Rd != Rn` and `Rd != mov`'s
  destination, so folding the `mov` into the accumulator slot cannot clobber the
  product or the multiplicand on the way in.
- `armRenameProducerThroughCopy` - `mul`/`mla`/`mls` writing `rS`, immediately
  followed by `mov dst, rS` with `rS` dead afterwards: the producer is retargeted
  at `dst` and the `mov` disappears.  Only strided/branch-free bodies are
  touched, so a `dst` that a later iteration needs is never at risk.

Liveness is `armDeadAfter`: a write of the register later in the same block
kills the value; reaching a label or a branch only counts as dead for the
volatile registers `r0`-`r3`/`r12`, while a callee-saved register needs an
explicit write, because a later iteration of the enclosing loop may read it
across the back edge.

Kill switch: `TOSCC_NO_ARMMOVPROP`.

## Result (CoreMark 2000, same session, alternating)

| image | change | ticks | crcfinal |
|---|---|---|---|
| a28 | HEAD `3a5760e` | 8145 / 8146 | 0x4983 |
| a29 | + `mov` forwarded into index / `mla` slots | **8028 / 8029** | 0x4983 |
| a30 | + producer renamed through `mov dst, rS` | **7986 / 7987** | 0x4983 |

−117 then −42 ticks (−1.96% total).  The inner loop of
`matrix_mul_matrix_bitextract` drops from 18 to 15 instructions per copy, and
those three copies happen to be worth more than the eleven ticks an average
instruction in that loop costs.

## Correctness

- `goc32/internal/native32`: `go vet ./...`, `go test -count=1 ./...` PASS
  (7 new unit tests: index copy, `mla` slots, producer rename, live copy,
  callee-saved liveness, label boundary, `small`).
- `scripts/toscc-behavior.py --arch arm`: `ALL TESTS PASS` - raw log
  `%TEMP%\beh_arm_a31.log`.  The log was produced on the tree that also carries
  the `ubfx` round (both passes are inert for each other), so it gates both.
- Board: a29 8028/8029, a30 7986/7987, CRC `0x4983` on both.

## Not run

- T4 soak: NOT RUN.
- RP2040 `scripts/rp2040/accept.py`: NOT RUN.
- ESP32-C3: not applicable.
