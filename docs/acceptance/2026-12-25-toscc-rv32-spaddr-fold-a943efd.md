# toscc: fold nonzero-displacement RV32 alloca accesses in size modes

Date: 2026-12-25
Commit: `a943efd`
Target: QEMU rv32/arm (`-Oz` differential/regress/user/behavior) and host
64-program `-Oz` size survey; window checks for csc/rvm/rcc/sh

## What changed

- RV32 size-mode address folding: `rv32FoldAddrAccess` only recognised
  `0(ptr)` accesses after an `addi ptr, base, off` materialisation. It now
  parses the access displacement with `rv32SplitMem` and folds
  `addi p, base, OFF; OP x, DISP(p)` into `OP x, OFF+DISP(base)` when the total
  offset remains aligned and in the signed 12-bit range. The default `-O2`
  pipeline keeps the old zero-displacement-only fold; `rv32FoldAllocaAddrs`
  gained an internal mode flag (variadic for existing callers/tests).
- Added `TestFoldAllocaAddrsNonZeroDisplacementSizeOnly` covering both the
  default and size paths.

## Size results

| Target | `.tos` sum | vs `81361fc` | raw ELF sum | vs previous |
|---|---:|---:|---:|---:|
| RV32 | 263,681 | **-7 B (-0.003%)** | 358,292 | **-1,872 B (-0.52%)** |
| ARM | 279,753 | 0 B | 382,008 | 0 B |

The RV32 raw reduction is broad (for example `py` -1,312 B, `csa` -224 B,
`rcc` -80 B, `coremark` -64 B, `sh` -32 B), while compressed `.tos` changes are
mixed because several layouts compress worse (e.g. `csa` +153 B `.tos` after its
raw -224 B); the net `.tos` change is still -7 B.

`sh` / `rvm` at `-Oz` (`81361fc` -> `a943efd`):

| Target | Program | raw (before -> after) | `.tos` (before -> after) | clang `-Oz` raw / `.tos` |
|---|---|---:|---:|---:|
| RV32 | `sh` | 14,512 -> **14,480** (-32) | 10,872 -> **10,865** (-7) | 11,398 / 9,506 |
| RV32 | `rvm` | 16,724 -> **16,756** (+32) | 11,200 -> **11,167** (-33) | 9,862 / 8,524 |
| ARM | `sh` | 16,516 -> 16,516 | 12,162 -> 12,162 | 10,768 / 9,180 |
| ARM | `rvm` | 15,772 -> 15,772 | 11,398 -> 11,398 | 8,592 / 7,618 |

Default `-O2` recheck: RV32 306,037 B `.tos` / 440,352 B raw; ARM 335,201 B
`.tos` / 521,948 B raw, matching §136.

## Actual default windows (`csc`/`rcc`/`sh` `-Oz`, `rvm` `-O2`, 4 KiB grain)

All unchanged from §136: RV32 `csc` 120, `rvm` 40, `rcc` 132, `sh` 20 KiB; ARM
`csc` 124, `rvm` 44, `rcc` 136, `sh` 24 KiB. Same-opt clang gaps remain
RV32 120/100, 132/124, 20/16, 40/28 and ARM 124/96, 136/120, 24/16, 44/32.

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test (`-count=1`) PASS; `gofmt -l` empty; `git diff --check`
  clean; `go run ./cmd/tos build -target rv32` PASS; toscc sample compile PASS.
- `python scripts/toscc-compile-all.py --arch all --keep-log`: rv32/arm
  53/53 + 11/11 PASS.
- `python scripts/toscc-regress.py --target all --keep-log`: rv32 8 + arm 3
  PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS.
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch all --keep-log`: ALL TESTS PASS.
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (compiler
  only change, no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §137.

## Reproduce

```powershell
go build ./...; go vet ./...; go test ./... -count=1
Push-Location goc32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
go run ./cmd/tos build -target rv32
python scripts/toscc-compile-all.py --arch all
python scripts/toscc-regress.py --target all
python scripts/toscc-diff.py --arch all --keep-log
python scripts/toscc-user.py --arch all --keep-log
python scripts/toscc-behavior.py --arch all --keep-log
```
