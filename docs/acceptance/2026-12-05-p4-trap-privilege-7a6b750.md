# 2026-12-05 ESP32-P4：陷阱/返回特权级按栈判定（管道问题定位到一半）

commit: 7a6b750（文档恢复 79cce86）
change: rv32 的 trap entry 和 `.Lrestore` 按被中断的 `sp` 决定用户/内核路径；
    P4 上从 idle 唤醒不再把用户任务带回 M 模式；kstack panic 带 frame 诊断
baseline: 561bfed
target/config: `esp32p4-generic`（flash FS，`lfs_offset = 512k`）
board/port/image: ESP32-P4 rev v3.2，COM9；QEMU rv32/rv32smp/arm
toolchain: go 1.27.3，clang 23.1.4，esptool 5.6.0，
    openocd-esp32 v0.12.0-esp32-20260831（内置 USB-JTAG）
host: Windows 11 / PowerShell

## 结果

| 级别 | 内容 | 结果 |
|---|---|---|
| T0 | `go build ./...`、`go test -count=1 ./...` | PASS |
| T2 | QEMU smoke rv32 / rv32smp / arm | 3/3 PASS |
| 硬件 | `ls`、`cat /proc/uptime`、`help`、`sleep` + uptime | PASS |
| 硬件 | `piperace 2 8` | 打印 `spawn p0`、`spawn p1`、`2 pair(s), 8 KiB each`；数据/等待阶段仍 fault |
| 硬件 | `echo hi \| cat` | FAIL（同上，PC=0/ra=0） |

## JTAG 证据

修复前（`piperace`）：

```
kernel stack out of bounds: sp=4ffb9d30 mst=1880 mc=b8000007 epc=4ff6c48a usp=4ffb9dc0
```

frame 落在用户栈、MPP=M，说明任务在 M 模式用用户栈被 tick 打断。把 trap entry
和 `.Lrestore` 改为“`sp >= __app_base` 即用户任务”之后，`piperace` 能同时
拉起两个子进程并打印 summary。

仍存在（管道数据/等待阶段）：

```
pc 在 plat_panic_halt，mepc=0、ra=0、mcause=0x38000001
```

即 M 模式跳到 0 的 instruction access fault。已记录在 OPEN-ITEMS §39，
下一步抓 `ra=0` 的调用栈。

## 说明

- 特权级按栈判定在 C3/qemu-virt 上与原 `mstatus.MPP` 判定完全一致
  （用户栈都在 `__app_base` 以上），T2 3/3 验证。
- `7a6b750` 的脚本化文档编辑误截断了 `docs/OPEN-ITEMS.md`；`79cce86`
  从 `b7c344f` 恢复并追加 §39 进展。

## 复跑

```
go run ./cmd/tos build -target esp32p4-generic
esptool --port COM9 --before default-reset --after hard-reset write-flash 0x2000 build/tinyos-esp32p4-generic.bin
esptool --port COM9 --before default-reset --after no-reset write-flash 0x80000 build/tinyos-ramdisk-esp32p4-generic.bin
# "tos>" 后：ls /bin、cat /proc/uptime、help、piperace 2 8
```
