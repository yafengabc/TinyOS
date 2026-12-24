# toscc/ARM: remove stack roundtrips and duplicate loop loads (round 84)

Date: 2026-12-24
Commit: `4d0b236` (code)
Target: `arm` (Cortex-M33 / Thumb-2), TinyOS user programs
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

Two late text passes run after the invariant hoists in `emitFunc`:

- `arm_slotrt.go` (`armEliminateSlotRoundtrip`): removes a scratch-to-frame-slot
  roundtrip when the slot is used nowhere else in the function, the destination
  is untouched between the loads, and there is no branch/call/frame escape.
  In `core_list_mergesort`'s comparator call it turns

  ```
  ldr r1, [r7, #4]
  str r1, [sp, #20]
  ldr r1, [r5, #4]
  ldr r0, [sp, #20]
  ```

  into `ldr r0, [r7, #4]` + `ldr r1, [r5, #4]` (4 -> 2 instructions on every
  merge comparison).  Kill switch: `TOSCC_NO_ARMSLOTRT`.

- `arm_reload.go` (`armEliminateRedundantLoad`): removes a duplicate loop-test
  load where the second load's label has a single predecessor path through a
  short straight-line block, with no memory access/call on that path and exit
  blocks that do not read the old volatile test register or the new
  destination.  In `core_state_transition`:

  ```
  .L1:
      ldrb r0, [r8]
      cbnz r0, .L5
      b .L4
  ...
  .L2:
      ldrb r6, [r8]
  ```

  becomes `ldrb r6, [r8]; cbnz r6, .L5` and the second `ldrb` is deleted,
  saving one load per character.  Handles both leaf (`pop {…}` + `bx lr`) and
  `pop {…, pc}` epilogues because the directory/image build inlines
  `ee_isdigit` and changes the function frame.  Kill switch:
  `TOSCC_NO_ARMRELOAD`.

Unit tests: 12 new tests in `arm_slotrt_test.go` / `arm_reload_test.go`
(transform, slot reuse/escape rejection, destination clobber, call/branch
rejection, reload with straight-line paths, shared labels, memory op, exit
reads, leaf epilogue, kill switches).

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | CRC | vs clang `-O2` |
|---|---:|---|---:|
| clang `/bin/coremark` | 4158 | 0x4983 | 1.000x |
| baseline `f04e660` (round 83) | 7855 / 7853 / 7854 | 0x4983 | 1.889x |
| final `4d0b236` | **7675 / 7677 / 7676** | 0x4983 | **1.846x** |

Average 7854.0 -> 7676.0: -178 ticks (-2.27%), CRC unchanged.  Image 12880 ->
12869 B (-11 B compressed).  Intermediate runs showed the stack-roundtrip pass
alone at ~7843-7849 ticks and the duplicate-load pass at ~7672-7674 ticks.

## Rejected experiments (reverted, zero code residue)

- Table-branch (`tbh`) dispatch for `core_state_transition`'s 7-way switch
  (new `tbb/tbh` assembler encodings, `.tbhword` inline table directive, Thumb
  `.balign` NOP fill, switch pass): CRC stayed 0x4983 but CoreMark measured
  7970/7968/7969 vs 7853-7856 (**+116 ticks slower**); the extra table load
  latency/control flow loses to the emitter's existing compare ordering here.
- Cold-block sinking for `core_list_mergesort` (`.L36` / `.L33` moved to
  function end): CRC correct but 7913/7911/7915 vs 7854 (**+59 ticks slower**);
  also exposed a `cbz` range limit in `aeabi.c` before the guard was added.
  Both changes were fully reverted.

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/native32`: `go vet ./...`, `go test ./... -count=1` PASS;
  `gofmt -l` tracked and new Go sources empty.
- `toscc-behavior.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-compile-all.py --arch arm --keep-log`: 53/53 top-level + 11/11 dirs.
- `toscc-user.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-regress.py --keep-log`: PASS (rv32 8 + arm 3 artifacts).
- `toscc-diff.py --arch arm`: excluding the pre-existing `funcs.c` failure:
  PASS 32 samples / 128 artifacts / 64 pairs; full run still fails on
  `funcs.c: main: unknown local %t80` (same as baseline `ee6aac5`).
- T1 image matrix / T2 kernel smoke+soak / T4 soak / RP2040 / ATK / ESP32-C6 /
  RP2350-RV32: NOT RUN (compiler-only change; no board reflash).

## Reproduce

```powershell
python scripts/toscc-behavior.py --arch arm --keep-log
python scripts/toscc-compile-all.py --arch arm --keep-log
python scripts/toscc-user.py --arch arm --keep-log
python scripts/toscc-regress.py --keep-log
# diff excluding funcs (pre-existing funcs.c failure):
#   python scripts/toscc-diff.py --arch arm --sample <name> ...
python build/tmp-size/cm_run.py build/tmp-size/tos-final2.exe final2 2000 3 COM10
```
