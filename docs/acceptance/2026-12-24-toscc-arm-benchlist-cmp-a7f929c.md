# toscc/ARM: core_bench_list loop cleanups and cmp_complex cache test (round 96)

Date: 2026-12-24
Commit: `a7f929c` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `core_bench_list`,
`cmp_complex`
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_benchlist.go`** (`armOptimizeBenchList`, kill switch
  `TOSCC_NO_ARMBENCHLIST`): simplifies the pre-sort find/reverse loop:
  - keep the `ee_s16 i` loop counter sign-extended in `r9` (drop the per-use
    `sxth` and the double `uxth` update); top comparison becomes `cmp r9,r4`.
  - found/missed/retval counters stay plain 32-bit positive integers during
    the loop (the signed find_num is at most 32767, so no 16-bit wrap is
    possible); remove per-iteration `uxth` pairs; truncate `retval` once in the
    final `found*4 - missed` formula.
  - use `[sp,#38]` directly for the info.idx field in the loop check and
    increment paths (drop pointer-slot reloads).
  - remove the redundant `cmp r0,#0` after `ands r0,r0,#1` before the branch.
  - 3 unit tests; whole rewrite is all-or-nothing on exact line matches.
- **`arm_cmpcomplex.go`** (cache test tightening): replace two separate bit-7
  masks with `ands r3,r3,r12; ands r3,r3,#128`, preserving B's loaded data in
  `r12` so the fast path only reloads A (10 instead of 12 instructions).
  Standalone board measurement was neutral (5504 vs 5505 ticks); kept for
  fewer instructions/reloads.  Existing tests updated.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 95 `4c1eb8e` (`q_r117`) | 5503 / 5507 / 5505 | 5505.0 | `0x4983` | 1.324x |
| round 96 `a7f929c` (`q_r120`) | **5469 / 5469 / 5470** | **5469.3** | `0x4983` | **1.315x** |

Average **-35.7 ticks (-0.65%)**.  Compressed image 12880 -> 12854 B
(-26 B).  Per-algorithm CRCs unchanged: list `0xe714`, matrix `0x1fd7`,
state `0x8e3a`, final `0x4983`.

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS; `native32`
  `go test ./... -count=1` PASS (3 new tests + updated cmp_complex test).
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r120.exe r120 2000 3 COM10
```

Kill switch for bench_list bisection: `TOSCC_NO_ARMBENCHLIST`.
