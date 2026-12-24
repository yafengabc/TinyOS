# toscc/ARM: post-increment matrix loads and countdown B index (round 85)

Date: 2026-12-24
Commit: `de601ee` (code)
Target: `arm` (Cortex-M33 / Thumb-2), `matrix_mul_matrix_bitextract` in CoreMark
Board: RP2350 Pico 2 SMP image `build/tinyos-rpi-pico2-smp.uf2` (16 KiB heap),
COM10 USB CDC, CoreMark 2000 uploaded as `.tos` only (no reflash)

## What changed

After round 83's invariant hoists, the unrolled matrix inner loop still spent
13 instructions per element (including its tail branch):

```
adds  r12, r1, r8
ldrsh r4, [r11, r12, lsl #1]      ; A[i*N+k]
mla   r0, r8, r6, r5              ; k*N + j
ldrsh r12, [r3, r0, lsl #1]       ; B[k*N+j]
...
adds  r8, r8, #1
cmp   r8, r6
b<cc> ...
```

- **Assembler** (`goc32/internal/as/thumb.go`): supports Thumb-2 post-indexed
  immediate loads/stores (`ldrsh r4, [r11], #2`) for byte/half/word forms,
  with clang-verified encodings in `TestThumb2PostIndexEncodings` (8 cases,
  Thumb-1 rejected).
- **`arm_postidx.go`** (`armPostIncArrayLoads`, kill switch
  `TOSCC_NO_ARMPOSTIDX`): replaces `adds rT,rRow,rK` + `ldrsh [rBase,rT,lsl #1]`
  with `ldrsh rD,[rBase],#2`.  At the inner-loop exit label it emits
  `subs rBase, rBase, rN, lsl #1`, and at the outer-loop continue label
  `adds rBase, rBase, rN, lsl #1`.  Requires zero-initialized counter, header
  guard, one matching increment/cmp per copy, dead index temporary, clean
  base-register lifetime, and a flag setter after the outer label.
- **`arm_countdown.go`** (`armCountdownLoops`, kill switch
  `TOSCC_NO_ARMCOUNTDOWN`): the loop's spare volatile register (`r1` here)
  holds the B index, initialized to `j` and advanced by `N` per element;
  `mla`+`ldrsh` becomes `ldrsh [Bbase,idx,lsl #1]` + `adds idx,idx,rN`, and
  the k counter becomes a countdown (`mov k,N`, `cmp k,#0; beq exit`,
  `subs k,k,#1; beq/bne...`).  Requires the complete nested-loop shape,
  matching `bhs`/`blo` tails, volatile old mla/destination temporaries, and a
  spare volatile register absent from the loop.

Net matrix inner loop: 13 -> 11 instructions per element (including branch),
2 fewer per copy.  Image 12869 -> 12872 B (+3 B compressed).
`TestArmPostIncArrayLoads` / `TestArmCountdownLoop` cover the full shape and
rejection/kill-switch cases.

## Real-board result (CoreMark 2000, alternating A/B on COM10)

| image | ticks (3 runs) | CRC | vs clang `-O2` |
|---|---:|---|---:|
| clang `/bin/coremark` | 4158 | 0x4983 | 1.000x |
| round 84 `4d0b236` | 7678 / 7677 / 7677 | 0x4983 | 1.843x |
| round 85 `de601ee` | **7567 / 7567 / 7568** | 0x4983 | **1.820x** |

Average 7677.3 -> 7567.3: -110 ticks (-1.43%), CRC unchanged.  Intermediate
post-index-only build (`r89`): 7637/7638/7637 (-40 ticks from round 84); the
countdown pass adds the next ~-70 ticks.

## Rejected experiment (reverted, zero code residue)

- `arm_callcache.go`: cached mergesort's indirect comparator pointer in `r4`
  at the merge-loop entry label, saving one stack load per comparison.
  CRC stayed 0x4983 and image shrank, but CoreMark measured 7574/7574 vs
  r90 7568/7571 (**+4~6 ticks slower**); whole pass deleted.

## Correctness / gates (final source)

- Root: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS.
- `goc32`: `go build ./...`, `go vet ./...`, `go test ./... -count=1` PASS;
  `goc32/internal/native32`: `go vet ./...`, `go test ./... -count=1` PASS;
  `gofmt -l` tracked and new Go sources empty.
- `toscc-behavior.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-compile-all.py --arch arm --keep-log`: 53/53 top-level + 11/11 dirs.
- `toscc-user.py --arch arm --keep-log`: ALL TESTS PASS.
- `toscc-regress.py --keep-log`: PASS (rv32 8 + arm 3 artifacts).
- `toscc-diff.py --arch arm`: excluding pre-existing `funcs.c`: PASS 32
  samples / 128 artifacts / 64 pairs; full run still fails on
  `funcs.c: main: unknown local %t80` (baseline `ee6aac5`, unrelated).
- T1 image matrix / T2 kernel smoke+soak / T4 soak / RP2040 / ATK / ESP32-C6 /
  RP2350-RV32: NOT RUN (compiler-only change; no board reflash).

## Reproduce

```powershell
go test ./... -count=1
Push-Location goc32; go vet ./...; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/as; go test ./... -count=1; Pop-Location
Push-Location goc32/internal/native32; go test ./... -count=1; Pop-Location
python scripts/toscc-behavior.py --arch arm --keep-log
python scripts/toscc-compile-all.py --arch arm --keep-log
python scripts/toscc-user.py --arch arm --keep-log
python scripts/toscc-regress.py --keep-log
python build/tmp-size/cm_run.py build/tmp-size/tos-r90g.exe r90 2000 3 COM10
```
