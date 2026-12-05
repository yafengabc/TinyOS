# 2026-12-05 ESP32-P4：U 模式回归 + flash 文件系统跑通（JTAG 定位）

commit: 561bfed
change: `.Lrestore` 按 `mcause.MPP` 恢复返回特权级（P4 CLIC）；exec 时刷 cache；
    ROM cache 调用后重装定时器；启用 `fs_backing = flash`（littlefs @ 0x80000）
baseline: 6cb2cce
target/config: `esp32p4-generic`（rv32imac，heap 48k，kstack 8k，flash 16m/512k）
board/port/image: ESP32-P4 rev v3.2，COM9 USB-Serial/JTAG，16 MB flash
    kernel `build/tinyos-esp32p4-generic.bin` @ 0x2000
    fs `build/tinyos-ramdisk-esp32p4-generic.bin` @ 0x80000
toolchain: go 1.27.3 windows/amd64，clang 23.1.4，esptool 5.6.0，
    openocd-esp32 v0.12.0-esp32-20260831（内置 USB-JTAG）
host: Windows 11 / PowerShell

## 结果

| 级别 | 内容 | 结果 |
|---|---|---|
| T0 | `go build ./...`、`go test -count=1 ./...` | PASS |
| T2 | QEMU smoke rv32 / rv32smp / arm | 3/3 PASS |
| 硬件 | `sleep 2000` 后 `cat /proc/uptime` | **2.414**（tick 正常） |
| 硬件 | `ls /bin`、`help`、`cat /proc/uptime`、`hello` | PASS，提示符返回 |
| 硬件 | 用户态 | JTAG 抓到的 `ecall` 为 **ECALL_U**（修复前是 ECALL_M） |
| 硬件 | `A \| B`、`piperace` | **FAIL**（OPEN-ITEMS §39） |

## JTAG 证据（修复前）

`openocd -f board/esp32p4-builtin.cfg -c "init" -c "halt" -c "reg pc" ...`
halt 后：

```
halt cause (11) - (ECALL from M-mode)
pc=0x4ff69214  mcause=0x0800000b  mepc=0x4ff686a4  mstatus=0x80
```

shell 的 `ecall` 来自 M 模式 → 用户任务一直在 M 模式。P4 CLIC 的 `mret`
用 **mcause.MPP** 决定返回特权级（`mstatus.MPP` 不生效）。另一个 JTAG
邮箱（kernel SRAM）显示 tick 冻结时 `mtimecmp` 已过期、CLIC line ip=0。

## 修复

1. `arch/rv32/start.S` `.Lrestore`：把 frame 的 `mstatus.MPP` 拷进
   `mcause.MPP`，置 `MPIE`，再 `mret`。普通 RISC-V 忽略 mcause，C3/qemu 不变。
2. `plat_prepare_user_frame()`：加载新镜像后刷 cache（取指可见）。
3. `plat_cache_sync_user()`：ROM cache 调用后重装 `mtimecmp` + `mie.MTIE`。
4. `board.conf`：`fs_backing = flash`、`flash_bytes = 16m`、`lfs_offset = 512k`；
   内核 377 KiB → 83 KiB，用户区 0x4FF68000–0x4FFBC000。

## 复跑

```
go run ./cmd/tos build -target esp32p4-generic
esptool --port COM9 --before default-reset --after hard-reset \
  write-flash 0x2000 build/tinyos-esp32p4-generic.bin
esptool --port COM9 --before default-reset --after no-reset \
  write-flash 0x80000 build/tinyos-ramdisk-esp32p4-generic.bin
esptool --port COM9 --after hard-reset run
# moserial/脚本等 "tos>"，输入 "sleep 2000\r" 再 "cat /proc/uptime\r"
```

JTAG 抓寄存器：

```
openocd -f board/esp32p4-builtin.cfg -c "init" -c "halt" \
  -c "reg pc" -c "reg mstatus" -c "reg mcause" -c "reg mepc" \
  -c "resume" -c "shutdown"
```
