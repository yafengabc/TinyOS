# toscc: RV32 size-mode leaf locals and variable 64-bit shifts

Date: 2026-12-25
Commit: `c55f1e8`
Target: QEMU rv32/arm (`-Oz` differential/regress/user/behavior) and host
64-program `-Oz` size survey; window checks for csc/rvm/rcc/sh

## What changed

- RV32 size-mode leaf register allocation: `emitFunc` still uses the default
  four-use threshold (`rv32RegVarMinUse`) for `-O2` and for non-leaf/variadic
  functions, but a non-variadic leaf in `SizeLevel > 0` now admits direct
  scalar locals with `minCount = 1`.  A leaf can keep such values in
  caller-saved registers without a save/restore pair, so store+reload pairs
  below the old threshold become cheaper than frame slots.
- RV32 variable 64-bit shifts in size mode: the low-word `32 - count` is
  emitted as `sub t6, zero, q1` (RV32 masks shift amounts to 5 bits), and the
  `32 <= count <= 63` branch drops the redundant `addi q1, q1, -32` because
  the masked count already equals `count - 32`.  Default `-O2` keeps the old
  `li t6, 32; sub t6, t6, q1` and `addi q1, q1, -32` sequence.
- Added `TestVarShift64LoweringSizeOnly` and
  `TestRV32LeafSingleUseLocalSizeOnly` covering both the default and size
  paths.
- Not kept: an ARM `armFoldAddrRegions` experiment folding repeated
  `add rX, sp, #off` regions into direct `[sp, #total]` accesses reduced ARM
  raw size by 720 B across 64 programs but increased compressed `.tos` by
  160 B (e.g. `py` +219 B, `csa` +28 B), so it was discarded.

## Size results

| Target | `.tos` sum | vs `a943efd` | raw ELF sum | vs previous |
|---|---:|---:|---:|---:|
| RV32 | 263,527 | **-154 B (-0.06%)** | 358,028 | **-264 B (-0.07%)** |
| ARM | 279,753 | 0 B | 382,008 | 0 B |

The RV32 raw reduction is broad across 35 programs (for example `sh` -32,
`msh` -16, `cpuprobe` -16, `gpio` -16, `spi` -16, `uart` -16, `i2c` -16,
`swcost` -16, `stk` -16, `py` -16, `mbench` -16, `coremark` -16, `pvm` -16,
`csc` -16).  A few layouts compress slightly worse (`floattest` +18 B `.tos`,
`rcc` +15 B, `rvm` +4 B), but the net `.tos` change is -154 B.

`sh` / `rvm` at `-Oz` (`a943efd` -> `c55f1e8`):

| Target | Program | raw (before -> after) | `.tos` (before -> after) | clang `-Oz` raw / `.tos` |
|---|---|---:|---:|---:|
| RV32 | `sh` | 14,480 -> **14,448** (-32) | 10,865 -> **10,858** (-7) | 11,398 / 9,506 |
| RV32 | `rvm` | 16,756 -> 16,756 (0) | 11,167 -> 11,171 (+4) | 9,862 / 8,524 |
| ARM | `sh` | 16,516 -> 16,516 | 12,162 -> 12,162 | 10,768 / 9,180 |
| ARM | `rvm` | 15,772 -> 15,772 | 11,398 -> 11,398 | 8,592 / 7,618 |

Same-opt clang `-Oz` gaps after this change: RV32 +38,307 B `.tos` (+17.01%)
and +74,652 B raw (+26.34%); ARM unchanged at +70,497 B (+33.69%) and
+127,852 B (+50.30%).

Default `-O2` recheck: RV32 306,038 B `.tos` / 440,352 B raw (only `tools/`
+1 B `.tos` from the existing directory-order nondeterminism; all other
programs byte-identical) and ARM 335,201 B `.tos` / 521,948 B raw unchanged.

## Actual default windows (`csc`/`rcc`/`sh` `-Oz`, `rvm` `-O2`, 4 KiB grain)

All unchanged from §137: RV32 `csc` 120, `rvm` 40, `rcc` 132, `sh` 20 KiB;
ARM `csc` 124, `rvm` 44, `rcc` 136, `sh` 24 KiB.  Same-opt clang gaps remain
RV32 120/100, 132/124, 20/16, 40/28 and ARM 124/96, 136/120, 24/16, 44/32.

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test (`-count=1`) PASS; `gofmt -l` empty; `git diff --check`
  clean; `go run ./cmd/tos build -target rv32` PASS; toscc sample compile
  (`hello.c` -> 864 -> 719 bytes, 747-byte `.tos`) PASS.
- `python scripts/toscc-compile-all.py --arch all --keep-log`: rv32/arm
  53/53 + 11/11 PASS.
- `python scripts/toscc-regress.py --target all --keep-log`: rv32 8 + arm 3
  PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS.
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch all --keep-log`: ALL TESTS PASS.
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (compiler
  only change, no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §138.

## Reproduce

```powershell
go build ./...; go vet ./...; go test ./... -count=1
Push-Location goc32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
go run ./cmd/tos build -target rv32
Push-Location goc32; go run . ../user/hello.c -o ../build/toscc-hello.tos; Pop-Location
python scripts/toscc-compile-all.py --arch all
python scripts/toscc-regress.py --target all
python scripts/toscc-diff.py --arch all --keep-log
python scripts/toscc-user.py --arch all --keep-log
python scripts/toscc-behavior.py --arch all --keep-log
```
