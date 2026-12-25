# toscc: shrink `-Oz` for ARM/RV32 large frames and small helpers (`sh`/`rvm`)

Date: 2026-12-25
Commit: `ff76b18` (code), `c49beba` (test expectation update)
Target: QEMU rv32/arm (`-Oz` differential/regress/user/behavior) and host
64-program `-Oz` size survey; window checks for csc/rvm/rcc/sh

## What changed

All new optimizations are gated on `SizeLevel > 0`; default `-O2` output is
unchanged (63/64 programs byte-identical to `7ee619f`; the pre-existing
nondeterministic `tools/` directory build still alternates 17,656/17,672 B raw
on both `HEAD` and the new compiler, so the 64-program totals remain within
440,336-440,352 B raw / 306,026-306,037 B `.tos`; ARM `-O2` is exactly
521,948/335,201 and RV32's other 63 programs are exact).

- RV32 size pipeline on large-frame / 64-bit-shift functions: the
  `peepholeRV32FuncOpt` early return remains for `-O2`, but `-Os`/`-Oz` now run
  the rest of the peephole pipeline on functions containing `li t5/t6`.
  Validation exposed and fixed four latent issues:
  - `rv32CacheOneLoopSlot` treated a tail call back to the function symbol as a
    loop back edge and inserted its preheader load before the entry label;
    non-`.L` symbols are now rejected as loop heads.
  - `rv32DropPoolStores` reset liveness at branch-target labels, deleting a
    `goc32pool` store whose reload sat after a lowered 64-bit shift join;
    liveness is now conservative across labels.
  - `rv32HoistLoopConstants` removed a `q0/q1` materialisation when a branch
    target block still read the register before writing it (the lowered shift
    slow paths); such registers are no longer hoisted.
- RV32 `-Oz` single-call-site inlining: `InlineSmallSize` inlines private
  helpers up to 16 IR instructions only when called from exactly one site
  (`sh` neutral, `rvm` gain); multi-call-site inlining was measured to grow the
  object and is not used. `ReoptimizeAfterInline` runs afterwards.
- ARM size-mode `armPoolDSE`: tracks `r4` and `movw rX,#N; add rX,sp` /
  `add rX,sp,#N` large-frame addresses outside the pool range, allowing dead
  pool stores to be removed instead of bailing out of the whole function. An
  unknown or pool-reaching `r4` still bails conservatively.
- ARM size-mode large frames: `push/pop` now carries `r4` when the frame needs
  it instead of falling back to separate saves; the `-O2` threshold/save list
  is unchanged.
- ARM size-mode `armDropDeadAlu`: removes non-flag-setting ALU instructions
  whose destination is overwritten before any read in the straight-line block;
  stops at branches/calls/labels/IT, and keeps `push` register-list reads and
  `movt`'s read of its destination.
- ARM size-mode slot forwarding across unreferenced function-entry labels:
  `armSlotForward` only clears cached slots for labels actually referenced by
  code (still clears at every label in `-O2` and at referenced labels).
- Added `TestArmPoolDSESizeLargeFrameScratch`,
  `TestArmPoolDSELargeFrameImmediateAdd`, `TestArmPoolDSEBailsOnUnknownR4`,
  `TestArmPoolDSEBailsOnR4IntoPool`, `TestArmDropDeadAlu*`,
  `TestArmSlotForwardUnreferencedLabel`/`ReferencedLabelClears`,
  `TestPoolStoreKeptAcrossShiftJoin`, `TestCacheLoopSlotsSkipsFunctionSymbol`,
  and `TestRV32HoistLoopConstantsKeepsBranchLiveQ0`.
- `TestArmFusedGEPAppliesFoldedOffset` accepts the equivalent fused-base
  `adds r3, r0, #4` form exposed by entry-label forwarding (test-only commit
  `c49beba`).

## `-Oz` size results (64 user programs)

| Target | `.tos` sum | vs `7ee619f` | raw ELF sum | vs `7ee619f` |
|---|---:|---:|---:|---:|
| RV32 | 267,682 | **-3,088 B (-1.14%)** | 369,172 | **-8,320 B (-2.20%)** |
| ARM | 280,777 | **-8,688 B (-3.00%)** | 386,468 | **-15,360 B (-3.82%)** |

Compared with real same-opt clang `-Oz` (fresh 64-program run,
`build/tmp-size/clang_oz_fresh.json`, not the earlier mixed `normal` baseline):

| Target | toscc `.tos` / raw | clang `-Oz` `.tos` / raw | gap |
|---|---:|---:|---:|
| RV32 | 267,682 / 369,172 | 225,220 / 283,376 | +42,462 B (+18.85%) / +85,796 B (+30.28%) |
| ARM | 280,777 / 386,468 | 209,256 / 254,156 | +71,521 B (+34.18%) / +132,312 B (+52.06%) |

`sh` / `rvm` at `-Oz` (`7ee619f` -> `ff76b18`):

| Target | Program | raw (before -> after) | `.tos` (before -> after) | clang `-Oz` raw / `.tos` |
|---|---|---:|---:|---:|
| RV32 | `sh` | 14,816 -> **14,736** (-80) | 10,968 -> **10,932** (-36) | 11,398 / 9,506 |
| RV32 | `rvm` | 20,292 -> **17,236** (-3,056) | 12,389 -> **11,592** (-797) | 9,862 / 8,524 |
| ARM | `sh` | 17,012 -> **16,756** (-256) | 12,449 -> **12,251** (-198) | 10,768 / 9,180 |
| ARM | `rvm` | 17,628 -> **15,932** (-1,696) | 12,262 -> **11,462** (-800) | 8,592 / 7,618 |

Other large `-Oz` gains: RV32 `pvm` -1,728 raw / -483 tos, `py` -1,504 / -799,
`csa` -640 / -190; ARM `csc` -4,100 / -2,005, `py` -1,628 / -946, `csa`
-1,224 / -610.

## Actual default windows (`csc`/`rcc`/`sh` `-Oz`, `rvm` `-O2`, 4 KiB grain)

| Target | Program | toscc (before -> after) | clang same opt |
|---|---|---:|---:|
| RV32 | `csc` | 120 -> **120 KiB** | 100 KiB |
| RV32 | `rvm` | 40 KiB | 28 KiB |
| RV32 | `rcc` | 136 KiB | 124 KiB |
| RV32 | `sh` | 20 KiB | 16 KiB |
| ARM | `csc` | 128 -> **124 KiB** | 96 KiB |
| ARM | `rvm` | 44 KiB | 32 KiB |
| ARM | `rcc` | 136 KiB | 120 KiB |
| ARM | `sh` | 24 KiB | 16 KiB |

## Verification

- T0: root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test (`-count=1`) PASS; `gofmt -l` empty; `git diff --check`
  clean; root `go test -v` no FAIL (5 pre-existing SKIPs);
  `go run ./cmd/tos build -target rv32` PASS; toscc sample compile PASS.
- `python scripts/toscc-compile-all.py --arch all --keep-log`: rv32/arm
  53/53 + 11/11 PASS.
- `python scripts/toscc-regress.py --target all --keep-log`: rv32 8 + arm 3
  PASS.
- `python scripts/toscc-diff.py --arch all --keep-log`: rv32 33 samples /
  165 artifacts / 99 pairs PASS; arm 33 / 132 / 66 PASS. (During validation
  this caught RV32 `tail` `tail u64` and `extended_ops` `div64` mismatches,
  fixed by the pool-store and q0-hoist changes above.)
- `python scripts/toscc-user.py --arch all --keep-log`: rv32/arm 11/11 PASS.
- `python scripts/toscc-behavior.py --arch all --keep-log`: ALL TESTS PASS.
- T1/T2 kernel image matrix, T3/T4 and real-board tests: `NOT RUN` (compiler
  only change, no hardware flashed); tracked in `docs/OPEN-ITEMS.md` §134.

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
