# toscc: disable inlining for -Oz and fix sret tail-call marking

Date: 2026-12-25
Commit: `fae8f92` (code)
Target: QEMU rv32/arm (`-Oz` differential/regress) and host 64-program `-Oz`
size survey; window checks for csc/rvm/rcc/sh

## What changed

- `main.inlineLimit(t, sizeLevel)`: `sizeLevel >= 2` (`-Oz`) now returns 0, so
  `native32.InlineSmall` is skipped. The old inliner used a 40-instruction
  budget and a 240-instruction hot-loop budget, duplicating static helpers
  across call sites in csc/rcc/sh. `-Os` and default `-O2` inline budgets are
  unchanged; `TOSCC_INLINE_LIMIT` still overrides for experiments.
- `rv32TailCallFunc`: skip calls whose return type is an sret aggregate
  (`sretType(call.Ty)`). Without inlining, `csa`'s `parse_type` returns a
  28-byte `Type` via a static sret helper; the old tail-call pass marked it
  `Tail`, cleared `Dst`, and the emitter reported
  `sret call type_int without destination`.
- Added `TestRV32TailCallRejectsSretCall`.

## `-Oz` size results (64 user programs, clang `-O2` baseline)

| Target | `.tos` sum | vs clang | raw ELF sum | vs clang |
|---|---:|---:|---:|---:|
| RV32 | 275,124 | **−8.69%** | 385,520 | **−6.12%** |
| ARM | 293,132 | **−17.97%** | 409,212 | **−13.04%** |

Previous (`cb25eb3`) `-Oz`: RV32 `.tos` 286,837 / raw 402,336; ARM `.tos`
306,158 / raw 428,800. This round: RV32 −11,713 B (−4.08%) `.tos` /
−16,816 B (−4.18%) raw; ARM −13,026 B (−4.25%) `.tos` / −19,588 B (−4.57%)
raw.

Default `-O2` recheck: ARM raw 521,948 B (unchanged), `.tos` 335,201 B; RV32
raw 440,352 B (+16 B from the sret tail-call skip/order), `.tos` 306,037 B.

## Actual default windows (`csc`/`rcc`/`sh` `-Oz`, `rvm` `-O2`)

| Target | Program | toscc (before → after) | clang same opt |
|---|---|---:|---:|
| RV32 | `csc` | 128 → **124 KiB** | 100 KiB |
| RV32 | `rvm` | 40 KiB | 28 KiB |
| RV32 | `rcc` | 140 → **136 KiB** | 124 KiB |
| RV32 | `sh` | 24 → **20 KiB** | 16 KiB |
| ARM | `csc` | 132 → **128 KiB** | 96 KiB |
| ARM | `rvm` | 44 KiB | 32 KiB |
| ARM | `rcc` | 140 → **136 KiB** | 120 KiB |
| ARM | `sh` | 28 → **24 KiB** | 16 KiB |

(`rvm` uses `-O2` in normal images, so its `-Oz` window reductions do not
change its actual default window.)

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test (`-count=1`) PASS; `gofmt -l` empty; `git diff --check`
  clean; `go run ./cmd/tos build -target rv32` PASS; toscc sample compile PASS.
- `python scripts/toscc-compile-all.py --arch all`: rv32/arm 53/53 + 11/11
  PASS.
- `python scripts/toscc-regress.py`: rv32 8 (including `-Oz`/`-Oz -no-rvc`/
  esp32c6 `-Oz`) + arm 3 PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS.
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch all --keep-log`: ALL TESTS PASS.
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (compiler
  only change, no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §132.

## Reproduce

```powershell
go build ./...; go vet ./...; go test ./... -count=1
Push-Location goc32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
go run ./cmd/tos build -target rv32
python scripts/toscc-compile-all.py --arch all
python scripts/toscc-regress.py
python scripts/toscc-diff.py --arch all --keep-log
python scripts/toscc-user.py --arch all --keep-log
python scripts/toscc-behavior.py --arch all --keep-log
```
