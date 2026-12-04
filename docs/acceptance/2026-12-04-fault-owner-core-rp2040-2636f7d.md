commit: 2636f7d
change: user fault on the USB-owner core no longer parks that core inside the HardFault; the deferred report is printed from the pump thread and copied to both consoles
baseline: 1857e94 (SMP CDC `fault isolation` failed; see `2026-12-04-rp2040-104-105-1857e94.md`)
target/config: rpi-pico / rpi-pico-smp, defaults (`tos.conf`)
board/port/image: RP2040 Pico (Pico, 2 MiB flash). CDC `2e8a:000a` serial `E6609CB2D34AB733` = COM29; UART0 via CH343 `1a86:55d3` = COM19.
  rpi-pico.uf2 SHA256 `DE40208A65B324ABD1F6A470712CCBC680087FC30387AE39E96A6E301EDB2FBE`
  rpi-pico-smp.uf2 SHA256 `1BBC6860142DEFBA742DC648D4C4FAC090083CE407DADB1163825FAD353A4756`
toolchain: go 1.27.1, clang 23.1.4, qemu 11.1.2, python 3.14.0
host: Windows 11, PowerShell

T0: `gofmt -l` none; `go build ./...` PASS; `go vet ./...` PASS;
    `go test ./... -count=1` FAIL only `TestPinnedToolchainSources`
    (local `../tinyos-script` copy drift, pre-existing, OPEN-ITEMS §15;
    no file this change touches).
T1: `go run ./cmd/tos build all` -> PASS, 18/18 targets built.
T2: smoke (`ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack,
    deep 3, rselftest`) rv32 PASS, rv32smp PASS, arm PASS; soak NOT RUN.
T3: `scripts/rp2040/accept.py`:
    - rpi-pico-smp, `-p COM29` (USB CDC) -> ACCEPT OK 30/30
    - rpi-pico-smp, `-p COM19` (UART0)    -> ACCEPT OK 30/30
    - rpi-pico,     `-p COM29`            -> ACCEPT OK 30/30
    - rpi-pico,     `-p COM19`            -> ACCEPT OK 30/30
    fault-isolation item returns to the prompt; on CDC the deferred dump is
    allowed to trail the prompt (checked by the soak below).
T4: rpi-pico-smp over CDC, one persistent session, `crash` every cycle
    (prompt + complete `HardFault`/`control=` report required each cycle):
    - 600 s / 11873 cycles PASS on the image built from this change in a
      clean worktree: rpi-pico-smp `EA9C2F6FA4C65D3FDB6AF08CD413E19D22C8BFB91C98FA95F4626CA35E283376`
      (same sources; only the build path differs from the main-tree hash).
    - 180 s / 3562 cycles PASS on the main-tree image above (commit rebuild).
    rpi-pico (single core) 10-minute soak NOT RUN; covered by T3 accept.
NOT RUN: Pico 2 ARM/RV32 (`rpi-pico2*`), ATK ARM/RV32 SMP - no board attached.
    ESP32-C3 not affected (the Thread-mode fault frame is ARM-only; RV32 links
    the weak no-op). RP2040 UART0 fault dump still passes in T3.
logs: not kept (raw serial transcripts local only).

notes:
- Root cause: on a core-0 fault `process_exit() -> sched_switch()` had no
  runnable task (the USB pump sleeps 1 ms), so it entered `sched_idle()`
  inside the HardFault.  HardFault priority -1 cannot be preempted, so the
  tick that wakes the pump never ran; SIE CONNECTED cleared and the prompt
  stayed in the class FIFO.  Core-1 faults passed because core 0 was alive.
- Fix: `sched_switch()` returns a Thread-mode continuation frame when
  `g_fault_exit` is set and nothing is runnable; `process_fault_thread_idle()`
  runs privileged on PSP with interrupts enabled and yields via SVC.  The
  report is deferred to the pump thread and pumped between lines.
- The report is no longer muted from CDC: muting raced the shell prompt and
  truncated it (51/56 B measured).  A CDC session therefore sees the full
  dump; during a CDC session the UART is a best-effort tap and may drop
  bytes by design (`console_sink`).
