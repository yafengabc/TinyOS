commit: 46e3336 (fix) / 6d2ea91 (docs)
change: invalidate the per-CPU protection cache when the fault-idle trampoline drops the MPU
baseline: 12e7bc7 (77e9348 disabled the MPU but left cpu_t.prot_valid set)
target/config: defaults (`tos.conf`); rpi-pico2 / rpi-pico2-smp
board/port/image: Raspberry Pi Pico 2 (RP2350), CDC `2e8a:000a` serial
  `62BD11016CFF484E` = COM27, UART0 CH343 = COM19.
  rpi-pico2-smp `65E3EC8F9701EC51C2C6BAA57763498DD7A045A862233295F37BBBBBD1D8AD59`
  rpi-pico2     `37C454B0069AF475B132F4DCDDAD29A53FAEB273CA47493A1F2A9B7E6C31740E`
toolchain: go 1.27.1, clang 23.1.4, qemu 11.1.2, python 3.14.0
host: Windows 11, PowerShell

T0: `go build ./...` PASS; `go vet ./...` PASS; `go test ./... -count=1` FAIL
    only `TestPinnedToolchainSources` (local `../tinyos-script` drift,
    pre-existing, OPEN-ITEMS §15; no file this change touches).
T1: `go run ./cmd/tos build all` -> PASS, 18/18 targets.
T2: smoke (`ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack,
    deep 3, rselftest`) arm PASS, rv32 PASS, rv32smp PASS.
T3 (Pico 2 ARM SMP, `--uf2`, UART0 COM19, --dd-rounds 100):
    accept33 21/21; D group 5/5 MemManage (the map is back on after the
    fault-idle trampoline).
    `prot null` loop: **100/100** (this is the path that drops the MPU).
T4 (Pico 2 ARM SMP): `soak_board -p COM19 -m 10` -> **PASS, 64 cycles**,
    10 commands, no panic/reset.
T3 (Pico 2 ARM UP, `--uf2`, --dd-rounds 100):
    accept33 19/19; `prot null` loop **100/100**.

NOT RUN: ATK ARM (board not attached; same arch path, re-check when it is
  back).  RP2040 / RV32 / ESP32-C3 do not take this path (no MPU /
  different fault path, per the change card) and were not re-run.
logs: not kept.
