# toscc/ARM: fold `shift`+`and` into a bitfield extract (`ubfx`)

Date: 2026-12-24
Change: `goc32/internal/native32/{arm_bitfield.go,arm_bitfield_test.go,peepholethumb.go}`,
`goc32/internal/as/{thumb.go,as_test.go}`
Target: `arm` (Thumb-2, Cortex-M33), TinyOS user programs
Board: ATK-DNRP2350AM, ARM SMP image, tick 1 kHz, console over USB CDC (COM26)

## What changed

`(x >> k) & mask` with a contiguous mask is a bitfield extract, and ARMv7-M has
one instruction for it.  The emitter only ever sees the shift and the AND
separately, so the pair was emitted as two instructions:

```
asrs r0, r10, #2
ands r4, r0, #15      ; -> ubfx r4, r10, #2, #4
```

CoreMark's `matrix_mul_matrix_bitextract` does exactly this twice per
multiply-add (`low 4 bits` and `bits 5..11` of the product), so four
instructions per iteration pair were being spent where two suffice.

`armShrinkBitfields` (new pass, runs next to the extend cleanup) folds the pair
when:

- the AND's mask is `(1<<w)-1` for some `w >= 1`, and `k + w <= 32`;
- the shifted register is either the AND's own destination or dead after it
  (`armDeadAfter`);
- no reader of the AND's flags - conditional branch, `cbz`/`cbnz` - appears
  before the next flag-setting instruction, because `UBFX` does not set flags
  (`armFlagsUnusedAfter`).

The assembler gained `ubfx`/`sbfx Rd, Rn, #lsb, #width` (Thumb-2 only), with
range checks `lsb 0..31`, `width 1..32`, `lsb+width <= 32`.  Both encodings were
taken from clang rather than from memory and are pinned in `as_test.go`:

| instruction | bytes |
|---|---|
| `ubfx r0, r0, #2, #4` | `f3c0 0083` |
| `ubfx r0, r0, #5, #7` | `f3c0 1046` |
| `ubfx r0, r0, #11, #2` | `f3c0 20c1` |
| `sbfx r0, r0, #0, #4` | `f340 0003` |
| `ubfx r4, r10, #2, #4` | `f3ca 0483` |

H1 = `0xF3C0|Rn` (SBFX `0xF340|Rn`), H2 = `(lsb>>2)<<12 | Rd<<8 | (lsb&3)<<6 |
(width-1)`.

The rewrite is size-neutral (two 16-bit instructions become one 32-bit one) and
removes a dependent shift from the critical path.

Kill switch: `TOSCC_NO_ARMBITFIELD`.

## Result (CoreMark 2000, same session, alternating)

| image | change | ticks | crcfinal |
|---|---|---|---|
| a30 | HEAD before this round | 7986 / 7987 | 0x4983 |
| a31 | + `ubfx` folding (15 sites) | **7948 / 7949** | 0x4983 |

−38 ticks (−0.48%), image 12946 → 12938 B, and the two hot-loop pairs alone
account for it: four instructions disappear from
`matrix_mul_matrix_bitextract`, two per unrolled copy.

## Correctness

- `goc32/internal/as`: `go test -count=1 .` PASS, including the five new
  encoder cases above.
- `goc32/internal/native32`: `go vet ./...`, `go test -count=1 ./...` PASS
  (6 new unit tests: both folds, live shifted register, flag consumer,
  non-contiguous mask, over-wide mask).
- `scripts/toscc-behavior.py --arch arm`: `ALL TESTS PASS` - raw log
  `%TEMP%\beh_arm_a31.log` (shared with the `mov` propagation round; both
  passes were in the tree for that run).
- Board: a31 7948/7949, CRC `0x4983`.
- `TOSCC_NO_ARMBITFIELD=1` still builds and boots (generated code falls back to
  the shift+AND pair).

## Not run

- T4 soak: NOT RUN.
- RP2040 `scripts/rp2040/accept.py`: NOT RUN.
- ESP32-C3: not applicable.
