# toscc/ARM: leaf cache fast paths for calc_func, cmp_complex and cmp_idx (round 90)

Date: 2026-12-24
Commit: `66ef026` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `calc_func`, `cmp_complex`,
`cmp_idx` and mergesort comparator call path
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_calcfunc.go`** (`armOptimizeCalcFunc`, kill switch
  `TOSCC_NO_ARMCALCFUNC`): adds a leaf fast path before `calc_func`'s existing
  prologue:
  - `ldrh r2,[r0]; ands r3,r2,#128; bne cached`
  - cached path: `ands r0,r2,#127; bx lr`
  - avoids the 8-register push, 48-byte frame, `pdata` reload and redundant
    bit-7 check for the cached majority; only caller-saved r2/r3 are touched
    before the slow path, so r0/r1/r2 reach the original body unchanged.
  - 3 unit tests.
- **`arm_cmpcomplex.go`** (`armOptimizeCmpComplex`, kill switch
  `TOSCC_NO_ARMCOMPLEXCACHE`): tests both `data16` bit-7 cache flags with
  `ldrh/ands/ands/ands; beq slow`.  When both are cached, returns
  `(a->data16 & 0x7f) - (b->data16 & 0x7f)` with `bx lr`, avoiding two
  `calc_func` calls and the original frame.  The slow path keeps the original
  body and arguments unchanged.  3 unit tests.
- **`arm_cmpidx.go`** (`armOptimizeCmpIdx`, kill switch
  `TOSCC_NO_ARMIDXFAST`): `cmp_idx` is called with `res==NULL` throughout
  CoreMark's second mergesort.  Fast path tests `r2==0`, rebuilds each
  `data16` as `(hi<<8)|hi` with `ldrsh/ubfx/lsls/orrs/strh` (removing the
  duplicate 16-bit load) and returns `a->idx - b->idx`, all without the
  push/frame; the original `res!=NULL` body remains after the branch.
  3 unit tests.

All three passes run at the end of `emitFunc` after the existing and earlier
rounds' passes.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 89 `7686226` (`q_r104`) | 6186 / 6186 / 6186 | 6186.0 | `0x4983` | 1.488x |
| round 90 `66ef026` (`q_r107`) | **6015 / 6013 / 6011** | **6013.0** | `0x4983` | **1.445x** |

Average **-173.0 ticks (-2.80%)**.  Compressed image 12773 -> 12885 B
(+112 B).  Per-algorithm CRCs unchanged: list `0xe714`, matrix `0x1fd7`,
state `0x8e3a`, final `0x4983`.

Intermediate same-board measurements:

| step | ticks (3 runs) | delta vs previous |
|---|---:|---:|
| + calc_func fast path | 6109 / 6112 / 6112 | -74.7 |
| + cmp_complex fast path | 6055 / 6054 / 6055 | -56.3 |
| + cmp_idx fast path | 6014 / 6013 / 6013 | -41.3 |

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS; `native32`
  `go test ./... -count=1` PASS (9 new tests across the three pass files).
- `gofmt -l` empty on modified/new Go files; `git diff --check` clean.
- `toscc-behavior.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-compile-all.py --arch arm --keep-log`: 53/53 top-level + 11/11 dirs.
- `toscc-user.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-regress.py --keep-log`: PASS (rv32 8 + arm 3).
- `toscc-diff.py --arch arm --keep-log`: excluding the pre-existing
  `tests/toscc_diff/funcs.c` failure (`main: unknown local %t80`, baseline
  `ee6aac5`), PASS 32 samples / 128 artifacts / 64 pairs; full run still fails
  only on that unrelated sample.
- T1 image matrix / T2 kernel smoke+soak / T4 soak / RP2040 / ATK / ESP32-C6 /
  RP2350-RV32 real board: NOT RUN (compiler-only change; no board reflash).

## Reproduce

```powershell
go test ./... -count=1
Push-Location goc32; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go test ./... -count=1; Pop-Location
python scripts/toscc-behavior.py --arch arm --keep-log
python scripts/toscc-compile-all.py --arch arm --keep-log
python scripts/toscc-user.py --arch arm --keep-log
python scripts/toscc-regress.py --keep-log
python build/tmp-size/cm_run.py build/tmp-size/tos-r107.exe r107 2000 3 COM10
```

Kill switches for bisection: `TOSCC_NO_ARMCALCFUNC`,
`TOSCC_NO_ARMCOMPLEXCACHE`, `TOSCC_NO_ARMIDXFAST`.
