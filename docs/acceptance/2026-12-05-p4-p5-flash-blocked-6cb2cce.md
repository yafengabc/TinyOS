# 2026-12-05 ESP32-P4 P5：flash 文件系统（部分成功，定时器阻塞已记录）

commit: 6cb2cce
change: 增加 P4 的 SPI flash 块设备（ROM `esp_rom_spiflash_*`，按
    `TOS_HAS_FLASH` 保护）；尝试 `fs_backing = flash`、`lfs_offset = 512k`
baseline: 14ad8a2
target/config: `esp32p4-generic`；测试时临时 `fs_backing = flash`，最终恢复 `embedded`
board/port/image: ESP32-P4 rev v3.2，COM9，16 MB flash
toolchain: go 1.27.3 windows/amd64，clang 23.1.4，esptool 5.6.0，Python 3.14.9
host: Windows 11 / PowerShell

## 结果

| 项 | 结果 |
|---|---|
| T0 `go build`/`go test -count=1 ./...` | PASS |
| T2 QEMU smoke rv32 / rv32smp | 2/2 PASS |
| flash 读：镜像 0x2000 头、挂载 0x80000 的 littlefs | PASS（FS 挂载，无 mount failed） |
| 内核体积 | 377 KiB → **83 KiB**；用户区 48 KiB → 0x4FF68000–0x4FFBC000 |
| 外部程序加载运行（`hello`、`help`、`cat /proc/uptime`） | 有输出，但**执行中途系统停住** |
| exec 后定时器 | **FAIL**：U 模式第一个 tick 后 CLIC line 7 不再送达 |

## 证据

flash 模式下启动并执行：

```
tos> cat /proc/uptime
0.415
（之后无提示符，sleep/wait 不再被唤醒）
```

`hello` 输出 `hello from ring 3!` / `pid=` 后停在同一位置；`pwd`、`echo`
（内置、不 exec）正常，tick 继续。

## 已排除

- PMP：换成 0–16 GiB RWX 开放映射仍复现。
- 缓存同步：`Cache_WriteBack_Invalidate_All` 是加载后取指正确所必需；
  去掉后子进程 `illegal instruction at 0x4ff6c000`。
- CLIC 优先级 1 / 0xFF、`mstatus.MPIE`、tick 内重写 `mtimecmp` 和 CLIC line。
- 只来自 U 模式的 tick 不是问题：shell 单独运行（无 exec）时 U 模式 tick 正常。

## 结论与状态

P5 的 flash 路径本身可用（ROM 地址：read `0x4FC00158`、write `0x4FC00154`、
erase `0x4FC0014C`、config `0x4FC00168`），但 P4 CLIC 在 **exec + 任务切换后的
第一个 U 模式 tick** 之后停止送中断，shell 因此卡在 `wait`。开启 flash FS 会让
shell 变成不可用，所以 `board.conf` 恢复 `fs_backing = embedded`；flash 代码留在
`platform.c` 的 `#if TOS_HAS_FLASH` 里，改配置即可启用。

阻塞与下一步见 [`docs/OPEN-ITEMS.md`](../../docs/OPEN-ITEMS.md) §38。

## 复跑

```
# 临时启用（修好 §38 之后）
# board/esp32p4-generic/board.conf: fs_backing = flash, flash_bytes = 16m, lfs_offset = 512k
go run ./cmd/tos build -target esp32p4-generic
esptool --port COM9 write-flash 0x2000 build/tinyos-esp32p4-generic.bin
esptool --port COM9 write-flash 0x80000 build/tinyos-ramdisk-esp32p4-generic.bin
```
