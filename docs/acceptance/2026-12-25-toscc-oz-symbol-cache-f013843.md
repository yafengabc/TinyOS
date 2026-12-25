# toscc: cache hot global symbol addresses in -Oz frame slots

Date: 2026-12-25
Commit: `f013843` (code)
Target: QEMU rv32/arm (`-Oz` differential/regress) and host 64-program `-Oz`
size survey

## What changed

- `armHotSymbols` / `rv32HotSymbols`: count `VGlobal` operands per function;
  the 16 hottest symbols used at least 3 times get a 4-byte slot in the low
  reserved frame window.
- RV32 and ARM prologues initialise those slots once after parameter spills;
  later symbol materialisation uses a short `lw`/`ldr [sp,#off]` instead of an
  8-byte `la` pair (RV32) or 8–12-byte inline `ldr rX, =sym` literal (ARM).
- `size_test.go`: `TestHotSymbolAddressesCachedInSizeModes`.

## `-Oz` size results (64 user programs, clang `-O2` baseline)

| Target | `.tos` sum | vs clang | raw ELF sum | vs clang |
|---|---:|---:|---:|---:|
| RV32 | 295,015 | **−2.09%** | 414,300 | **+0.88%** |
| ARM | 323,345 | **−9.52%** | 482,440 | **+2.52%** |

Previous (`ea10972`) `-Oz`: RV32 `.tos` 301,881 (+0.19%) / raw 428,172
(+4.26%); ARM `.tos` 330,519 (−7.51%) / raw 509,292 (+8.23%).
Default `-O2` is unchanged from §128.

`sh`/`rvm` windows under `-Oz`: RV32 `sh` 24 KiB / `rvm` 40 KiB; ARM `sh`
32 KiB / `rvm` 40 KiB (raw 18,832 / 21,316 / 24,532 / 22,060 B).

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test (`-count=1`) PASS; `gofmt -l` empty; `git diff --check`
  clean; `go run ./cmd/tos build -target rv32` PASS; toscc sample compile PASS.
- `python scripts/toscc-compile-all.py --arch all`: rv32/arm 53/53 + 11/11
  PASS.
- `python scripts/toscc-regress.py`: rv32 8 (including `-Os`/`-Oz`/
  `-Oz -no-rvc`/esp32c6 `-Oz`) + arm 3 (including `-Os`/`-Oz`) PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS (including the
  `-Oz` vs clang `-Oz` pairs).
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch all --keep-log`: ALL TESTS PASS.
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (compiler
  only change, no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §130.

## Reproduce

```powershell
go build ./...; go vet ./...; go test ./... -count=1
Push-Location goc32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
go run ./cmd/tos build -target rv32
python scripts/toscc-compile-all.py --arch all
python scripts/toscc-regress.py
python scripts/toscc-diff.py --arch all --keep-log
python scripts/toscc-user.py --arch all --keep-log
python scripts/toscc-behavior.py --arch all --keep-log
```
