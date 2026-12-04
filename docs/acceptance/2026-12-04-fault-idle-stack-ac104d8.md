commit: ac104d8
change: the fault-idle scratch stack drops from 4 KiB to 512 B per core; the frame's `kern_sp` is the core's kernel stack explicitly, and the stack bottom is a canary that reports an underrun.
baseline: 3442460 (8 KiB of .bss in every ARM image, single-core included)
target/config: QEMU rv32 / rv32smp / arm, defaults; `tos build all` for the 18-target matrix; `rpi-pico`, `-smp` and `rpi-pico2` built for the size delta
board/port/image: none - no RP board attached to this host.
toolchain: go 1.27.3 windows/amd64, clang 23.1.4, qemu 11.1.3, python 3.14.9
host: Windows 11, PowerShell

T0: `go build ./...` PASS; `go vet ./...` PASS; `go test ./... -count=1` PASS.
T1: `go run ./cmd/tos build all` -> PASS, 18/18 targets built.
T2: smoke (`ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack,
    crash, rselftest`): arm PASS (MemManage + UsageFault dumps still print),
    rv32 PASS, rv32smp PASS.
    soak `python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm`
    -> 3/3 PASS (19520 / 19520 / 3264 tasks).
T3: NOT RUN - no RP2040/RP2350/Pico 2/ATK board on this host.
T4: NOT RUN - same.

size, `objdump -h` .bss before -> after (identical -7168 B everywhere):
    arm (mps2)      187,976 -> 181,832
    rpi-pico         58,824 ->  51,656
    rpi-pico-smp     67,016 ->  59,848
    rpi-pico2       126,104 -> 118,936

why 512 B is enough (compiler output, not an estimate):
    clang -fstack-usage on kernel/process.c with the real per-target flags
    - process_fault_thread_idle  0 B   (mps2 -O2, M33 -Os, M0+ -O2)
    - process_ktask_yield        0 B   (same three)
    - sched_switch            48/56 B  runs on MSP, not on this stack
    The frame returns to Thread mode on PSP, so `arm_frame_priv()` re-bases
    its `kern_sp` to `CPU_KSTACK_TOP()` before `arm_resume()` installs MSP -
    SVC, SysTick and the nested `sched_switch` use the core's 8/16 KiB
    kernel stack.  The scratch stack keeps only the 32-byte hardware frame,
    popped by the exception return that enters the loop.

notes:
- The 4 KiB figure assumed handlers ran on the scratch stack.  They never
  did: the re-base in `arm_frame_priv()` is the same one every user frame
  gets.  `kern_sp` is now named at build time instead of relying on that.
- Canary: the first word is 0 (never used) or `0x1d1e57ac`; anything else on
  the next entry prints `[fault] idle stack overflow on cpu N`.  There is no
  guard below the array, so a silent overflow would otherwise land in the
  next .bss object.
- QEMU arm does not take this path: on one core the woken parent is always
  runnable, so `sched_switch()` never reaches the idle branch.  The runtime
  exercise is the RP2040 SMP crash soak, which does enter it on the faulting
  core (11873 cycles at `2636f7d`); requested in #104 with the fault-deferral
  re-run, including "no `[fault] idle stack overflow` line".
