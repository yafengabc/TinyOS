# toscc/ARM: unroll CRC table wrappers into straight-line byte steps (round 98)

Date: 2026-12-24
Commit: `ae83aac` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `core_util.c` CRC wrappers
(`crcu16` / `crcu32`)
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_crcwrap.go`** (`armCrcUnrollWrappers`, called at the end of
  `EmitARM` on wide targets):
  - Port of the RV32 wrapper expansion idea to the ARM instruction shapes.
    After `armCrcTableIdiom` turns `crcu8` into the table leaf, the pass
    recognizes wrappers whose whole body is byte extraction / CRC shuffling
    around calls to that leaf (or to a resolved forwarder such as
    `crc16: goc32jmp crcu16`), and replaces the wrapper body with 2 or 4
    unrolled table steps in caller-saved `r0-r3`:
    ```
    mov r2, r0
    uxth r1, r1
    ldr r3, =__toscc_crc16_tbl
    ; per byte:
    lsrs r0, r2, #(8*i)   ; eors r0, r2, r1 for i == 0
    eors r0, r0, r1
    uxtb r0, r0
    ldrh r0, [r3, r0, lsl #1]
    lsrs r1, r1, #8
    eors r1, r0, r1
    mov r0, r1
    bx lr
    ```
    This removes the wrapper's `push/sub/str...bl` frame and both call/return
    pairs. The table leaf and bare `goc32jmp` forwarders are left unchanged.
  - Soundness: a small abstract interpreter tracks byte windows of the original
    `r0` argument and the running CRC result through `movs/uxtb/uxth/asrs/lsrs`,
    word accesses to the wrapper's own `[sp,#N]` frame, and `bl` calls to a
    known table step count. A call is only accepted when `r0` is the next
    contiguous byte window and `r1` is the result after `total` bytes, so
    reordered bytes, non-frame memory side effects, extra saved registers, and
    wrong shifts are rejected.
  - Kill switches: `TOSCC_NO_CRCTABLE` (existing) or `TOSCC_NO_CRCUNROLL`.
  - 6 new unit tests: wrapper expansion shape, unrolled-body register-machine
    model vs chained table steps for 2–4 bytes, wrong-byte-order rejection,
    non-frame-store/rejected-frame tests, missing-table-leaf rejection, and
    kill switches.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 97 `e1eb6f8` (`q_r121`) | 5408 / 5409 / 5411 | 5409.3 | `0x4983` | 1.301x |
| round 98 `ae83aac` (`q_r122`) | **5288 / 5288 / 5285** | **5287.0** | `0x4983` | **1.272x** |

Average **-122.3 ticks (-2.26%)**. Compressed image 12847 -> 12824 B
(-23 B; unrolled wrapper code is larger than the tiny wrapper calls, but
the literal-pool/out-of-line code shrinks overall). Per-algorithm CRCs
unchanged: list `0xe714`, matrix `0x1fd7`, state `0x8e3a`, final `0x4983`.

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS; `native32`
  `go test ./... -count=1` PASS (6 new tests in `arm_crcwrap_test.go`).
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r122.exe r122 2000 3 COM10
```

Kill switch for bisection: `TOSCC_NO_CRCUNROLL` (also disabled by
`TOSCC_NO_CRCTABLE`).
