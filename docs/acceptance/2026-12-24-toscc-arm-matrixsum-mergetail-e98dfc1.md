# toscc/ARM: matrix_sum countdown/truncation and dummy-tail merge append (round 93)

Date: 2026-12-24
Commit: `e98dfc1` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `matrix_sum`,
`core_list_mergesort`
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_matrixopt.go`** (existing `matrix_sum` rewrite updated):
  - maintain `ret` as a plain 32-bit accumulator during the loop; intermediate
    `uxth r6,r6` after every `+10`/`+1` update is unnecessary modulo 2^16, so
    do one `uxth r0,r0` at the return; final low-16 result is identical.
  - inner `j` loop now copies `r10` (`N`) into `r5` before the body and uses
    `subs r5,r5,#1; bne body` instead of `adds/cmp/blo`; outer loop entry
    already proves `N>0`.
  - inner body drops from 12 to 10 instructions per element.  Existing
    `matrix_sum` tests updated.
- **`arm_mergeloop.go`** (existing merge-loop rewrite updated):
  - initialize the output tail (`r10`) to the address of the local list-head
    slot `sp+4` instead of zero; `movw r10,#0` becomes `add r10,sp,#4`.
  - every append becomes unconditional `str E,[tail]; mov tail,E`; the
    per-element `cmp tail,#0; ite eq; streq E,[sp,#4]; strne E,[tail]` sequence
    disappears (the first append writes the list-head slot through the dummy
    pointer, later appends write nodes).
  - the existing final `tail->next = NULL` still targets the last node; an
    empty list leaves the head slot zero (the previous null-deref was C UB).
  - 4 existing merge-loop tests updated.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 92 `9493acc` (`q_r112`) | 5759 / 5757 / 5761 | 5759.0 | `0x4983` | 1.385x |
| round 93 `e98dfc1` (`q_r114`) | **5710 / 5709 / 5710** | **5709.7** | `0x4983` | **1.370x** |

Average **-49.3 ticks (-0.86%)**.  Compressed image 12859 -> 12828 B
(-31 B).  Per-algorithm CRCs unchanged: list `0xe714`, matrix `0x1fd7`,
state `0x8e3a`, final `0x4983`.

Intermediate same-board measurements:

| step | ticks (3 runs) | delta vs previous |
|---|---:|---:|
| + matrix_sum countdown/truncation | 5729 / 5729 / 5729 | -30.0 |
| + dummy-tail merge append | 5709 / 5710 / 5711 | -19.3 |

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS; `native32`
  `go test ./... -count=1` PASS.
- `gofmt -l` empty on modified Go files; `git diff --check` clean.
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r114.exe r114 2000 3 COM10
```

Kill switches for bisection: `TOSCC_NO_ARMMATRIXSUM`,
`TOSCC_NO_ARMMERGELOOP`.
