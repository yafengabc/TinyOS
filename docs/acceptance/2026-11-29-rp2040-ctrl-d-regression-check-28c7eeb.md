# RP2040 Ctrl-D 回归排查（2026-11-29）

```text
commit:            28c7eeb
change:            无源码改动保留；Ctrl-D 打印后卡死、无 RPI-RP2
baseline:          6b02e41（11-25 当时板测 PASS 的旧镜像）
target/config:     rpi-pico / rpi-pico-smp，defaults
board/port/image:  RP2040 Pico；UART0 COM20；CDC 2e8a:000a；HEAD UP/SMP + 6b02e41 -smp
toolchain:         go 1.27.1 windows/amd64；clang 23.1.4；python 3.13.14
host:              Windows / Git Bash
T0:                PARTIAL — gofmt/go build/go vet PASS；go test FAIL
                   （TestPinnedToolchainSources，未改代码基线同样 FAIL；skips 4）
T1:                PASS 18/18（清理 files.local 后）
T2:                NOT RUN（见 OPEN-ITEMS；RP2040 无 QEMU）
T3:                FAIL — 下表 5 组全部打印后无盘
T4:                NOT RUN
logs:              build/testlogs/*.log、build/accept-bootsel-fix-smp.log（本地，不入库）
notes:             卡片 push 后写；rebase 后本卡提交为 f2fb4cd。
```

| 镜像 / 变体 | 结果 |
|---|---|
| `28c7eeb` `-smp` / UP | `[bootsel] ROM reset_usb_boot()` → 10 s 无盘，shell 不答 |
| `28c7eeb` + 跨核 watchdog flag | 同上，假设证伪 |
| `28c7eeb` + 寄存器/core1 探针 | `cpu=0 tick=0x160c rosc=0xfab000 boot=0x25b5`；core1 无输出 |
| `6b02e41` `-smp`（11-25 旧镜像） | 同上，排除 0.5.0 代码回归 |

失败后只剩 CH343（COM20），TinyOS CDC 与 ROM BOOTSEL 设备都没出现。结论：不是 0.5.0
回归；根因当时未定位，Ctrl-D 保持 OPEN。speculative 补丁已全部撤销。
