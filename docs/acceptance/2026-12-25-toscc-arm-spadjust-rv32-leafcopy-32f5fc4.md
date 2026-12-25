# toscc: ARM huge-frame prologue and RV32 leaf-copy/negation size folds

Date: 2026-12-25
Commit: `32f5fc4`
Target: QEMU rv32/arm (`-Oz` differential/regress/user/behavior) and host
64-program `-Oz`/`-O2` size surveys; window checks for csc/rvm/rcc/sh

## What changed

- ARM Thumb-2 size-mode huge frames: `adjustSP` previously emitted a chain of
  16-bit `sub sp, #508` / `add sp, #508` chunks (14 instructions per side for
  `rvm`'s 7,060-byte main frame).  In `SizeLevel > 0` on Thumb-2 targets, a
  frame larger than 1,524 bytes and at most 65,535 bytes now materialises the
  amount once in caller-saved `r12` (`movw r12, #n`) and uses
  `sub sp, sp, r12` / `add sp, r12`.  Default `-O2` and ARMv6-M keep the chunked
  sequence.  Added `TestArmAdjustSPLargeFrameSizeOnly`.
- RV32 size-mode post-leaf-promotion copy cleanup: `rv32PromoteLeafSaved`
  renames callee-saved registers into caller-saved ones, which can expose
  single-use or dead copies that the earlier copy folds could not see (for
  example the 64-bit multiply paths in `rvm`).  In size mode the copy folds now
  run once more after leaf promotion; `-O2` is unchanged.
- RV32 size-mode negation fold: `rv32FoldNeg` turns
  `li D, 0; sub D, D, S` into `sub D, zero, S` when `S != D` and the
  instruction carries no comment.  This removes the zero materialisation left
  around unary negation in `fmul16`/`fdiv16` and similar code.  Added
  `TestRV32FoldNeg`, `TestRV32FoldNegSkipsSelfSource` and
  `TestRV32FoldNegSkipsComment`.

## Size results

| Target | `.tos` sum | vs `c55f1e8` | raw ELF sum | vs previous |
|---|---:|---:|---:|---:|
| RV32 | 263,400 | **-127 B (-0.05%)** | 357,820 | **-208 B (-0.06%)** |
| ARM | 279,735 | **-18 B (-0.006%)** | 381,920 | **-88 B (-0.02%)** |

RV32 changed 35 programs with a net -208 B raw / -127 B `.tos`; the largest
`.tos` gains were `py` -18, `rvm` -16, `floattest` -15, `csc` -12, `piperace`
-11 and `screen` -10, while a few layouts grew slightly (`sh` +6, `csa` +4,
`coremark` +4, `gpio` +3, `adc` +3, `edit` +3).  ARM changed five programs:
`rvm` -48 raw / -8 `.tos`, `csa` -16 / -10, `stk` -16 / -6, `deep` -8 / -3,
and `py` 0 raw / +9 `.tos`.

`sh` / `rvm` at `-Oz` (`c55f1e8` -> `32f5fc4`):

| Target | Program | raw (before -> after) | `.tos` (before -> after) | clang `-Oz` raw / `.tos` |
|---|---|---:|---:|---:|
| RV32 | `sh` | 14,448 -> 14,448 | 10,858 -> 10,864 (+6) | 11,398 / 9,506 |
| RV32 | `rvm` | 16,756 -> **16,740** (-16) | 11,171 -> **11,155** (-16) | 9,862 / 8,524 |
| ARM | `sh` | 16,516 -> 16,516 | 12,162 -> 12,162 | 10,768 / 9,180 |
| ARM | `rvm` | 15,772 -> **15,724** (-48) | 11,398 -> **11,390** (-8) | 8,592 / 7,618 |

Same-opt clang `-Oz` gaps after this change: RV32 +38,180 B `.tos` (+16.95%)
and +74,444 B raw (+26.27%); ARM +70,479 B (+33.68%) and +127,764 B (+50.27%).

Default `-O2` recheck: RV32 306,037 B `.tos` / 440,352 B raw (only `tools/`
-1 B `.tos` from the existing directory-order nondeterminism; all other
programs byte-identical) and ARM 335,201 B `.tos` / 521,948 B raw unchanged.

## Actual default windows (`csc`/`rcc`/`sh` `-Oz`, `rvm` `-O2`, 4 KiB grain)

All unchanged from §138: RV32 `csc` 120, `rvm` 40, `rcc` 132, `sh` 20 KiB;
ARM `csc` 124, `rvm` 44, `rcc` 136, `sh` 24 KiB.  Same-opt clang gaps remain
RV32 120/100, 132/124, 20/16, 40/28 and ARM 124/96, 136/120, 24/16, 44/32.

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test (`-count=1`) PASS; `gofmt -l` empty; `git diff --check`
  clean; `go run ./cmd/tos build -target rv32` PASS; toscc sample compile
  (`hello.c` -> 864 -> 719 bytes, 747-byte `.tos`) PASS.
- `python scripts/toscc-compile-all.py --arch all --keep-log`: rv32/arm
  53/53 + 11/11 PASS.
- `python scripts/toscc-regress.py --target all --keep-log`: rv32 8 + arm 3
  PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS.
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch all --keep-log`: ALL TESTS PASS.
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (compiler
  only change, no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §139.

## Reproduce

```powershell
go build ./...; go vet ./...; go test ./... -count=1
Push-Location goc32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
go run ./cmd/tos build -target rv32
Push-Location goc32; go run . ../user/hello.c -o ../build/toscc-hello.tos; Pop-Location
python scripts/toscc-compile-all.py --arch all
python scripts/toscc-regress.py --target all
python scripts/toscc-diff.py --arch all --keep-log
python scripts/toscc-user.py --arch all --keep-log
python scripts/toscc-behavior.py --arch all --keep-log
```
