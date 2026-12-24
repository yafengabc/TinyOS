# toscc/IR: keep indirect-call callee locals through the optimizer

Date: 2026-12-25
Commit: `cd4049b` (code)
Target: `rv32` and `arm` QEMU (`toscc-diff`, `toscc-behavior`, `toscc-regress`,
`toscc-user`)

## What changed

- Added `calleeuse.go` helpers (`indirectCalleeNames`, `protectIndirectCallees`)
  for the IR invariant that an indirect call stores its callee as a local name
  in `Inst.Callee`, not as an operand.
- `ssaPromoteFunc`/`mem2regFunc` no longer promote a cell when a load result
  feeds an indirect call as its callee; otherwise the load is replaced by a
  global/constant and dropped while the call still names the deleted local.
- `simplifyFunc` protects cast chains feeding an indirect callee and only
  rewrites `Callee` while the resolved value is still a local.
- Added `calleeuse_test.go`. This fixes the long-standing
  `tests/toscc_diff/funcs.c` failure `main: unknown local %t80`.

## Results

- `gofmt -l` on changed Go files: empty; `git diff --check`: clean.
- Root `go build ./...`, `go vet ./...`, `go test ./... -count=1`: PASS
  (existing skips: `TestLittlefsImageRoundTrip`, `TestELFToMini`,
  `TestMiniHeaderFields`, `TestMiniSizesAll`, `TestCorruptDetected`).
- `goc32` and `goc32/internal/as` build/vet/test PASS;
  `goc32/internal/native32` build/vet/test PASS (new `calleeuse_test.go`).
- `go run ./cmd/tos build -target rv32` PASS; toscc sample compile PASS.
- `python scripts/toscc-compile-all.py --arch all`: rv32 53/53 + 11/11,
  arm 53/53 + 11/11 PASS.
- `python scripts/toscc-regress.py`: rv32 8 + arm 3 artifacts PASS.
- `python scripts/toscc-user.py --arch rv32 --keep-log`: 11 files / 11 pairs
  PASS.
- `python scripts/toscc-diff.py --arch rv32 --keep-log`: **33 samples /
  165 artifacts / 99 pairs PASS (including `funcs.c`)**.
- `python scripts/toscc-diff.py --arch arm --keep-log`: **33 samples /
  132 artifacts / 66 pairs PASS (including `funcs.c`)**.
- `python scripts/toscc-behavior.py --arch rv32 --keep-log`: **ALL TESTS
  PASS** (csc/rvm/rcc chains, coremark/floattest/mbench/smp, csa/pvm chains).
- T1/T2 kernel image matrix, T3/T4 and real-board tests
  (RP2040/ATK/Pico 2/ESP32-C6/RP2350-RV32): `NOT RUN` (compiler-only change,
  no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §127.

## Reproduce

```powershell
go build ./...; go vet ./...; go test ./... -count=1
Push-Location goc32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
go run ./cmd/tos build -target rv32
python scripts/toscc-compile-all.py --arch all
python scripts/toscc-regress.py
python scripts/toscc-user.py --arch rv32 --keep-log
python scripts/toscc-diff.py --arch rv32 --keep-log
python scripts/toscc-diff.py --arch arm --keep-log
python scripts/toscc-behavior.py --arch rv32 --keep-log
```
