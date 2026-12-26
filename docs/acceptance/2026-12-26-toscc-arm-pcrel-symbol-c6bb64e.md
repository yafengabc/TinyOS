# toscc: PC-relative ARM symbol loads in size mode to shrink task windows

Date: 2026-12-26
Commit: `c6bb64e`
Target: QEMU rv32/arm (unit/runtime/diff/user/behavior), host 64-program task-window
scan and key-program ELF span checks

## What changed

- Added `obj.ARMPCRelWord` and the internal-Thumb assembler pseudo
  `ldrpc rX, sym`.  In Thumb-2 size mode the assembler expands it to a
  4-byte-aligned PC-relative sequence:
  - `ldr.w rX, [pc, #4]` (loads a 32-bit offset from the inline word at P+8)
  - `add rX, pc` (PC = P+8, so `rX = target`)
  - short `b` over the word, plus a leading `nop` only when alignment needs it
  - `.word S+addend-(P+8)`
  The literal word is exactly the `add` instruction PC value, so the linker
  resolves it as `S+addend-P` with no dynamic relocation entry.  No relocation
  is emitted into `.rel.dyn`/`.rela.dyn`.
- ARM `symLit` uses `ldrpc` only when `SizeLevel > 0` on Thumb-2 (`!v6m`);
  default `-O2` and ARMv6-M keep the old `ldr =sym` literal + relocation form.
  `peepholethumb` knows `ldrpc` writes its first operand without reading it.
- Added assembler tests for aligned/unaligned `ldrpc`, linker test for
  `ARMPCRelWord` without dynamic metadata, and backend test that `-Oz` emits
  `ldrpc` while default does not.
- Updated the existing hot-symbol cache test in separate commit `0b75f96` to
  accept a single `ldrpc` materialisation instead of requiring the old `=g`
  literal spelling (the cache property is unchanged).

## Memory-window results

ARM `sh` and `rcc` lose their entire dynamic relocation table; `csc` drops from
499 relocations to 25 data-pointer relocations (200 bytes).  Key programs
(production opt: `csc`/`rcc`/`sh` `-Oz`, `rvm` `-O2`; `rvm` stays default `-O2`
so its code is intentionally unchanged):

| Target | Program | ELF used (before -> after) | window (before -> after) |
|---|---|---:|---:|
| ARM | `sh` | 20,704 -> **19,984** | 24 -> **20 KiB** (-4) |
| ARM | `csc` | 122,432 -> **120,336** | 120 -> 120 KiB |
| ARM | `rcc` | 134,056 -> **132,648** | 132 -> 132 KiB |
| ARM | `rvm` | 40,960 -> 40,960 | 40 -> 40 KiB (default `-O2`) |
| RV32 | `sh` | 19,280 -> 19,280 | 20 -> 20 KiB |
| RV32 | `csc` | 121,440 -> 121,440 | 120 -> 120 KiB |
| RV32 | `rcc` | 134,926 -> 134,926 | 132 -> 132 KiB |
| RV32 | `rvm` | 40,224 -> 40,224 | 40 -> 40 KiB |

Full 64-program scan at production opt flags (vs `e9652f7`):

- **ARM**: 3 more programs crossed a 4 KiB grain: `csa` 92→88, `sh` 24→20,
  `tools` 20→16 KiB; sum of ELF spans 860,160 → **847,872 B** (-12,288 B,
  -12 KiB).  Together with the previous round, 9 ARM programs are one grain
  smaller than at `a538ed9`.
- **RV32**: spans unchanged in aggregate (851,968 B), no boundary crossings.
- ARM key `.tos` also fell: `sh` 11,717→11,129 B, `csc` 35,786→34,183 B,
  `rcc` 28,451→27,275 B.
- ARM key windows are now `csc` 120, `rvm` 40, `rcc` 132, `sh` 20 KiB
  (same-opt clang 96/32/120/16 KiB); RV32 remains 120/40/132/20 KiB.

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32` /
  `goc32/internal/ld` build/vet/test (`-count=1`) PASS; `gofmt -l` empty;
  `git diff --check` clean; `go run ./cmd/tos build -target rv32` PASS; toscc
  sample compile (rv32/arm) PASS.
- `python scripts/toscc-compile-all.py --arch all --keep-log`: rv32/arm
  53/53 + 11/11 PASS.
- `python scripts/toscc-regress.py --target all --keep-log`: rv32 8 + arm 3
  PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS.
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch rv32 --keep-log`: ALL TESTS PASS.
- `python scripts/toscc-behavior.py --arch arm --keep-log`: ALL TESTS PASS.
  (The two behavior runs were executed in an isolated worktree because a
  concurrent external `tools/test.py` loop rewrites the main tree's `build/`
  image while running.)
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (toscc
  assembler/linker/backend change, QEMU validated, no hardware flashed);
  tracked in `docs/OPEN-ITEMS.md` §142.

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
