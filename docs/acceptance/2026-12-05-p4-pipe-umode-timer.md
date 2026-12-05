# 2026-12-05 ESP32-P4：CLIC 返回窗口 + ROM 清掉 tick（管道打通）

commit: 964722a
change:
  - `arch/rv32/start.S`：`.Lrestore` 的特权判定与 `mstatus`/`mcause` 写入挪到
    寄存器恢复之后、`mret` 之前；按被中断的 `sp` 决定 U/M
  - `arch/rv32/platform.c`：`from_user()` 按 sp 判定；`ECALL_M` 在用户栈上时
    按用户系统调用分派；fault 报告带 pid
  - `board/esp32p4-generic/platform.c`：`p4_timer_reready()`；flash 读/写/擦除
    结束后重设 CLINT 比较器与 `mie.MTIE`
baseline: 08f86a3
target/config: `esp32p4-generic`（flash FS，`lfs_offset = 512k`）
board/port/image: ESP32-P4 rev v3.2，COM9（USB-Serial/JTAG）；QEMU rv32 /
    rv32smp / arm
toolchain: go 1.27.3，clang 23.1.4，esptool 5.6.0，
    openocd-esp32 v0.12.0-esp32-20260831
host: Windows 11 / PowerShell

## 结果

| 级别 | 内容 | 结果 |
|---|---|---|
| T0 | `go build ./...`、`go test -count=1 ./...` | PASS |
| T2 | QEMU smoke rv32 / rv32smp / arm | 3/3 PASS |
| 硬件 | `ls /bin`、`cat /proc/uptime`、`help` | PASS |
| 硬件 | `sleep 1500` 后 `cat /proc/uptime` | PASS → `2.020` |
| 硬件 | `ls /bin \| wc` | PASS → `5 46 330` |
| 硬件 | `cat /proc/uptime \| wc` | PASS → `1 1 6` |
| 硬件 | `piperace 1 1` | 打印 `spawn p0` 与 `1 pair(s), 1 KiB each` 后阻塞在 `wait()`（见下） |

## JTAG 证据

1. **CLIC 在 `mstatus.MIE=0` 时仍投递中断**：idle 循环（`plat_cpu_idle`，
   `mstatus=0x1880`）每 1 ms 被 tick 打断；`.Lrestore` 的
   “写 `mcause.MPP` → 恢复 25 个寄存器 → `mret`” 窗口因此可被抢占。
   一次落入窗口的 tick 退出后 `mcause.MPP=M`，外层 `mret` 把用户任务送回
   M 模式；该任务的下一条 `ecall` 报 cause 11，被 `process_ktask_syscall()`
   当成内核线程系统调用，随后 `mepc=0`/`ra=0`、panic。
2. **tick 停摆**：读目录之后 `mie=0`、`mip=0`（`reg mie`/`reg mip`），
   `tick_count` 只剩每秒 1–3 次（每次 JTAG halt/resume 唤醒一次）。
   ROM 的 SPI-flash 读清掉 `mie`，只有 exec 的 cache 同步路径补过。

## 说明

- 特权按栈判定在 C3/qemu-virt 上与原 `mstatus.MPP` 判定一致（用户栈都在
  `__app_base` 以上），T2 3/3 验证。
- 仍有一个 `mret` 前 2 条指令的窗口去不掉；漏过去的任务下一拍被
  `from_user()`/trap entry 按 sp 拉回 U 模式，只多跑最多一个 tick。
- `piperace` 的阻塞是 §40 记录的新问题：写端第一次 `write()` 得到 EPIPE
  （管道 `readers==0`），因为 piperace 先 `dup2`+`exec` 写端、再连读端，
  而现在 tick 会真的在两句之间抢占父进程。

## 复跑

```
go run ./cmd/tos build -target esp32p4-generic
esptool --port COM9 --before default-reset --after hard-reset write-flash 0x2000 build/tinyos-esp32p4-generic.bin
esptool --port COM9 --before default-reset --after no-reset write-flash 0x80000 build/tinyos-ramdisk-esp32p4-generic.bin
# "tos>" 后：ls /bin、cat /proc/uptime、sleep 1500、ls /bin | wc
```
