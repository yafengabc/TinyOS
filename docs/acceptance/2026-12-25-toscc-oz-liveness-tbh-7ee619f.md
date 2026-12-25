# toscc: shrink `-Oz` with CFG dead-pure liveness, boolean chains and ARM `tbh` switch tables

Date: 2026-12-25
Commit: `7ee619f` (code)
Target: QEMU rv32/arm (`-Oz` differential/regress/user/behavior) and host
64-program `-Oz` size survey; window checks for csc/rvm/rcc/sh

## What changed

All new optimizations are gated on `SizeLevel > 0`; default `-O2` output is
unchanged (rechecked at 64 programs: RV32 306,037 `.tos` / 440,352 raw, ARM
335,201 / 521,948).

- RV32 call arguments: size-mode direct calls carry a `# goc32args=...`
  comment naming the argument registers that are actually live. `rv32LineUseDef`
  parses it instead of treating a4-a7 as always read, so dead-argument folds can
  remove setup that is dead at the call.
- RV32 dead-pure elimination: after `rv32RenameScratch`,
  `rv32DropDeadPureLive` removes side-effect-free `li`, `la`, and plain ALU
  instructions whose destination is dead on every CFG path. `la` is treated as
  a plain op only in the size-mode pipeline (`rv32SizePlainLA`), preserving the
  default pipeline. The pass commits only after all join checks succeed.
- RV32 liveness fix: `rv32LiveAfter` no longer drops a conditional branch's
  self-edge successor. Without the edge, a tight loop that advances a pointer
  and loops on another field (e.g. `rec_sum`) looked like it had a dead pointer
  update; the new pass deleted it and RV32 `pointers -Oz` hung. Added
  `TestLiveAfterSelfLoopCarry` and `TestDropDeadPureLive*` coverage.
- RV32 boolean/call argument folds: size modes use the extended
  `rv32DestOnlySize` kill set in `rv32FoldBoolCompareMode` and
  `rv32FoldCallArgsMode`; default paths keep the original narrower set.
- Short-circuit boolean chains: `ThreadBoolChainLoads` runs only in size modes
  (via `ParseModuleForTargetSize` during parse, plus after inlining) and
  replaces dominated uses of a loaded boolean with the known VBool constant
  before threading the join away. This removes chained `&&`/`||` temporary
  cells while the default `threadBoolLoads` keeps its original single-use rule.
- Hot symbol cache thresholds in size modes: RV32 `rv32HotSymbols` threshold
  3 -> 2 (limit 16); ARM `armHotSymbols` threshold 3 -> 2 (limit 16 -> 32).
- ARM `tbh` switch tables in size modes: `emitArmSwitchTable` lowers dense i32
  switches to a `tbh [pc, r1, lsl #1]` table emitted immediately after the
  instruction. Added Thumb-2 `tbh`/`tbb` encodings and the `.tbhword` directive
  to the assembler, `obj.ARMTBH` relocations to the linker, and `.tbhword`
  handling to `armThreadBlocks` (forward-only threading, backward targets keep
  their forward trampoline), `armBranchTargets`, and `armLoopLabelRefs`.
  The default `-O2` pipeline keeps the original compare chain.
- Removed the experimental prologue constant-slot cache after it measured
  neutral/slightly negative.

## `-Oz` size results (64 user programs, clang `-O2` baseline)

| Target | `.tos` sum | vs clang | raw ELF sum | vs clang |
|---|---:|---:|---:|---:|
| RV32 | 270,770 | **-10.14%** | 377,492 | **-8.08%** |
| ARM | 289,465 | **-19.00%** | 401,828 | **-14.61%** |

Previous (`fae8f92`) `-Oz`: RV32 `.tos` 275,124 / raw 385,520; ARM `.tos`
293,132 / raw 409,212. This round: RV32 -4,354 B (-1.58%) `.tos` /
-8,028 B (-2.08%) raw; ARM -3,667 B (-1.25%) `.tos` / -7,384 B (-1.80%)
raw.

Default `-O2` recheck: RV32 306,037 B `.tos` / 440,352 B raw; ARM 335,201 B
`.tos` / 521,948 B raw, matching §132.

## Actual default windows (`csc`/`rcc`/`sh` `-Oz`, `rvm` `-O2`)

| Target | Program | toscc (before -> after) | clang same opt |
|---|---|---:|---:|
| RV32 | `csc` | 124 -> **120 KiB** | 100 KiB |
| RV32 | `rvm` | 40 KiB | 28 KiB |
| RV32 | `rcc` | 136 KiB | 124 KiB |
| RV32 | `sh` | 20 KiB | 16 KiB |
| ARM | `csc` | 128 KiB | 96 KiB |
| ARM | `rvm` | 44 KiB | 32 KiB |
| ARM | `rcc` | 136 KiB | 120 KiB |
| ARM | `sh` | 24 KiB | 16 KiB |

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test (`-count=1`) PASS; `gofmt -l` empty; `git diff --check`
  clean; `go run ./cmd/tos build -target rv32` PASS; toscc sample compile PASS.
- `python scripts/toscc-compile-all.py --arch all`: rv32/arm 53/53 + 11/11
  PASS.
- `python scripts/toscc-regress.py`: rv32 8 (including `-Os`/`-Oz`/
  `-Oz -no-rvc`/esp32c6 `-Oz`) + arm 3 PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS.
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch all --keep-log`: ALL TESTS PASS.
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (compiler
  only change, no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §133.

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
