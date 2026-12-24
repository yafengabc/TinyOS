# toscc/ARM: promote invariant memory loop accumulators into registers (round 99)

Date: 2026-12-24
Commit: `ccbe6e1` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark matrix inner loops
(`matrix_mul_matrix`, `matrix_mul_vect`)
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_loopacc.go`** (`armPromoteLoopAccumulators`, kill switch
  `TOSCC_NO_ARMLOOPACC`): keeps a memory-resident loop accumulator in a register
  across iterations.
  - Before:
    ```
    .Lk:
      ldrsh r1, [r4], #2
      ldrsh r3, [r2]
      adds  r2, r2, r6, lsl #1
      ldr   r12, [r9]        ; accumulator load
      mla   r0, r1, r3, r12
      str   r0, [r9]         ; accumulator write-back
      subs  r8, r8, #1
      bne   .Lk
    ```
  - After:
    ```
    movs r0, #0
    ...
    .Lk:
      ldrsh r1, [r4], #2
      ldrsh r3, [r2]
      adds  r2, r2, r6, lsl #1
      mla   r0, r1, r3, r0
      subs  r8, r8, #1
      bne   .Lk
    str   r0, [r9]
    ```
  - The pass recognizes a straight-line bottom-tested loop with one label
    entered only by fallthrough and its own back edge, one conditional back
    branch, no calls, and exactly one store (`str acc, [base,#off]`) plus the
    matching word load (`ldr tmp, [base,#off]`) at the same loop-invariant
    address. `tmp` must be a volatile register that is dead after the loop,
    `acc` must be written only by the update instruction and read only by the
    store, and the update must read `tmp` but not `acc` itself; then all `tmp`
    reads are renamed to `acc`.
  - The accumulator load is placed before the loop label; the final store is
    placed after the back edge on the exit path. If the straight-line
    preheader already stores `acc` to the same address and nothing between that
    store and the header changes `acc`, `base`, or memory, the preheader store
    and the hoisted load are both elided (the bottom-tested loop has no
    external entry and executes at least one update).
  - 5 new unit tests covering basic promotion, pre-loop reload insertion,
    unsafe-shape rejection (second store, accumulator clobber, temporary use
    after update, external branch into header, temporary live after loop, base
    changed), preheader clobber fallback, and kill switches.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 98 `ae83aac` (`q_r122`) | 5286 / 5287 / 5287 | 5286.7 | `0x4983` | 1.272x |
| round 99 `ccbe6e1` (`q_r123`) | **5167 / 5166 / 5166** | **5166.3** | `0x4983` | **1.243x** |

Average **-120.3 ticks (-2.28%)**. Compressed image 12824 -> 12812 B (-12 B).
Per-algorithm CRCs unchanged: list `0xe714`, matrix `0x1fd7`, state `0x8e3a`,
final `0x4983`.

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS; `native32`
  `go test ./... -count=1` PASS (5 new tests in `arm_loopacc_test.go`).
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r123.exe r123 2000 3 COM10
```

Kill switch for bisection: `TOSCC_NO_ARMLOOPACC`.
