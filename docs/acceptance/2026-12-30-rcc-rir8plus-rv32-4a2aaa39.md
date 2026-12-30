# rcc RIR8+ ALU opcodes on RV32/Thumb-2/Thumb-1 (2026-12-30)

```text
commit:            4a2aaa39 (rcc: support RIR8+ ALU opcodes on all backends)
baseline:          388af5b6
change:            - Implement RIR8+ ALU opcodes 69..83 in rcc's RV32,
                     Thumb-2 and Thumb-1 backends: AND/OR/XOR/NOT,
                     SHL/SHRU/SHR/LSRI, LTU/LEU/GTU/GEU, DIVU/MODU, PUTC.
                   - Match rvm semantics: shift counts masked to 5 bits,
                     unsigned divide/modulo by zero yields 0, PUTC writes the
                     low byte through SYS_write.
                   - Teach register-use, destination, link-register and divide
                     helper scans about the new opcodes.  RIR8 v2 (84..97) is
                     still rejected by rcc and stays rvm-only.
                   - Add a hand-assembled tests/rir8plus.rir fixture plus
                     expected output to tinyos-script/tools/test.py (rvm golden
                     and rcc ELF checks on all three backends).
                   - Refresh rcc/port/toscc/TOOLCHAIN docs and remove the stale
                     pinned-copy instructions.
target/config:     TinyOS default rv32 + all 21 targets; tinyos-script host
                   suite; QEMU rv32, rv32smp, arm (mps2) and custom RIR8+
                   native images
board/port/image:  host + QEMU only (no board attached); ESP32-C3/rv32,
                   RP2350/thumb2, RP2040/thumb1, arm-rir configs built
toolchain:         go1.27.3 windows/amd64; clang 23.1.4; Python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS
                   - go build ./...: PASS
                   - go vet ./...: PASS
                   - go test ./... -count=1: PASS (cmd/tostest 1.283s,
                     internal/build 4.086s, internal/menu 0.414s; no skips)
                   - tinyos-script/tools/test.py: ALL TESTS PASS
                     (50 golden/native RV32 ELF cases including rir8plus,
                     thumb2/thumb1 50-image ELF checks)
                   - tinyos-script/tools/check_docs.py: DOC CHECK OK (7 files)
                   - tinyos-script/tools/check_target_build.py --cc clang:
                     TARGET BUILD OK (csc/rvm/rcc against TinyOS headers)
T1:                PASS
                   - go run ./cmd/tos build all: all 21 targets built
                   - esp32c3-rir, rpi-pico2-rir, rpi-pico-rir, arm-rir configs
                     built; rcc window measurements recorded below
T2:                PASS
                   - standard smoke rv32 / rv32smp / arm: SMOKE TEST OK
                   - prot stack expect checks arm/rv32: SMOKE TEST OK
                   - scripts/rvm-cover.py: rv32 and --target arm PASS
                     (cover/state/ready both backends match, binfmt args PASS)
                   - custom RIR8+ image (all 15 new opcodes, shift mask 33->1,
                     DIVU/MODU by zero, PUTC): native output matches rvm on
                     QEMU rv32-rir and arm-rir (thumb2)
                   - thumb1 native output also matches rvm on QEMU arm mps2
                     using a temporary worktree image with rcc_arch=thumb1
                     (temporary worktree removed after the run)
T3:                NOT RUN (no board attached)
T4:                NOT RUN
logs:              local temp: rir8plus_go_build.log, rir8plus_go_vet.log,
                   rir8plus_go_test.log, rir8plus_script_test.log,
                   rir8plus_build_all.log, rir8plus_t2_smoke.log,
                   rir8plus_rvm_cover_rv32.log, rir8plus_rvm_cover_arm.log,
                   rir8plus_native_rv32.log, rir8plus_native_arm.log,
                   rir8all_smoke_thumb1.log, rir8all_smoke_rv32.log,
                   rir8all_smoke_arm.log
window:            baseline 388af5b6 measured in a temporary worktree with the
                   same host/toolchain; span is raw ELF PT_LOAD span.
                   target/backend     baseline text/span   current text/span   window  next-bucket headroom
                   C3/rv32            27,578 / 109,544    28,256 / 110,440    108 KiB 152 B
                   RP2350/thumb2      26,126 / 106,528    26,918 / 107,424    108 KiB 3,168 B
                   RP2040/thumb1      24,204 / 104,840    24,956 / 105,608    104 KiB 888 B
                   arm-rir (mps2)     26,126 / 106,528    26,918 / 107,424    128 KiB (16 KiB stack + 4 KiB guard in window; 64 KiB grain)
                   All three fit their previous window bucket; C3/rv32 is only
                   152 B below the 112 KiB bucket, so the next code growth will
                   bump it to 112 KiB (still inside the 128 KiB budget).
notes:             - RIR8 v2 (version=2, 84..97) remains an explicit rcc
                     rejection; no v2 native support was added.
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
