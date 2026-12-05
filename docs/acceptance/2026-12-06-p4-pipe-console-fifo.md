# 2026-12-05/06 ESP32-P4：管道打通（USJ FIFO 丢字节），piperace 单对通过

commit: 207f825
change: `board/esp32p4-generic/platform.c` 覆盖 `plat_console_can_take()`，
    用 USJ 的发送 FIFO 状态回答"能否再收一个字节"
baseline: 964722a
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
| 硬件 | `piperace 1 1` | PASS：`p0: sent 1 KiB, verified 1 KiB`，`4 ms 250 KiB/s`，`piperace: ok` |
| 硬件 | `ls /bin \| wc` | PASS → `5 46 330` |
| 硬件 | `cat /proc/uptime \| wc` | PASS → `1 1 6` |
| 硬件 | `sleep 1500` 后 `cat /proc/uptime` | PASS → `1.906` |
| 硬件 | `piperace 2 8` / `4 32` | 仍未通过：中途 tick 停摆，控制台停在半行（§40） |

## 定位过程（事件环 + JTAG）

1. 先证明管道本身正确：环里记录到写端 `exit=1 KiB`、读端 `exit=1 KiB`、
   两次 `REAP` 都交回父进程、管道引用归零后释放；父进程也确实调用了
   `wait(4)` 并取到记忆里的退出码。
2. 父进程的后续输出"消失"，但 `write(1, ...)` 在内核侧返回
   `n == len`（日志 tag CON-WR: `len=32 n=32`）。说明丢在更底层。
3. `usj_putc()` 在 `IN_DATA_FREE` 为 0 时自旋 2,000,000 次后**照写**，
   64 字节 IN FIFO 满时字节被硬件丢弃；而板级没有覆盖
   `plat_console_can_take()`，通用实现只看 secondary sink（P4 只有一个
   控制台），所以 `console_write_some()` 永远认为"能收"，不会返回短计数。
4. 覆盖 `plat_console_can_take(need)` 为 `need <= plat_console_tx_room()`
   后，写回落到 `write_all()` 的 yield 重试路径，输出不再丢。

## 说明

- 只改板级一个函数；`console_write_some()` 的 250 tick 兜底保留，
  主机一直不读时行为不变。
- `piperace 2 8`/`4 32` 的问题与管道无关：多进程跑动时 ROM 的 flash 读把
  CLIC 定时器行留成 `ip=1`（`0x1fc00100`→`0x1fc00101`，`mie` 恒 0），tick
  停摆后控制台跟着停。已记入 OPEN-ITEMS §40，并写进 `P3-NOTES.md`。

## 复跑

```
go run ./cmd/tos build -target esp32p4-generic
esptool --port COM9 --before default-reset --after hard-reset write-flash 0x2000 build/tinyos-esp32p4-generic.bin
esptool --port COM9 --before default-reset --after no-reset write-flash 0x80000 build/tinyos-ramdisk-esp32p4-generic.bin
# "tos>" 后：piperace 1 1、ls /bin | wc、cat /proc/uptime | wc、sleep 1500
```
