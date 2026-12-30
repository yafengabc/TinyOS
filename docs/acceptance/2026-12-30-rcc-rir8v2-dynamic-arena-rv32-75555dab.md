# rcc v2 arena sized from program needs (2026-12-30)

```text
commit:            75555dab (rcc: size the v2 arena from the program's stack needs)
baseline:          2696ea80 (RIR8 v2 support with fixed 64 KiB arena)
change:            - Replace the fixed 64 KiB v2 arena reservation with a
                     per-image calculation: static layout (dsize data, gsize
                     BSS, 320-byte argv area) plus stack-frame need from the
                     IR's R_ENTER sums and call graph, bounded to
                     max(44, nfunc) activations (indirect calls conservatively
                     target any function except main).
                   - Reuse label_off storage before emission for the two DP
                     layers, so rcc's own BSS does not grow; keep a 64 MiB
                     sanity cap instead of a 64 KiB reservation.
                   - Update docs to describe the computed arena.
target/config:     TinyOS default rv32 + all 21 targets; tinyos-script host
                   suite (52 images); QEMU rv32, rv32smp, arm and custom
                   RIR8 v2 images on rv32/thumb2/thumb1
board/port/image:  host + QEMU only (no board attached); ESP32-C3/rv32,
                   RP2350/thumb2, RP2040/thumb1, arm-rir configs built
toolchain:         go1.27.3 windows/amd64; clang 23.1.4; Python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS
                   - go build ./...: PASS
                   - go vet ./...: PASS
                   - go test ./... -count=1: PASS (cmd/tostest 1.293s,
                     internal/build 4.134s, internal/menu 0.411s; no skips)
                   - tinyos-script/tools/test.py: ALL TESTS PASS
                     (52 golden/native RV32 ELF cases; thumb2/thumb1 52-image
                     ELF checks)
                   - tinyos-script/tools/check_docs.py: DOC CHECK OK (7 files)
                   - tinyos-script/tools/check_target_build.py --cc clang:
                     TARGET BUILD OK (csc/rvm/rcc against TinyOS headers)
T1:                PASS
                   - go run ./cmd/tos build all: all 21 targets built
                   - esp32c3-rir, rpi-pico2-rir, rpi-pico-rir, arm-rir configs
                     built; rcc windows recorded below
T2:                PASS
                   - standard smoke rv32 / rv32smp / arm: SMOKE TEST OK
                   - prot stack expect checks arm/rv32: SMOKE TEST OK
                   - scripts/rvm-cover.py: rv32 and --target arm PASS
                   - native outputs of v2test (argc/argv, globals/BSS, strings,
                     ENTER/LOCAL, LD/ST widths, MEMSET0, CALLR, structs/fib),
                     rir8v2mem (MEMCPY/MEMSET/MEMSET0 + all widths) and rir8v2
                     match rvm on QEMU rv32, arm-rir (thumb2), and thumb1
                     (temporary worktree image with rcc_arch=thumb1)
T3:                NOT RUN (no board attached)
T4:                NOT RUN
logs:              local temp: v2dyn_go_build.log, v2dyn_go_vet.log,
                   v2dyn_go_test.log, v2dyn_script_test.log,
                   v2dyn_build_all.log, v2dyn_t2_smoke.log,
                   v2dyn_rvm_cover_rv32.log, v2dyn_rvm_cover_arm.log,
                   v2dyn_native_rv32.log, v2dyn_native_arm.log,
                   v2dyn_native_thumb1.log
arena sizes:       generated ELF data PT_LOAD (filesz / memsz):
                   rir8v2 (rv32)        8 / 504 B      (was 8 / 65,640 B)
                   rir8v2mem (rv32)     0 / 520 B      (was 0 / 65,640 B)
                   v2test (rv32)        3,088 / 13,976 B (was 3,088 / 65,640 B)
                   v2test (thumb2)      3,088 / 13,976 B
                   v2test (thumb1)      3,088 / 13,976 B
window:            baseline 2696ea80 rcc ELF spans/text with the fixed 64 KiB
                   code still present: current spans are below; spans are raw
                   ELF PT_LOAD extents.
                   target/backend     current text/span   window  next-bucket headroom
                   C3/rv32            30,518 / 112,916    112 KiB 1,772 B
                   RP2350/thumb2      28,966 / 109,516    108 KiB 1,076 B
                   RP2040/thumb1      27,184 / 107,956    108 KiB 2,636 B
                   arm-rir (mps2)     28,966 / 109,516    128 KiB (16 KiB stack + 4 KiB guard in window; 64 KiB grain)
                   rcc itself stays at the same 112/108/108 KiB buckets
                   (the DP arrays reuse label_off storage before emission).
notes:             - Native v2 still relies on the TinyOS task window for
                     out-of-range pointer protection; no per-access AMAX trap
                     is emitted.
                   - The acceptance card itself is a follow-up docs commit.
```

## Commands run

```sh
cd tinyos-script
python tools/test.py
python tools/check_docs.py
python tools/check_target_build.py --cc clang

cd ..
go build ./...
go vet ./...
go test ./... -count=1
go run ./cmd/tos build all
go run ./cmd/tos build -config configs/esp32c3-rir.conf
go run ./cmd/tos build -config configs/rpi-pico2-rir.conf
go run ./cmd/tos build -config configs/rpi-pico-rir.conf
go run ./cmd/tos build -config configs/arm-rir.conf
go run ./cmd/tostest smoke -target rv32 \
  -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" \
  -commandwait-ms 15000
go run ./cmd/tostest smoke -target rv32smp \
  -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" \
  -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm \
  -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" \
  -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm -commands "prot stack, echo after" \
  -commandwait-ms 4000 -expect MemManage
go run ./cmd/tostest smoke -target rv32 -commands "prot stack, echo after" \
  -commandwait-ms 4000 -expect "store access fault"
python scripts/rvm-cover.py
python scripts/rvm-cover.py --target arm
```

## Not run

- T3 hardware acceptance (no board attached): `NOT RUN`.
- T4 soak: `NOT RUN`.
