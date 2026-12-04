commit: fb83f4b (code); test-side `1b61bbe`, `cf3e0cb`
change: the user-fault report is printed on every ARM board again.  Deferral to a pump is now a board choice (`plat_fault_defer()`, weak default 0 = print synchronously); the fault-idle frame keeps `priv = 1`; deferred reports get one slot per core and are serviced on core 0 only.
baseline: 755fa55 (QEMU arm `crash`/`prot dev`/`prot stack` returned to the prompt with no dump; `1857e94` printed the full report)
target/config: QEMU rv32 / rv32smp / arm / x86, defaults; `tos build all` for the 18-target matrix
board/port/image: none - no RP board attached to this host.  ESP32-C3 not touched (the deferral is ARM-only; RV32 links the weak default).
toolchain: go 1.27.3 windows/amd64, clang 23.1.4, qemu 11.1.3, python 3.14.9
host: Windows 11, PowerShell

T0: `go build ./...` PASS; `go vet ./...` PASS; `go test ./... -count=1` PASS
    (all packages; no `TestPinnedToolchainSources` drift on this host).
T1: `go run ./cmd/tos build all` -> PASS, 18/18 targets built.
T2: smoke (`ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack,
    deep 3, rselftest`): rv32 PASS, rv32smp PASS, arm PASS.
    soak `python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm`
    -> 3/3 PASS (rv32 19520 tasks, rv32smp 19520, arm 3264).
T3: NOT RUN - no RP2040/RP2350/Pico 2/ATK board on this host.
T4: NOT RUN - same.

CI: push `eba50ca` (this card) -> run 47330757272, every job PASS.  The
    `qemu smoke (arm)` log shows `prot stack` -> `[pid 8 cpu 0] MemManage` ->
    SMOKE TEST OK, so the new assertion runs in CI, not only locally.  The
    push before it had the rv32 `Script toolchain chain` leg fail after 17 min
    and pass in 2m30s on the next, identical tree: runner-load flake.

regression check (the point of the change, QEMU arm):
    `tostest smoke -target arm -commands "prot stack, echo after" -expect MemManage`
    - image built from 755fa55: transcript ends at `tos>`, missing "MemManage", exit 1
    - image built from fb83f4b: `[pid 2 cpu 0] MemManage at ...` + full dump, exit 0
    `crash` and `prot dev 0x40070000` print UsageFault/MemManage dumps again.
    `deep 3` prints nothing on QEMU at both commits: no guard inside the QEMU
    window, the recursion walks into the heap (`user/deep.c`), pre-existing.

notes:
- B1 root cause: 2636f7d removed the synchronous print from the handler and
  wired the deferred slot only for rpi-pico; every other ARM board queued a
  report that nothing printed.  Weak `plat_fault_defer() == 0` restores the
  old path; rpi-pico/rp2350 return 1 only once a real printer exists, and
  rp2350 gained the `plat_fault_pump()` hook it was missing.
- B2: `arm_frame_priv()` used `process_current_is_kernel()`, which is false for
  the fault-idle trampoline (no current task).  On the M33 that resumed kernel
  code with nPRIV = 1; the MPU denies its own text and the exception cannot be
  stacked, so the fix would have been a lockup.  The idle frame is named
  explicitly now.
- B4: per-core deferred slots, taken under `plat_irq_save()`; service on core 0
  only, because that is the only core `plat_fault_pump()` services.
- The deferred dump lands *after* the shell prompt, so `scripts/rp2350/accept33.py`
  D group now uses `cmd_fault()` (prompt-or-marker, then a quiet window).  Same
  markers required as before; nothing was relaxed.  `1b61bbe`.
- `tostest smoke -expect` (`cf3e0cb`) pins the arm dump in CI; without it a lost
  report is invisible because the prompt returns either way.
- Pending board evidence: Pico 2 / ATK `accept33` D group and a `crash` soak on
  UART and CDC after this lands (issue #105, #104 follow-up).  Until then the
  deferred ordering is only exercised by the offline stream test and by QEMU's
  synchronous path.
