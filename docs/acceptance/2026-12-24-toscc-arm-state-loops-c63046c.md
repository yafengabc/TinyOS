# toscc/ARM: state-loop header/dispatch and core_bench_state cleanup (round 91)

Date: 2026-12-24
Commit: `c63046c` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `core_state_transition`,
`core_bench_state`
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_stateheader.go`** (existing pass, updated): the loop header's
  `cmp char,#0; beq exit` becomes `cbz char, .Lnear_exit`, with a
  two-instruction trampoline `b exit` placed after the comma handler (within
  the Thumb cbz forward range).  Saves one instruction on every state-machine
  character. 4 existing state-header tests updated.
- **`arm_statedispatch.go`** (order change): reorders the state compare chain
  from `4,5,7,2,3,6` to `5,4,2,3,7,6`, based on the measured character-state
  distribution of the 2K state buffer (`FLOAT 207`, `INT 203`, `START 128`,
  `S1 54`, `S2 24`, `SCIENTIFIC 23`, `EXPONENT 21` chars).  3 existing tests
  updated.
- **`arm_benchstate.go`** (`armOptimizeBenchState`, kill switch
  `TOSCC_NO_ARMBENCHSTATE`): keeps `final_counts` (sp+48) and `track_counts`
  (sp+84) bases in callee-saved `r10`/`r11` across both token loops, replaces
  the emitter's three dead entry address computations with the two base
  setups, and removes the per-token temp-fstate move and base add:
  `bl core_state_transition; adds r4,r10,r0,lsl #2; ldr/adds/str`.  New
  3 unit tests.
- **Assembler fix** (`goc32/internal/as/thumb.go`): `add rd,sp,#imm` with a
  high destination register was wrongly taking the 16-bit T1 SP-add encoding,
  whose Rd field has only 3 bits.  Guard that path with `low(rd)` so high
  registers fall through to the Thumb-2 T3 immediate encoding.  Added clang
  byte checks `add r10,sp,#48` = `0df1300a`, `add r11,sp,#84` = `0df1540b`
  (and retained `add r0,sp,#48` = `0ca8`).  The first bench_state build (r110)
  miscompiled the bases and produced CRC `0x9ec6`; after this fix the same
  rewrite is correct (`0x4983`).

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | avg | CRC | vs clang `-O2` |
|---|---:|---:|---|---:|
| clang `/bin/coremark` | 4158 | 4158.0 | `0x4983` | 1.000x |
| round 90 `66ef026` (`q_r107`) | 6011 / 6013 / 6013 | 6012.3 | `0x4983` | 1.446x |
| round 91 `c63046c` (`q_r111`) | **5915 / 5918 / 5916** | **5916.3** | `0x4983` | **1.423x** |

Average **-96.0 ticks (-1.60%)**.  Compressed image 12885 -> 12877 B
(-8 B).  Per-algorithm CRCs unchanged: list `0xe714`, matrix `0x1fd7`,
state `0x8e3a`, final `0x4983`.

Intermediate same-board measurements:

| step | ticks (3 runs) | delta vs previous |
|---|---:|---:|
| + header cbz/trampoline | 5965 / 5967 / 5965 | -46.7 |
| + state dispatch order | 5945 / 5947 / 5945 | -20.0 |
| + bench_state + assembler fix | 5915 / 5918 / 5916 | -29.3 |

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/as` `go test ./... -count=1` PASS (2 new encoding cases);
  `native32` `go test ./... -count=1` PASS (3 new tests + updated state tests).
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
python build/tmp-size/cm_run.py build/tmp-size/tos-r111.exe r111 2000 3 COM10
```

Kill switches for bisection: `TOSCC_NO_ARMSTATEHEADER`,
`TOSCC_NO_ARMSTATEDISPATCH`, `TOSCC_NO_ARMBENCHSTATE`.
