# toscc: further -Oz size cuts (RV32 padding/zero/immediates, ARM r12/immediates/sp address)

Date: 2026-12-25
Commit: `cb25eb3` (code)
Target: QEMU rv32/arm (`-Oz` differential/regress) and host 64-program `-Oz`
size survey

## What changed

All changes are gated on `SizeLevel > 0`; default `-O2` codegen is unchanged.

- RV32: omit the `.balign 4` padding before branch targets in size modes; RVC
  branch targets only need 2-byte alignment.
- RV32: after `rv32RenameScratch`, re-run the zero-source fold and a
  CFG-liveness immediate fold (`rv32FoldImmediatesSize`) so constants can sink
  into arbitrary a-/s-/t-registers (the default pass still keeps its original
  temporary-register and `xor 1` rules).
- ARM: do not hoist loop constants into caller-saved `r12` in functions that
  contain calls or 64-bit multiply. The old code reloaded a resident `r12`
  after every call even on paths that never read it (24 reloads in
  `run_pipeline`).
- ARM/assembler: support Thumb-2 `mvn` immediate/register and Mov.W modified
  immediate encodings. Size modes materialise `MOVW+MOVT` constants with one
  `MVN` (`-1` becomes `mvn rX,#0`) or `MOV.W` instruction when possible.
- ARM: in size modes reorder low-register conditional-set false init before the
  compare so it uses 16-bit `movs #0` instead of 32-bit `movw #0`.
- ARM: fold `add rX,sp,#K; ldr ...,[rX,#off]` into a direct
  `ldr ...,[sp,#K+off]` in size modes. Stores with nonzero inner offsets are
  deliberately left alone: rewriting them to `str ...,[sp,#off]` made the later
  pool DSE treat stack-array writes as dead local-slot stores (caught by the
  `switch_edges`/`tail` differential samples).
- Tests: assembler `mvn`/`mov.w` encodings, RV32 size alignment and
  post-rename folds, ARM r12 selection, conditional-set reorder, and
  inner-offset load folding.

## `-Oz` size results (64 user programs, clang `-O2` baseline)

| Target | `.tos` sum | vs clang | raw ELF sum | vs clang |
|---|---:|---:|---:|---:|
| RV32 | 286,837 | **−4.81%** | 402,336 | **−2.03%** |
| ARM | 306,158 | **−14.33%** | 428,800 | **−8.87%** |

Previous (`f013843`) `-Oz`: RV32 `.tos` 295,015 / raw 414,300; ARM `.tos`
323,345 / raw 482,440. This round: RV32 −8,178 B (−2.77%) `.tos` / −11,964 B
(−2.89%) raw; ARM −17,187 B (−5.32%) `.tos` / −53,640 B (−11.12%) raw.

`sh`/`rvm` windows under `-Oz` (4 KiB granularity): RV32 `sh` 24 KiB, `rvm`
40 KiB; ARM `sh` **28 KiB** (was 32), `rvm` **36 KiB** (was 40). Raw sizes:
18,160 / 20,772 / 21,032 / 18,288 B.

Default `-O2` recheck: RV32 raw 440,336 B, ARM raw 521,948 B (unchanged from
§130); `.tos` totals 306,026 / 335,201 B (1 B compression/order noise on RV32).

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test (`-count=1`) PASS; `gofmt -l` empty; `git diff --check`
  clean; `go run ./cmd/tos build -target rv32` PASS; toscc sample compile PASS.
- `python scripts/toscc-compile-all.py --arch all`: rv32/arm 53/53 + 11/11
  PASS.
- `python scripts/toscc-regress.py`: rv32 8 (including `-Os`/`-Oz`/
  `-Oz -no-rvc`/esp32c6 `-Oz`) + arm 3 (including `-Os`/`-Oz`) PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS (full rerun after
  limiting the ARM sp-address fold to loads).
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch all --keep-log`: ALL TESTS PASS.
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (compiler
  only change, no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §131.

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
