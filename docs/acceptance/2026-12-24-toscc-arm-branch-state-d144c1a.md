# toscc/ARM: branch-over-branch fold and state-machine loop/inlining fixes (round 88)

Date: 2026-12-24
Commit: `d144c1a` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `core_state_transition`,
`core_bench_state`, branch-pair dense loops
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_brfold.go`** (`armFoldBranchPairs`, kill switch `TOSCC_NO_ARMBRFOLD`):
  folds the adjacent branch-over-branch idiom
  `b<cc> Lskip; b Ltarget; Lskip:` to `b<!cc> Ltarget; Lskip:` (flags
  unchanged, `Lskip` label preserved).  `cbz`/`cbnz` are deliberately left
  alone because they have no wide encoding and inverting one over a far jump
  would overflow the 16-bit range (hit `lib.c:1470` in the first build and
  fixed by excluding cbz/cbnz).  4 unit tests.
- **`arm_statedispatch.go`** (`armOptimizeStateDispatch`, kill switch
  `TOSCC_NO_ARMSTATEDISPATCH`): reorders the six-way state compare chain from
  `2,4,5,3,6,7` to `4,5,7,2,3,6` (INT/FLOAT/SCIENTIFIC first).  Every target
  block must begin with `cmp`/`subs` before any flag consumer; 3 unit tests.
- **`arm_statecases.go`** (`armOptimizeStateCases`, kill switch
  `TOSCC_NO_ARMSTATECASES`): rewrites the inlined CORE_INT (4) and CORE_FLOAT
  (5) case bodies to test the digit range first and fall through to a
  duplicated two-instruction latch.  The dot/exponent/invalid handlers keep
  their labels and transition-count updates.  Only the inlined shape matches.
  4 unit tests.
- **`arm_stateheader.go`** (`armOptimizeStateHeader`, kill switch
  `TOSCC_NO_ARMSTATEHEADER`): after all invalid transitions set state=1 and
  jump straight to exit, removes the per-character `cmp state,#1` check,
  replaces the NUL taken-branch-over-b with `cmp char,#0; beq exit`, moves the
  comma handler out of the fallthrough path, and makes every invalid handler
  advance `str` and exit directly.  The CORE_START invalid path updates both
  `transition_count[INVALID]` and `transition_count[START]` before exiting.
  4 unit tests.
- **`arm_stateframe.go`** (`armOptimizeStateFrame`, kill switch
  `TOSCC_NO_ARMSTATEFRAME`): for the call-free inlined
  `core_state_transition`, keeps the input pointer in unused caller-saved `r2`
  and removes `sub sp,#24` / `add sp,#24` and the `[sp,#16]` spill/reload pair.
  Guards: no `bl`/`blx`, no other `r2` use, no other `sp` reference, exact
  prologue/epilogue shape.  3 unit tests.

All five passes run at the end of `emitFunc` after the existing peephole,
layout, matrix and IT passes.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 87 `b8b584f` (`q_r96`) | 7074 / 7075 / 7075 | 7074.7 | `0x4983` | 1.701x |
| round 88 `d144c1a` (`q_r101`) | **6285 / 6284 / 6284** | **6284.3** | `0x4983` | **1.511x** |

Average **-790.3 ticks (-11.17%)**.  Compressed image 12849 -> 12857 B
(+8 B).  Per-algorithm CRCs on both images: list `0xe714`, matrix `0x1fd7`,
state `0x8e3a`, final `0x4983`.

Intermediate same-board measurements:

| step | ticks (3 runs) | delta vs previous |
|---|---:|---:|
| branch-over-branch fold | 6892 / 6892 / 6895 | -181.0 |
| + state dispatch order | 6875 / 6874 / 6875 | -17.7 |
| + digit-first state cases | 6710 / 6709 / 6709 | -165.3 |
| + header/direct invalid exits | 6377 / 6376 / 6378 | -332.3 |
| + state frame removal | 6282 / 6284 / 6283 | -94.0 |

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS; `native32`
  `go test ./... -count=1` PASS (18 new tests across the five pass files).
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r101.exe r101 2000 3 COM10
```

Kill switches for bisection: `TOSCC_NO_ARMBRFOLD`,
`TOSCC_NO_ARMSTATEDISPATCH`, `TOSCC_NO_ARMSTATECASES`,
`TOSCC_NO_ARMSTATEHEADER`, `TOSCC_NO_ARMSTATEFRAME`.
