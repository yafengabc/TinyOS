# toscc/ARM: post-increment byte load in the state machine loop (round 92)

Date: 2026-12-24
Commit: `9493acc` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `core_state_transition`
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_statepostinc.go`** (`armOptimizeStatePostInc`, kill switch
  `TOSCC_NO_ARMSTATEPOSTINC`): the rewritten state loop previously loaded with
  `ldrb r6,[r8]` and then every path (normal transition, comma handler, invalid
  exit, case handlers) did `adds r8,r8,#1` before branching to the loop or
  exit:
  - replace the header load with `ldrb r6,[r8],#1` (Thumb-2 T4 post-index
    immediate; already supported by the internal assembler);
  - remove every `adds r8,r8,#1` in `core_state_transition`;
  - the NUL path is the only one that must not consume the terminator, so its
    near trampoline becomes `subs r8,r8,#1; b exit`; comma and invalid paths
    already want the pointer after the consumed byte.
  - 3 unit tests (rewrite, bad-header rejection, kill switch/Thumb-1).
  - This saves one instruction per character (the 2K state input has 660
    chars per pass, 8 passes per CoreMark iteration).

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 91 `c63046c` (`q_r111`) | 5913 / 5915 / 5915 | 5914.3 | `0x4983` | 1.422x |
| round 92 `9493acc` (`q_r112`) | **5759 / 5761 / 5759** | **5759.7** | `0x4983` | **1.382x** |

Average **-154.7 ticks (-2.62%)**.  Compressed image 12877 -> 12859 B
(-18 B).  Per-algorithm CRCs unchanged: list `0xe714`, matrix `0x1fd7`,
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r112.exe r112 2000 3 COM10
```

Kill switch for bisection: `TOSCC_NO_ARMSTATEPOSTINC`.
