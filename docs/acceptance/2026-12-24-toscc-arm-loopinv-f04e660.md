# toscc/ARM: hoist loop-invariant `mul` and address chains (round 83)

Date: 2026-12-24
Commit: `f04e660` (code); baseline cleanup `ee6aac5` (`gofmt`)
Target: `arm` (Cortex-M33 / Thumb-2), TinyOS user programs
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, 2000-iteration CoreMark uploaded as `.tos` only (no reflash)

## What changed

`matrix_mul_matrix_bitextract`'s inner loop is unrolled twice and its 12
remaining untouched registers leave no allocator slot for two values that are
invariant across the k loop:

```
mul  r2, r7, r6             ; i*N
...
adds r12, r2, r5            ; i*N + j
adds r2, r9, r12, lsl #2    ; &C[i*N+j]
```

The earlier `armHoistLoopInvariants` refuses both because their destinations
have other writers in the loop.  Two new conservative text passes
(`goc32/internal/native32/arm_loopinv.go`) run last in `emitFunc`, after every
existing peephole/fold pass (they deliberately keep a volatile register live
across a loop label; earlier passes assume volatile values die at labels):

- `armHoistLoopMulScratchRet`: moves the repeated `mul rD, rA, rB` above the
  header into a volatile scratch register unused in the loop and absent from
  the rest of the function after its first `.L` label (and not `r1` when the
  function returns a 64-bit value).  Reads of `rD` between the mul and its next
  write are rewritten to the scratch; the mul copies are deleted.
- `armHoistLoopAddrSeq`: moves an adjacent
  `adds rT,rA,rB` / `adds rD,rC,rT,lsl #S` pair to the header once and keeps
  `rD` as the carried value.  Guards cover invariant sources, a single writer
  of `rD`, `rT` overwritten before any read/branch, no `r0/r1` return-register
  carry, dead flags at entry and after the removed pair, no external loop
  entry, no calls/multi-register accesses, and no other writer of `rD`.

Also adds the missing flag-liveness guard to the existing
`armHoistLoopInvariants` `adds` hoist (it could previously move an `adds` whose
flags were read by a branch before the next flag setter).  Kill switches:
`TOSCC_NO_ARMLOOPMUL`, `TOSCC_NO_ARMLOOPADDR`.

Result on `matrix_mul_matrix_bitextract`: 15 -> 12 instructions per element
(3 instructions saved per k iteration); image 12876 -> 12880 B (+4 B hoist
prologue); every other CoreMark function is unchanged (`-S` comparison).

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | CRC | vs clang `-O2` |
|---|---:|---|---:|
| clang `/bin/coremark` | 4158 | 0x4983 | 1.000x |
| baseline `/bin/q_base` (`7f62c419` line) | 8020 / 8021 / 8022 | 0x4983 | 1.929x |
| `/bin/q_r83` (`f04e660`) | **7854 / 7855 / 7854** | 0x4983 | **1.889x** |

-167 ticks (-2.08%); both binaries report the same CoreMark CRC (`0x4983`),
`seedcrc/crclist/crcmatrix/crcstate` unchanged.  Only `.tos` files were
uploaded with `tos deploy`; the board image was not reflashed.

## Correctness / gates

- `goc32/internal/native32`: `go test ./... -count=1` PASS; 12 new unit tests
  cover mul hoist/rewrites, live scratch rejection, call/external-entry
  rejection, address-pair hoist, extra writer/flag-reader/temp-read rejection,
  wide-return r1 refusal, return-register refusal, kill switches, and the
  `adds` flag guard in `armHoistLoopInvariants`.
- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
  Skips (5): `TestLittlefsImageRoundTrip` (zig absent),
  `TestELFToMini` / `TestMiniHeaderFields` / `TestMiniSizesAll` / `TestCorruptDetected`
  (no built i386 user program in `build/user`; external build artifact).
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `gofmt -l` tracked Go empty (after `ee6aac5` normalized existing baseline
  formatting violations).
- `toscc-compile-all.py --arch arm`: PASS 53/53 top-level + 11/11 directories.
- `toscc-regress.py --keep-log`: PASS rv32 8 + arm 3 artifacts.
- `toscc-user.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-behavior.py --arch arm --keep-log`: ALL TESTS PASS (clears the
  pending round-82 behavior-gate debt; also covers `obj.ARMB` forwarding).
- `toscc-diff.py --arch arm`: full run fails pre-existing on
  `tests/toscc_diff/funcs.c` (`main: unknown local %t80`), reproduced on
  baseline `ee6aac5` with this round stashed.  Excluding `funcs`: PASS
  32 samples / 128 artifacts / 64 pairs.
- T1 image matrix: NOT RUN (compiler-only change, no kernel/target/config).
- T2 kernel smoke/soak: NOT RUN (compiler-only change); QEMU user-program
  behavior/regress/user gates PASS above.
- T4 soak / RP2040 accept / ATK real-board / ESP32-C6 / RP2350-RV32: NOT RUN.

## Review notes from takeover

- Parent `7f62c419` failed T0 `gofmt -l` on 40 tracked Go files (missing
  newlines/trailing blanks, one merged `case` line in `as/thumb.go`);
  normalized in separate commit `ee6aac5`.  No code semantics changed.
- Full `toscc-diff --arch arm` fails pre-existing on `funcs.c` at baseline
  (`ee6aac5`), unrelated to this round; recorded in `docs/OPEN-ITEMS.md`.
- Existing `armFoldMovesRet` MLA fold trusts `armReadBeforeWrite`, which treats
  volatile values as dead at labels.  Running it after a cross-label invariant
  hoist miscompiles (`mul r1` folded into `mla` while later reads of `r1`
  remain).  This round's passes run after all folds, so they are safe; the
  latent pass-order hazard for the older `armHoistLoopInvariants` is recorded
  in `OPEN-ITEMS.md`.

## Reproduce

```powershell
go test ./... -count=1
Push-Location goc32; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go test ./... -count=1; Pop-Location
python scripts/toscc-compile-all.py --arch arm --keep-log
python scripts/toscc-regress.py --keep-log
python scripts/toscc-user.py --arch arm --keep-log
python scripts/toscc-behavior.py --arch arm --keep-log
python scripts/toscc-diff.py --arch arm --sample funcs   # pre-existing FAIL
# remaining samples exclude funcs: PASS 32/128/64
python build/tmp-size/cm_run.py build/tmp-size/tos-r83f.exe r83f 2000 3 COM10
```
