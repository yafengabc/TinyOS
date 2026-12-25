# toscc: shrink `-Oz` with RV32 post-increment folding and constant 64-bit shifts

Date: 2026-12-25
Commit: `81361fc`
Target: QEMU rv32/arm (`-Oz` differential/regress/user/behavior) and host
64-program `-Oz` size survey; window checks for csc/rvm/rcc/sh

## What changed

Size-mode only (`SizeLevel > 0`); default `-O2` output is unchanged.

- RV32 post-increment fold: `rv32FoldPostInc` rewrites
  `addi tmp, src, imm; mv old, src; mv src, tmp` into
  `mv old, src; addi src, src, imm` when `tmp` is dead after the sequence by
  CFG liveness. This shape comes from `a[i++]`-style updates and was common in
  `sh` and the `lib.c` runtime. Added `TestRV32FoldPostInc*`.
- Constant 64-bit shifts: both RV32 and ARM `emitBin64` now handle constant
  shift counts directly (`0`, `1..31`, `32`, `33..63`) with straight-line
  `slli/srli/srai` or `lsls/lsrs/asrs` sequences instead of the branchy
  variable-count path. `irConstLow32` resolves a shift count through constant
  `sext`/`zext`/`trunc`/`bitcast` casts, which the front end emits for C
  64-bit shift amounts. This removes most of the 64-bit shift expansion from
  `aeabi.c` (`tos_aeabi_*`, `tos_udivmod64`) and shrinks programs that use
  64-bit arithmetic. Added `TestConstShift64LoweringSizeOnly`.
- An ARM post-increment peephole was measured and dropped before commit: it
  reduced raw bytes but regressed compressed `.tos` bytes overall due to
  alignment/compression changes.

## `-Oz` size results (64 user programs)

| Target | `.tos` sum | vs `f935f15` | raw ELF sum | vs previous |
|---|---:|---:|---:|---:|
| RV32 | 263,688 | **-1,280 B (-0.48%)** | 360,164 | **-4,536 B (-1.24%)** |
| ARM | 279,753 | **-370 B (-0.13%)** | 382,008 | **-1,728 B (-0.45%)** |

Compared with real same-opt clang `-Oz` (fresh 64-program run):

| Target | toscc `.tos` / raw | clang `-Oz` `.tos` / raw | gap |
|---|---:|---:|---:|
| RV32 | 263,688 / 360,164 | 225,220 / 283,376 | +38,468 B (+17.08%) / +76,788 B (+27.10%) |
| ARM | 279,753 / 382,008 | 209,256 / 254,156 | +70,497 B (+33.69%) / +127,852 B (+50.30%) |

Target programs at `-Oz` (previous -> now):

| Target | Program | raw (before -> after) | `.tos` (before -> after) | clang `-Oz` raw / `.tos` |
|---|---|---:|---:|---:|
| RV32 | `sh` | 14,704 -> **14,512** (-192) | 10,925 -> **10,872** (-53) | 11,398 / 9,506 |
| RV32 | `rvm` | 16,772 -> **16,724** (-48) | 11,236 -> **11,200** (-36) | 9,862 / 8,524 |
| ARM | `sh` | 16,692 -> **16,516** (-176) | 12,234 -> **12,162** (-72) | 10,768 / 9,180 |
| ARM | `rvm` | 15,932 -> **15,772** (-160) | 11,462 -> **11,398** (-64) | 8,592 / 7,618 |

Other notable gains: RV32 `pvm` -1,424 raw / -129 tos, `coremark` -288 / -54,
`mbench` -144 / -51, `xfer` -144 / -46, `csc` -144 / -30; ARM `pvm` -656 / -71,
`mbench` -208 / -23, `coremark` -192 / -14, `sleep` -176 / -67, `csc` -160 / -59.

Default `-O2` recheck: RV32 raw 440,352 B / `.tos` 306,038 B (the single-byte
`.tos` difference is the pre-existing nondeterministic `tools/` directory
build; 63/64 programs are byte-identical), ARM 335,201 B `.tos` / 521,948 B raw,
matching §135.

## Actual default windows (`csc`/`rcc`/`sh` `-Oz`, `rvm` `-O2`, 4 KiB grain)

| Target | Program | toscc (before -> after) | clang same opt |
|---|---|---:|---:|
| RV32 | `csc` | 120 -> **120 KiB** | 100 KiB |
| RV32 | `rvm` | 40 KiB | 28 KiB |
| RV32 | `rcc` | 132 KiB | 124 KiB |
| RV32 | `sh` | 20 KiB | 16 KiB |
| ARM | `csc` | 124 KiB | 96 KiB |
| ARM | `rvm` | 44 KiB | 32 KiB |
| ARM | `rcc` | 136 KiB | 120 KiB |
| ARM | `sh` | 24 KiB | 16 KiB |

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test (`-count=1`) PASS; `gofmt -l` empty; `git diff --check`
  clean; `go run ./cmd/tos build -target rv32` PASS; toscc sample compile PASS.
- `python scripts/toscc-compile-all.py --arch all --keep-log`: rv32/arm
  53/53 + 11/11 PASS.
- `python scripts/toscc-regress.py --target all --keep-log`: rv32 8 + arm 3
  PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS.
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch all --keep-log`: ALL TESTS PASS.
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (compiler
  only change, no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §136.

## Reproduce

```powershell
go build ./...; go vet ./...; go test ./... -count=1
Push-Location goc32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
go run ./cmd/tos build -target rv32
python scripts/toscc-compile-all.py --arch all
python scripts/toscc-regress.py --target all
python scripts/toscc-diff.py --arch all --keep-log
python scripts/toscc-user.py --arch all --keep-log
python scripts/toscc-behavior.py --arch all --keep-log
```
