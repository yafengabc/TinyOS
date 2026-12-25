# toscc: compact ARM relocations and aligned global packing for smaller task windows

Date: 2026-12-26
Commit: `e9652f7`
Target: QEMU rv32/arm (runtime/diff/user/behavior), host 64-program task-window scan
and key-program ELF span checks

## What changed

- ARM ELF relocations now use the compact 8-byte `.rel.dyn` form instead of
  12-byte `.rela.dyn`: `Elf32_Rel` entries carry the `R_ARM_RELATIVE` type and
  leave the link-time address in the target word as the implicit addend.  The
  dynamic table is `DT_REL` / `DT_RELSZ` / `DT_NULL` (24 bytes instead of 32).
  This matches the ARM ELF convention the TinyOS loader already supports
  (`apply_relocations_view` handles `DT_REL` + `R_ARM_RELATIVE`); no kernel
  change was needed.  It saves 4 bytes per relocation plus the smaller dynamic
  table.  For example `sh` drops from 151 relocations / 1,812-byte `.rela.dyn`
  to 1,208 bytes of `.rel.dyn` (-604 B); `csc` -1,996 B; `rcc` -1,328 B;
  `rvm` -1,252 B.
- The linker now stable-sorts `.rodata`, `.bss`, and sections within each
  `.data.rel.ro`/`.data`/`.got` rank by descending alignment.  This removes
  inter-section padding that previously occurred whenever a less-aligned
  object was followed by a more-aligned one; e.g. `rvm` saves another 16 bytes,
  exactly enough to cross its window boundary.
- Re-enabled size-mode ARM `armFoldAddrRegions` (folding repeated accesses
  through one `add rX, sp, #off` into direct `[sp, #total]` accesses), which had
  been dropped earlier only because compressed `.tos` grew in some programs.
  With memory window as the primary metric its raw-code reduction is retained;
  it also lowers `.tos` for most key programs and passes the full QEMU suites.
- Added `TestARMUsesCompactRel` and `TestArmFoldAddrRegions*` unit tests.

## Memory-window results

Primary metric is the task window (ELF PT_LOAD span rounded to the 4 KiB grain).
Key programs use their production optimization levels (`csc`/`rcc`/`sh` `-Oz`,
`rvm` `-O2`):

| Target | Program | ELF used (before -> after) | window (before -> after) |
|---|---|---:|---:|
| ARM | `csc` | 124,488 -> **122,432** | 124 -> **120 KiB** (-4) |
| ARM | `rvm` | 42,224 -> **40,960** | 44 -> **40 KiB** (-4) |
| ARM | `rcc` | 135,376 -> **134,056** | 136 -> **132 KiB** (-4) |
| ARM | `sh` | 21,332 -> **20,704** | 24 -> 24 KiB (unchanged) |
| RV32 | `csc` | 121,464 -> 121,440 | 120 -> 120 KiB |
| RV32 | `rvm` | 40,240 -> 40,224 | 40 -> 40 KiB |
| RV32 | `rcc` | 134,924 -> 134,926 | 132 -> 132 KiB |
| RV32 | `sh` | 19,284 -> 19,280 | 20 -> 20 KiB |

Full 64-program scan using each program's production opt flags:

- **ARM**: 6 programs dropped by one 4 KiB grain each, total 24 KiB of task
  windows saved: `coremark` 24→20, `csc` 124→120, `py` 52→48, `rcc` 136→132,
  `rvm` 44→40, `smpbench` 8→4 KiB.  Sum of ELF spans 884,736 → **860,160 B**
  (-24,576 B, -24 KiB).
- **RV32**: spans unchanged in aggregate (851,968 B), with no boundary
  crossings.
- ARM key-program `.tos` also shrank despite the size metric being secondary:
  `csc` 37,195→35,786 B, `rcc` 29,346→28,451 B, `rvm -O2` 14,448→13,977 B,
  `sh` 12,162→11,717 B.

ARM key-program windows now: `csc` 120, `rvm` 40, `rcc` 132,
`sh` 24 KiB (same-opt clang remains 96/32/120/16 KiB).  RV32 unchanged at
120/40/132/20 KiB (clang 100/28/124/16).

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32` /
  `goc32/internal/ld` build/vet/test (`-count=1`) PASS; `gofmt -l` empty;
  `git diff --check` clean; `go run ./cmd/tos build -target rv32` PASS; toscc
  sample compile (`hello.c` rv32 and arm) PASS.
- `python scripts/toscc-compile-all.py --arch all --keep-log`: rv32/arm
  53/53 + 11/11 PASS.
- `python scripts/toscc-regress.py --target all --keep-log`: rv32 8 + arm 3
  PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS.
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch rv32 --keep-log`: ALL TESTS PASS.
- `python scripts/toscc-behavior.py --arch arm --keep-log`: ALL TESTS PASS.
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (toscc
  linker/backend change, QEMU validated, no hardware flashed); tracked in
  `docs/OPEN-ITEMS.md` §141.

## Reproduce

```powershell
go build ./...; go vet ./...; go test ./... -count=1
Push-Location goc32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/ld; go build ./...; go vet ./...; go test ./... -count=1; Pop-Location
go run ./cmd/tos build -target rv32
Push-Location goc32; go run . ../user/hello.c -o ../build/toscc-hello.tos; Pop-Location
Push-Location goc32; go run . -target arm ../user/hello.c -o ../build/toscc-hello-arm.tos; Pop-Location
python scripts/toscc-compile-all.py --arch all
python scripts/toscc-regress.py --target all
python scripts/toscc-diff.py --arch all --keep-log
python scripts/toscc-user.py --arch all --keep-log
python scripts/toscc-behavior.py --arch rv32 --keep-log
python scripts/toscc-behavior.py --arch arm --keep-log
```
