# RP2040 BOOTSEL 修复尝试（2026-11-29）

```text
commit:            28c7eeb（被测代码；无源码改动保留）
change:            三种软件 BOOTSEL 路径 + 官方 MicroPython 硬件对照
baseline:          none
target/config:     rpi-pico / rpi-pico-smp，defaults；backup/local 07a3059 同目标
board/port/image:  RP2040 Pico；UART0 COM20；CDC 2e8a:000a；RPI-RP2 盘为判据
toolchain:         go 1.27.1 windows/amd64；clang 23.1.4；python 3.13.14
host:              Windows / Git Bash
T0:                PARTIAL（仅 A 变体跑；TestPinnedToolchainSources pre-existing FAIL）
T1:                PASS 18/18（A 变体）；B 变体仅快速构建
T2:                NOT RUN
T3:                FAIL ×3；MicroPython PASS（见下表）
T4:                NOT RUN
logs:              build/testlogs/bsfix-*.log、build/diag_bootsel.py 输出（本地，不入库）
notes:             卡片 rebase 后提交 a187981；旧名 8c0a768 已不存在，文件已重命名。
```

| 变体 | ROM 调用 | `RPI-RP2` | 结果 |
|---|---|---|---|
| main + USB SOF 强制 watchdog（保留 CDC，IRQ 写 TRIGGER） | 是 | 否 | FAIL |
| main + SysTick 强制 watchdog（`usbpump` 线程进 ROM） | 是 | 否 | FAIL |
| `backup/main-local` `07a3059` 整包 | 否（`Ctrl-D disabled`） | 否 | FAIL |
| 官方 MicroPython v1.29.0 `machine.bootloader()` | 是 | 是 | **PASS（硬件对照）** |

MicroPython 固件：`RPI_PICO-20260824-v1.29.0.uf2`，
`sha256=e1160e602e277d85920adb5fe741435edccba9ba6ecadc85fdab75252eeff4e9`；
刷入后 CDC `COM9`，REPL 执行 `import machine; machine.bootloader()` → `F:/INFO_UF2.TXT` 出现。
源码对照：`mp_machine_bootloader()` 只有 ROSC 使能 + `reset_usb_boot(0,0)`，且 RP2 端口
tickless。故根因是 TinyOS 软件（其 1 kHz SysTick 每毫秒清 watchdog），不是板级硬件。
Ctrl-D 保持 OPEN；按用户要求停止改代码/刷板。补丁与镜像留在 `build/`（不入库）。
