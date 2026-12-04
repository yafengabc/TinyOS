commit: b92c973
change: 测量点与 tick 门控：内核栈高水位（`/proc/stack` 每 CPU 一行）、未对齐 bounce 计数（`/proc/lfs`）、无输入时 `process_console_kick()` 不取 `proc_lock`
baseline: 9e09f6e / 5b26517（评审第二批）
target/config: QEMU x86/rv32/rv32smp/arm；`build all` 18/18
board/port/image: 本机无板。真机的 `/proc/stack` 读数与 bounce 全流程计数 `NOT RUN`
toolchain: go 1.27.3 windows/amd64，clang 23.1.4，qemu 11.1.3，python 3.14.9
host: Windows 11 / PowerShell

T0: `go build ./...` PASS；`go vet ./...` PASS；`go test ./... -count=1` PASS。
T1: `go run ./cmd/tos build all` -> PASS，18/18 targets built。
T2: smoke（标准 T2 命令 + `cat /proc/stack` + dump 断言）x86/rv32/rv32smp/arm PASS；
    soak `scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm` -> 3/3 PASS。
T3/T4: `NOT RUN`（无板）。

QEMU 读数（含启动 CPU 的 1 KiB paint 余量，是上界）：
    rv32      cpu0 1.9 KiB of 16 KiB
    rv32smp   cpu0 1.9 KiB, cpu1 1.9 KiB
    arm       cpu0 2.1 KiB
`/proc/lfs` 新增 `bounce` 计数：rv32 上 `wfile` + `ls` 流程后为 **0**。

notes:
- 内核栈：`kstack_check()` 以前只知道底部哨兵有没有被踩。现在启动时给每个核的
  栈块填 `0xA5`（启动 CPU 只填当前 SP 以下、留 1 KiB；secondary 在 `cpu_init()`
  释放前整块填），`/proc/stack` 扫描最深的非 paint 字节。启动 CPU 的读数因此是
  上界（多算约 1 KiB），对“能不能降到 8 KiB”是安全方向。
- 板侧下一步：跑一遍 `accept33` + `dd` + `csc` + `xfer`，再 `cat /proc/stack`，
  取最大值。如果远低于 8 KiB，再单独改 `TOS_KSTACK_BYTES`（不在这批里）。
- bounce：`/proc/lfs` 的 `bounce` 就是 C5 的前置计数。板侧 `dd`/`csc`/`xfer`
  全流程后仍为 0，才可以删 4 KiB 缓冲；删的时候必须把 `count` 守卫改成
  `sizeof(bounce)/512`（评审 §4.4）。
- tick：`process_console_kick()` 在取 `proc_lock` 前先读 `tty_line_ready()` /
  `tty_raw_ready()`；队列只由读 syscall 和这个函数消费，漏判最多把交接推迟到下
  一次调用（中断 drain 入队后也会立刻再调一次）。
- 未做：C8（量产关 diag/procfs，产品取舍，保留全量诊断 CI 目标）；
  `sched_pick()` 位图（评审自己的结论是不建议）。
