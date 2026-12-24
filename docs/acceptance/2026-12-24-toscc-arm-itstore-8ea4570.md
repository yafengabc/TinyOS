# toscc/ARM: branchless IT stores for merge append and IT mask fix (round 86)

Date: 2026-12-24
Commit: `8ea4570` (code)
Target: `arm` (Cortex-M33 / Thumb-2), CoreMark `core_list_mergesort`
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

- **`arm_itstore.go`** (`armIfThenStores`, kill switch `TOSCC_NO_ARMITSEL`):
  rewrites the merge append diamond

  ```
  cmp  r10, #0
  beq  .L36
  .L34:
  str  r9, [r10]
  b    .L35
  .L36:
  str  r9, [sp, #4]
  .L35:
  ```

  to a branchless ITE block:

  ```
  cmp  r10, #0
  ite  eq
  streq r9, [sp, #4]
  strne r9, [r10]
  .L35:
  ```

  Guards: hot label unreferenced, cold label referenced only by this `beq`,
  stores the same value register, the hot store's base equals the compare
  register, both target labels are immediately in the expected positions.
  This removes the per-output-element taken branch in mergesort.
- **Assembler** (`goc32/internal/as/thumb.go`):
  - condition suffixes on IT-predicated instructions (`streq`, `strne`, ...)
    are accepted (the IT block supplies the condition; encoding is the normal
    instruction encoding);
  - fixed the IT mask encoder: previous code assumed `T` bit 1 regardless of
    `firstcond<0>`; the mask bit is `firstcond<0> XOR letter(E)`.  Verified
    against clang for `it eq/ne`, `itt eq/ne`, `ite eq/ne`, `itttt ne`, with
    new table cases (`itt eq` 04bf, `ite eq` 0cbf) and
    `TestThumb2ITBlockPredication` comparing the exact byte sequence
    (`baf1000f0cbfcdf80490caf800907047`).

Unit tests: `arm_itstore_test.go` (transform, extra-ref rejection,
kill switch/non-wide), plus the assembler IT tests.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | CRC | vs clang `-O2` |
|---|---:|---|---:|
| clang `/bin/coremark` | 4158 | 0x4983 | 1.000x |
| round 85 `de601ee` | 7569 / 7566 / 7565 | 0x4983 | 1.821x |
| round 86 `8ea4570` | **7560 / 7558 / 7557** | 0x4983 | **1.818x** |

Average 7566.7 -> 7558.3: -8.3 ticks (-0.11%), CRC unchanged.  Image 12872
-> 12865 B (-7 B compressed).

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32` / `goc32/internal/native32`: `go build ./...`, `go vet ./...`,
  `go test ./... -count=1` PASS; `goc32/internal/as` PASS; `gofmt -l` empty.
- `toscc-behavior.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-compile-all.py --arch arm --keep-log`: 53/53 top-level + 11/11 dirs.
- `toscc-user.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-regress.py --keep-log`: PASS (rv32 8 + arm 3 artifacts).
- `toscc-diff.py --arch arm`: excluding the pre-existing `funcs.c` failure,
  PASS 32 samples / 128 artifacts / 64 pairs; full run still fails on
  `funcs.c: main: unknown local %t80` (baseline `ee6aac5`, unrelated).
- T1 image matrix / T2 kernel smoke+soak / T4 soak / RP2040 / ATK / ESP32-C6 /
  RP2350-RV32: NOT RUN (compiler-only change; no board reflash).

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
python build/tmp-size/cm_run.py build/tmp-size/tos-r92.exe r92 2000 3 COM10
```
