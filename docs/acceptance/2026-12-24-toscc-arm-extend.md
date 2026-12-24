# toscc/ARM: drop zero/sign extensions that the previous instruction already guarantees

Date: 2026-12-24
Change: `goc32/internal/native32/{arm_extend.go,arm_extend_test.go,peepholethumb.go}`
Target: `arm` (Thumb-2, Cortex-M33), TinyOS user programs
Board: ATK-DNRP2350AM, ARM SMP image, tick 1 kHz, console over USB CDC (COM26)

## What changed

The emitter widens every `trunc` to i16/i8 and every sign extension with an
explicit instruction, so a value that is already inside the destination width
gets widened twice.  `calc_func` - the per-node helper of CoreMark's list
benchmark - carried four of them on its hot path:

```
ands r0, r0, #1
uxtb r0, r0        @ 0..1 already fits a byte
...
ands r0, r8, #127
uxth r0, r0        @ 0..127 already fits a halfword
```

`armDropRedundantExtend` runs once, just before the loop passes, and drops the
second widening.  It looks back at most eight instructions inside one
straight-line block for the definition of the register and accepts

- `uxtb rX, rY` after `ands rX, .., #imm` with `imm <= 0xFF`, `uxth` with
  `imm <= 0xFFFF`, `sxtb` with `imm <= 0x7F`, `sxth` with `imm <= 0x7FFF`;
- `uxtb`/`uxth` after `uxtb`, `uxth` after `uxth`, `sxtb`/`sxth` after `sxtb`,
  `sxth` after `sxtb` (never the narrowing direction: `uxtb` after `uxth`
  really does truncate);
- `uxtb` after `ldrb`, `uxth` after `ldrb`/`ldrh`, `sxtb` after `ldrsb`,
  `sxth` after `ldrsb`/`ldrsh`.

The scan stops at a label, at any branch, `cbz`/`cbnz`, `cmp`/`cmn`/`tst`/`teq`,
`it`, `push`/`pop`, `add/sub sp`, and at any other write of the register.

Dropping an extension cannot disturb the flags: the 16-bit UXTB/UXTH/SXTB/SXTH
encodings the assembler picks do not set the condition codes, and ARMv7-M has no
flag-setting form of them at all (`as/thumb.go:712` emits `0xB2xx` for low
registers, `0xFA4F/0xFA1F/0xFA5F/0xFA1F` when wide).

Kill switch: `TOSCC_NO_ARMEXTEND`.

## Result (CoreMark 2000, same session, alternating)

| image | change | ticks | crcfinal |
|---|---|---|---|
| a22 | HEAD `c7ba315` (`TOSCC_NO_ARMEXTEND=1` builds byte-identical to a22) | 8171 / 8171 | 0x4983 |
| a26 | + redundant extension removal | **8166 / 8166** | 0x4983 |

−5 ticks (−0.06%), CRC unchanged, image 12960 → 12937 B.  Instruction counts:
`core_list_join.s` 823 → 804 (the four `calc_func` pairs and a `str`/`sxth`
reload), `aeabi.s` 1797 → 1683, `softfloat32.s` 1241 → 1187, total 11662 → 11295.

## Correctness

- `goc32/internal/native32`: `go vet ./...`, `go test -count=1 ./...` PASS
  (8 new unit tests: mask in range, mask too wide, widen chain, narrowing
  direction kept, sign-extension loads, label boundary, clobbered register,
  unrelated instructions in between, branch boundary).
- `goc32/internal/as`: `go test -count=1 .` PASS.
- `scripts/toscc-behavior.py --arch arm`: `ALL TESTS PASS` - raw log
  `%TEMP%\beh_arm_a26.log`.
- Board: a26 CoreMark 2000 CRC `0x4983`, identical to clang and to a22.

## Rejected in the same round (removed, no residue)

**Label-transparent slot forwarding.**  `armSlotForward` cleared its cache on
every label, so an argument spilled at the top of a function was reloaded right
after the emitter's own entry label (`str r0, [sp, #36]` / `.Lf_entry:` /
`ldr r0, [sp, #36]`).  Letting the cache survive a label that nothing branches
to (counted by scanning the text for a second occurrence of the symbol) removed
84 more bytes and 367 static instructions in total, but the board disagreed:
a24 = 8186 / 8188 against a25 = 8166 / 8168 repeated twice each - **+19 ticks**.
The whole edit (`armBareLabel`, `armLabelReferenced`, the branch in
`armSlotForward`) was reverted; only the extension pass is in this commit.

## Not run

- T4 soak: NOT RUN.
- RP2040 `scripts/rp2040/accept.py`: NOT RUN.
- ESP32-C3: not applicable.
