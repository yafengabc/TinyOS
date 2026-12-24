# toscc/ARM: direct low-byte load in core_list_find data path (round 97)

Date: 2026-12-24
Commit: `e1eb6f8` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `core_list_find`
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_listfind.go`** (`armOptimizeListFind` output updated): in the
  data16 search path, replace the node-value sequence
  ```
  ldr r0,[r5,#4]
  ldrsh r0,[r0]
  ands r2,r0,#255
  ```
  with
  ```
  ldr r0,[r5,#4]
  ldrb r2,[r0]
  ```
  The source compares `(list->info->data16 & 0xff) != info->data16`; loading
  the low byte directly is equivalent, while the hoisted search key remains a
  full `ldrsh r12,[r6]` so equality with out-of-range keys is unchanged.
  Saves 2 instructions per node in the data path.  Existing list_find unit
  test updated.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 96 `a7f929c` (`q_r120`) | 5470 / 5468 / 5470 | 5469.3 | `0x4983` | 1.315x |
| round 97 `e1eb6f8` (`q_r121`) | **5409 / 5411 / 5409** | **5409.7** | `0x4983` | **1.301x** |

Average **-59.7 ticks (-1.09%)**.  Compressed image 12854 -> 12847 B
(-7 B).  Per-algorithm CRCs unchanged: list `0xe714`, matrix `0x1fd7`,
state `0x8e3a`, final `0x4983`.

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
python build/tmp-size/cm_run.py build/tmp-size/tos-r121.exe r121 2000 3 COM10
```

Kill switch for bisection: `TOSCC_NO_ARMLISTFIND`.
