# toscc/ARM: promote accumulators in unrolled early-exit loops (round 100)

Date: 2026-12-24
Commit: `dc009c6` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark
`matrix_mul_matrix_bitextract` inner loop
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_loopacc_unroll.go`** (`armPromoteUnrolledLoopBody`, called from
  `armPromoteLoopAccumulators` after the single-copy form fails):
  - Handles the doubled counted-loop shape emitted by `armUnrollLoops`: one
    header label, early exit branches to a common exit label after the first
    copy, a conditional back edge, and the exit label immediately after it.
  - Recognizes the same invariant word accumulator address in every copy
    (`ldr tmp, [base] ... update ... str acc, [base]`) and promotes the
    accumulator in the store-source register across the loop:
    ```
    .L10:
      ldrsh r4, [r11], #2
      ldrsh r12, [r3, r1, lsl #1]
      adds  r1, r1, r6
      mul   r10, r4, r12
      ldr   r12, [r2]             ; removed: accumulator stays in r0
      ubfx  r4, r10, #2, #4
      ubfx  r0, r10, #5, #7       ; renamed to r10 (old product is dead)
      mla   r0, r4, r0, r12       ; -> mla r0, r4, r10, r0
      str   r0, [r2]              ; removed from loop body
      subs  r8, r8, #1
      beq   .L7_accst             ; early exit through final store
      [second copy]
      subs  r8, r8, #1
      bne   .L10
    .L7_accst:
      str   r0, [r2]              ; fallthrough from bne plus early exits
    .L7:
    ```
  - A copy may reuse the accumulator as a temporary before the update; the
    clobbering live range is renamed to a register whose old value is dead
    after the clobber (cycle check over the loop body). The pre-loop
    accumulator load is inserted before the header; the final store is placed
    before the original exit label, so branches from outside the loop (e.g. a
    zero-trip guard) still skip it.
  - Strict guards: same base/offset/store-source in all copies, exactly one
    word load and store per copy, update immediately before store, no calls or
    indirect branches, no unsupported stores, branches inside the body only to
    the common exit/back edge, and tmp/clobber registers dead before the next
    definition (callee-saved rename candidates must not be live outside the
    loop beyond push/pop save lists).
  - 3 new test functions (`arm_loopacc_unroll_test.go`, including 5 unsafe
    shape rejections and kill switch).
  - Kill switch: `TOSCC_NO_ARMLOOPACC`.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 99 `ccbe6e1` (`q_r123`) | 5165 / 5165 / 5167 | 5165.7 | `0x4983` | 1.242x |
| round 100 `dc009c6` (`q_r125`) | **5127 / 5127 / 5129** | **5127.7** | `0x4983` | **1.233x** |

Average **-38.0 ticks (-0.74%)**. Compressed image 12812 -> 12811 B (-1 B).
Per-algorithm CRCs unchanged: list `0xe714`, matrix `0x1fd7`, state `0x8e3a`,
final `0x4983`.

## Negative trial recorded

A final re-run of the generic cleanup passes after all late rewrites
(`armSlotForward`, `armFoldReload`, `armFoldToFixpointRet`,
`armPropagateMoves`, `armShrinkBitfields`, `armDropRedundantExtend`,
`armShrinkFrameSpace`, `armPromoteLeafRegs`, `armCbzBranches`) removed 19 B and
a few instructions (e.g. `ubfx` in `calc_func`, `mla` in bitextract, dead
`str` in `core_bench_list`) but measured 5198/5200/5198 ticks on the board
(+32 ticks vs 5166) and was reverted.  The image/layout shift was harmful on
the board despite fewer instructions.

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS; `native32`
  `go test ./... -count=1` PASS (including new unrolled-loop tests).
- `gofmt -l` empty on modified/new Go files; `git diff --check` clean.
- `toscc-behavior.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-compile-all.py --arch arm --keep-log`: 53/53 top-level + 11/11 dirs.
- `toscc-user.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-regress.py --keep-log`: PASS (rv32 8 + arm 3).
- `toscc-diff.py --arch arm --keep-log`: excluding the pre-existing
  `tests/toscc_diff/funcs.c` failure (`main: unknown local %t80`, baseline
  `ee6aac5`), PASS 32 samples / 128 artifacts / 64 pairs.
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r125.exe r125 2000 3 COM10
```

Kill switch for bisection: `TOSCC_NO_ARMLOOPACC`.
