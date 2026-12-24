# toscc/ARM: tight same-state digit loops in the state machine (round 94)

Date: 2026-12-24
Commit: `1b3ea81` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `core_state_transition`
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_statefastloop.go`** (`armOptimizeStateFastLoops`, kill switch
  `TOSCC_NO_ARMSTATEFAST`): after the post-increment state loop, the digit
  handling for `CORE_INT`, `CORE_FLOAT` and `CORE_SCIENTIFIC` returned to the
  general loop header (NUL check, comma check, full state dispatch chain) for
  every digit.  Replace it with a tight same-state digit loop:
  ```
  fast:
    ldrb r6,[r8],#1
    cmp  r6,#0; beq near_exit
    cmp  r6,#44; beq comma
    subs r0,r6,#48; cmp r0,#9; bhi invalid_handler
    b    fast
  ```
  The first digit still enters through the normal state block; NUL, comma and
  non-digit characters leave through the same handlers as before.  `cbz r6`
  cannot be used for the backward target to the near NUL trampoline (Thumb
  cbz/cbnz are forward-only; an initial build hit
  `cbz target out of range (-120)`), so the fast loop uses
  `cmp r6,#0; beq near_exit`.  3 unit tests; states whose digit check
  transitions to another state (S1/EXPONENT) are left untouched.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 93 `e98dfc1` (`q_r114`) | 5708 / 5708 / 5711 | 5709.0 | `0x4983` | 1.373x |
| round 94 `1b3ea81` (`q_r115`) | **5560 / 5559 / 5558** | **5559.0** | `0x4983` | **1.348x** |

Average **-150.0 ticks (-2.63%)**.  Compressed image 12828 -> 12879 B
(+51 B).  Per-algorithm CRCs unchanged: list `0xe714`, matrix `0x1fd7`,
state `0x8e3a`, final `0x4983`.

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS; `native32`
  `go test ./... -count=1` PASS (3 new tests).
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r115.exe r115 2000 3 COM10
```

Kill switch for bisection: `TOSCC_NO_ARMSTATEFAST`.
