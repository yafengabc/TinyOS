# toscc: shrink `-Oz` with constant-branch folding, RV32 switch tables and slot cleanup

Date: 2026-12-25
Commit: `f935f15`
Target: QEMU rv32/arm (`-Oz` differential/regress/user/behavior) and host
64-program `-Oz` size survey; window checks for csc/rvm/rcc/sh

## What changed

Size-mode only (`SizeLevel > 0`); default `-O2` output is unchanged.

- Constant branch folding in the IR CFG: `FoldConstantBranches` rewrites
  constant `br i1` conditions to unconditional branches, prunes dead phi
  incoming edges and removes unreachable blocks. This removes the dead
  zero-iteration `do { ... } while (0)` tests (previously emitted as
  `li r, #0; bnez r, L`) from `lib.c` and other runtime/macro code. Added
  `TestFoldConstantBranchPrunesDeadEdge`.
- RV32 spill-slot cleanup: in size mode `rv32EscapedFrame` no longer treats the
  prologue/epilogue `addi sp, sp, #imm` as an escaping interior pointer. Dead
  parameter stores and their now-unused frames are removed (e.g. a one-shot
  helper no longer pays a 16-byte frame for a forwarded parameter spill).
  `-O2` keeps the old escape analysis.
- RV32 dense switch jump tables in size mode: `emitRV32SwitchTable` lowers
  forward, non-negative dense i32 switches to an inline table of signed 16-bit
  offsets from each entry:
  `li/sub` index, `bgeu` range check, `la` table base, `slli`/`add`, `lh`,
  `add`, `jalr zero, t3, 0`. Added the `.rvtblword` assembler directive and
  `obj.RVTblOff` relocation; the linker encodes `S+Addend-P` as s16; block
  threading retargets and protects `.rvtblword` entries; the text CFG treats
  the indirect `jalr` as unknown-successor with all registers live. Added
  `TestRV32RvtblwordDirective` and `TestRV32SwitchTableSizeOnly`.
- `TestRV32EscapedFrameIgnoresSPAdjustInSizeMode` covers the escape analysis
  change.

## `-Oz` size results (64 user programs)

| Target | `.tos` sum | vs `a911d73`/`ff76b18` | raw ELF sum | vs previous |
|---|---:|---:|---:|---:|
| RV32 | 264,968 | **-2,714 B (-1.01%)** | 364,700 | **-4,472 B (-1.21%)** |
| ARM | 280,123 | **-654 B (-0.23%)** | 383,736 | **-2,732 B (-0.71%)** |

Compared with real same-opt clang `-Oz` (fresh 64-program run):

| Target | toscc `.tos` / raw | clang `-Oz` `.tos` / raw | gap |
|---|---:|---:|---:|
| RV32 | 264,968 / 364,700 | 225,220 / 283,376 | +39,748 B (+17.65%) / +81,324 B (+28.70%) |
| ARM | 280,123 / 383,736 | 209,256 / 254,156 | +70,867 B (+33.87%) / +129,580 B (+50.98%) |

Target programs at `-Oz` (previous -> now):

| Target | Program | raw (before -> after) | `.tos` (before -> after) | clang `-Oz` raw / `.tos` |
|---|---|---:|---:|---:|
| RV32 | `sh` | 14,736 -> **14,704** (-32) | 10,932 -> **10,925** (-7) | 11,398 / 9,506 |
| RV32 | `rvm` | 17,236 -> **16,772** (-464) | 11,592 -> **11,236** (-356) | 9,862 / 8,524 |
| ARM | `sh` | 16,756 -> **16,692** (-64) | 12,251 -> **12,234** (-17) | 10,768 / 9,180 |
| ARM | `rvm` | 15,932 -> 15,932 | 11,462 -> 11,462 | 8,592 / 7,618 |

Other large gains: RV32 `rcc` -944 raw / -686 tos, `pvm` -736 / -634, `csc`
-576 / -439, `coremark` -552 / -259; ARM `coremark` -684 / -314, `csa`
-128 / -58.

Default `-O2` recheck: RV32 306,037 B `.tos` / 440,352 B raw; ARM 335,201 B
`.tos` / 521,948 B raw, matching §134 (63/64 programs byte-identical except the
pre-existing nondeterministic `tools/` directory build).

## Actual default windows (`csc`/`rcc`/`sh` `-Oz`, `rvm` `-O2`, 4 KiB grain)

| Target | Program | toscc (before -> after) | clang same opt |
|---|---|---:|---:|
| RV32 | `csc` | 120 -> **120 KiB** | 100 KiB |
| RV32 | `rvm` | 40 KiB | 28 KiB |
| RV32 | `rcc` | 136 -> **132 KiB** | 124 KiB |
| RV32 | `sh` | 20 KiB | 16 KiB |
| ARM | `csc` | 124 KiB | 96 KiB |
| ARM | `rvm` | 44 KiB | 32 KiB |
| ARM | `rcc` | 136 KiB | 120 KiB |
| ARM | `sh` | 24 KiB | 16 KiB |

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
  only change, no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §135.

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
