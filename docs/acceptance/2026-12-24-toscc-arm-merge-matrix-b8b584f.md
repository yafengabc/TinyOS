# toscc/ARM: merge-loop CFG tightening and matrix loop rewrites (round 87)

Date: 2026-12-24
Commit: `b8b584f` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `core_list_mergesort`,
`matrix_sum`, `matrix_mul_matrix`
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_mergeloop.go`** (`armOptimizeMergeLoops`, kill switch
  `TOSCC_NO_ARMMERGELOOP`): rewrites the exact emitted linked-list merge loop
  around a compact compare loop (enter only while `psize>0`, `qsize>0` and
  `qptr!=0`), a p-drain loop, and a q-only path for `psize==0`.
  - After taking p, q is still known valid: loop straight back, or take q when
    psize reaches zero.
  - After taking q, test only q/qsize and fall into the p drain.
  - The original exit is required to be followed by `mov pptr, qptr; b ...`
    and the C base must be dead after the replaced loop.
  - 4 unit tests (`arm_mergeloop_test.go`).
- **`arm_matrixopt.go`** (`armOptimizeMatrixSum`, kill switch
  `TOSCC_NO_ARMMATRIXSUM`): rewrites `matrix_sum`'s inner loop:
  - hoists `ldr r2,[sp,#clip]; sxth r2,r2` before the outer loop;
  - scans `C` with a post-increment `ldr r8,[r3],#4` instead of recomputing
    `i*N+j` with `mla`;
  - maintains `ret` zero-extended to 16 bits and replaces the stack-boolean
    ternary (`movs #1/#0; str/ldr [sp,#28]; adds; uxth; uxth`) with
    `cmp r8,r11; it gt; addgt r6,r6,#1; uxth r6,r6`;
  - rotates the inner loop to a bottom-tested `blo`.
  - The emitted skeleton was 28 instructions per element (two stack accesses
    and multiple branches); the new loop executes 12 instructions per element.
  - 4 unit tests, including external-entry, bad-counter, C-base-live and
    kill-switch rejection.
- **`arm_matrixmul.go`** (`armOptimizeMatrixMul`, kill switch
  `TOSCC_NO_ARMMATRIXMUL`): rewrites `matrix_mul_matrix`:
  - C advances by one pointer per output cell (`adds r9,r9,#4` per j);
  - A's row pointer advances by `2*N` per i and is copied to a scan pointer
    per j, then post-incremented `ldrsh r1,[r4],#2` per k;
  - B's scan pointer starts at `B + 2*j` and advances by `2*N` per k;
  - k counts down from N, replacing the unrolled-by-two copies and their
    repeated `mul`/`mla` index arithmetic with one 8-instruction bottom-tested
    loop body (old body was 13 instructions per k including branch).
  - The C load/store stays inside the k loop in the same load-before-store
    order, preserving aliasing semantics.
  - 4 unit tests across rewrite, external-entry, bad-body and kill-switch.
- All three passes run at the end of `emitFunc` after existing peephole,
  layout and IT-store passes.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 86 `8ea4570` (`q_r86c`) | 7559 / 7558 / 7559 | 7558.7 | `0x4983` | 1.818x |
| round 87 `b8b584f` (`q_r96`) | **7075 / 7072 / 7073** | **7073.3** | `0x4983` | **1.701x** |

Average **-485.3 ticks (-6.42%)**.  Compressed image 12865 -> 12849 B
(-16 B).  Per-algorithm CRCs on the round-87 image: list `0xe714`, matrix
`0x1fd7`, state `0x8e3a`, final `0x4983` (matches the clang/reference values).

Intermediate same-board measurements isolate the contribution:

| step | ticks (3 runs) | delta vs previous |
|---|---:|---:|
| merge-loop rewrite only | 7530 / 7530 / 7534 | -27.0 |
| + `matrix_sum` rewrite | 7337 / 7337 / 7335 | -195.0 |
| + `matrix_mul_matrix` rewrite | 7074 / 7074 / 7073 | -262.7 |

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS; `native32`
  `go test ./... -count=1` PASS (12 new tests across the three pass files).
- `gofmt -l` empty on tracked and new Go files; `git diff --check` clean.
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r96.exe r96 2000 3 COM10
```

Kill switches for bisection: `TOSCC_NO_ARMMERGELOOP`,
`TOSCC_NO_ARMMATRIXSUM`, `TOSCC_NO_ARMMATRIXMUL`.
