# toscc/RV32: fix liveness, mask and address-fold miscompiles

Date: 2026-12-25
Commit: `05d1ac1` (code)
Target: `rv32` QEMU (`configs/rv32-rir.conf` and scripting image)

## What changed

- Moved `rv32PromoteLeafSaved` after all lifetime-sensitive passes: promoted
  caller-saved values can live across labels/branches, while the copy/spill
  passes assume volatile registers die at block boundaries.
- Switched RV32 copy folds, spill forwarding, address folds and mask-chain
  folds to `rv32LiveAfter` CFG liveness; fixed `ret` implicit reads of
  callee-saved registers/`sp` and call argument reads.
- Replaced the old `rv32FoldSatisfiedAndis`/`rv32RegWidths` summary with a
  CFG forward width/constant dataflow; fixed `slli/srai` being treated as a
  zero extension and made `rv32MaskCovers` require all low `w` bits set.
- Fixed `rv32FoldSubsumedMasks` store forwarding (require destination dead),
  call clobbering of volatile constants/masks, `rv32DropDeadLi` branches,
  `rv32DropDeadLoadImms` callee-saved values across calls, `rv32FixU16Shapes`
  shape guards, and `rv32FoldAllocaAddrs` exit liveness/base-clobber reads.
- Added `rv32_regress_test.go` and updated the return-value copy test in
  `rv32_copyprop_test.go`.

## Correctness / gates (final source `05d1ac1`)

- `gofmt -l` on tracked Go files: empty; `git diff --check`: clean.
- Root `go build ./...`, `go vet ./...`, `go test ./... -count=1`: PASS
  (existing skips: `TestLittlefsImageRoundTrip`, `TestELFToMini`,
  `TestMiniHeaderFields`, `TestMiniSizesAll`, `TestCorruptDetected`).
- `goc32` `go build/vet/test -count=1`: PASS; `goc32/internal/as`: PASS;
  `goc32/internal/native32` `go build/vet/test -count=1`: PASS.
- `go run ./cmd/tos build -target rv32`: PASS; toscc sample compile
  `go run . ../user/hello.c -o ../build/toscc-hello.tos`: PASS.
- `python scripts/toscc-behavior.py --arch rv32 --keep-log`: ALL TESTS PASS
  (csc/rvm/rcc chains, coremark/floattest/mbench/smp, csa/pvm chains).
- `python scripts/toscc-user.py --arch rv32 --keep-log`: ALL TESTS PASS
  (11 files, 11 pairs).
- `python scripts/toscc-compile-all.py --arch all`: rv32 53/53 + 11/11,
  arm 53/53 + 11/11 PASS.
- `python scripts/toscc-regress.py`: rv32 8 + arm 3 artifacts PASS.
- `python scripts/toscc-diff.py --arch rv32 --keep-log` excluding the existing
  `tests/toscc_diff/funcs.c` failure (`main: unknown local %t80`): PASS
  32 samples / 160 artifacts / 96 pairs; `funcs.c` alone still fails with the
  same pre-existing compile error.
- `python scripts/toscc-diff.py --arch arm --keep-log` excluding `funcs.c`:
  PASS 32 samples / 128 artifacts / 64 pairs.
- T1 image matrix, T2 kernel smoke/soak, T4 soak, and real board tests
  (RP2040 / ATK / Pico 2 / ESP32-C6 / RP2350-RV32): `NOT RUN`
  (compiler-only change, no hardware flashed).

Note: the QEMU rv32 failures were data faults from compiler miscompilation,
not the Hazard3/RP2350 PMP cross-page instruction-fetch restriction.

## Reproduce

```powershell
go build ./...; go vet ./...; go test ./... -count=1
Push-Location goc32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
go run ./cmd/tos build -target rv32
python scripts/toscc-behavior.py --arch rv32 --keep-log
python scripts/toscc-user.py --arch rv32 --keep-log
python scripts/toscc-compile-all.py --arch all
python scripts/toscc-regress.py
python scripts/toscc-diff.py --arch rv32 --keep-log
python scripts/toscc-diff.py --arch arm --keep-log
```
