# toscc/ARM: state first-char split and forward cbz fast-loop exits (round 95)

Date: 2026-12-24
Commit: `4c1eb8e` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `core_state_transition`
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_statefirst.go`** (`armOptimizeStateFirstChar`, kill switch
  `TOSCC_NO_ARMSTATEFIRST`): `core_state_transition` is called once per token
  with state initialized to CORE_START, so only the first character can ever
  observe state 0.  Split that first character into a separate entry block
  (`ldrb; cbz NUL; cmp comma; b Lstart`) before the main loop, and remove
  `cbz r5,Lstart` from the main header:
  ```
  movs r5,#0
  .Lfirst: ldrb r6,[r8],#1; cbz r6,Lnear; cmp r6,#44; beq Lcomma; b Lstart
  .L1:     ldrb r6,[r8],#1; cbz r6,Lnear; cmp r6,#44; beq Lcomma; cmp r5,#5 ...
  ```
  Saves one instruction on every non-first character.  3 unit tests.
- **`arm_statefastloop.go`** (existing same-state digit loop updated):
  replace `cmp r6,#0; beq near` (2 instructions) with `cbz r6, Lfast_near`
  (1 instruction) and add a local forward trampoline after each fast loop:
  ```
  Lfast_near:
    subs r8,r8,#1
    b exit
  ```
  This avoids the forward-only Thumb cbz limitation to the shared backward
  near label.  Existing fast-loop tests updated.
  Saves one instruction per digit inside the tight loops.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 94 `1b3ea81` (`q_r115`) | 5557 / 5561 / 5557 | 5558.3 | `0x4983` | 1.337x |
| round 95 `4c1eb8e` (`q_r117`) | **5506 / 5504 / 5504** | **5504.7** | `0x4983` | **1.324x** |

Average **-53.7 ticks (-0.97%)**.  Compressed image 12879 -> 12880 B (+1 B).
Per-algorithm CRCs unchanged: list `0xe714`, matrix `0x1fd7`, state `0x8e3a`,
final `0x4983`.

Intermediate same-board measurements:

| step | ticks (3 runs) | delta vs previous |
|---|---:|---:|
| + first-char split | 5523 / 5522 / 5521 | -36.3 |
| + forward cbz fast-loop exit | 5504 / 5505 / 5505 | -17.3 |

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS; `native32`
  `go test ./... -count=1` PASS (3 new tests + updated fast-loop tests).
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r117.exe r117 2000 3 COM10
```

Kill switches for bisection: `TOSCC_NO_ARMSTATEFIRST`,
`TOSCC_NO_ARMSTATEFAST`.
