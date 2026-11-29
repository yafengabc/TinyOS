# 2026-11-29 — RP2040 Ctrl-D/BOOTSEL 修复尝试（全部 FAIL）

基线：`8c0a768`（已先提交 RP2040 回归排查证据卡）。板：RP2040 Pico，UART0 `COM20`，
CDC `COM29`（成功进 BOOTSEL 时应变成 `RPI-RP2` 盘）。判据：UART0 或 CDC 发 `0x04` 后
出现 `RPI-RP2` 盘，并能把同一 UF2 刷回。本卡的结论是 **NOT FIXED**，没有源码改动被提交。

## 背景

前一张卡已经证明：当前 HEAD 的 UP/SMP，以及 11-25 当时板测通过的 `6b02e41` 旧镜像，
在这块板上都打印 `[bootsel] ROM reset_usb_boot()` 后卡死、无盘。因此不是 0.5.0 代码回归。
本轮尝试了三种软件路径，逐项实测。

## A. 当前 main + USB SOF 强制触发（FAIL）

机制：进 ROM 前不摘 CDC，打开 `USBCTRL.INTE.DEV_SOF`（`0x50110090` bit 17），置
`g_bootsel_force`；`drivers/usb/rp2040/tusb_shim.c` 的 USB IRQ trampoline 在看到 ROM 写入
`WATCHDOG_SCRATCH[4] == 0xb007c0d3` 后直接写 `WATCHDOG_CTRL.TRIGGER`。同时把 CDC 收到的
`0x04` 接到同一个入口。

命令与结果：

- `go run ./cmd/tos build -target rpi-pico-smp` → build ok。
- T0：`gofmt -l` / `go build ./...` / `go vet ./...` / `go run ./cmd/tos build -target rv32` 全部 exit 0。
- `go test ./... -count=1` → exit 1，仅 `TestPinnedToolchainSources`（pre-existing，未改代码基线同样 FAIL）。
- `go run ./cmd/tos build all` → **18/18 通过**。
- 刷入 `build/tinyos-rpi-pico-smp.uf2` 后 `python build/diag_bootsel.py COM20 10`：

```
[bootsel] ROM reset_usb_boot()
bootsel before=[] after=[]
```

10 秒内没有 `RPI-RP2`；之后串口列表只剩 `COM20`（CH343），CDC 端口消失，说明 ROM 调用后
SOF 中断源也没了，强制触发没有等到。

## B. 当前 main + SysTick 强制触发（FAIL）

机制修正：ROM 必须由线程态进入，否则调用它的 SysTick 异常不会再被自己打断。改成由
`usbpump` 内核线程调用 `bootsel_enter_rom()`；ROM 调用后**不再停 SysTick**，tick 在
`g_bootsel_force` 期间不做内核/USB 工作，只在看到 `scratch[4]` 魔数时写
`WATCHDOG_CTRL.TRIGGER`。USB IRQ 的强制路径保留作第二触发源。

命令与结果：

- `git diff --check` 干净；`go run ./cmd/tos build -target rpi-pico-smp` → build ok。
- 本变体**只做了快速构建，未重跑完整 T0/T1**（如实标 `NOT RUN`）。
- 刷入后 `python build/diag_bootsel.py COM20 10`：同样打印
  `[bootsel] ROM reset_usb_boot()`，10 秒内无 `RPI-RP2`，FAIL。

## C. backup/local 整包镜像 `07a3059`（FAIL，另一种失败形态）

远端 `origin/backup/main-local-2026-11-27` 是 11-22 分叉的旧本地线，未包含 11-25 修复。
在独立 worktree 构建：

```
git worktree add --detach build/backup-local-test origin/backup/main-local-2026-11-27
cd build/backup-local-test && go run ./cmd/tos build -target rpi-pico-smp
```

build ok；刷入 `build/backup-local-07a3059-rpi-pico-smp.uf2` 后跑同一个诊断：

```
[bootsel] Ctrl-D disabled: use the BOOTSEL button
bootsel before=[] after=[]
```

它连 ROM 都没进：其 thread-mode 直接调用要求 `IPSR==0`，而这个内核的 idle 在 SVCall 里，
tick 先消费了请求并打印 “disabled”。所以那套 SOF/watchdog/scratch 组合在当前内核上不可用。

## 结论

| 变体 | ROM 是否被调用 | `RPI-RP2` | 结果 |
|---|---|---|---|
| `28c7eeb` UP/SMP、11-25 `6b02e41` | 是 | 否 | FAIL（前一张卡） |
| main + USB SOF force | 是 | 否 | FAIL |
| main + SysTick force（pump 线程进 ROM） | 是 | 否 | FAIL |
| `backup/main-local-2026-11-27` `07a3059` | 否 | 否 | FAIL |

四组软件路径在同一块板上全部失败，继续改 poller/中断源没有依据。根因仍未定位；倾向板级
或 ROM/watchdog 状态问题，而不是仓库里的某段代码。Ctrl-D / 软件进 BOOTSEL 保持 OPEN。

下一步需要用 SWD/OpenOCD 在卡死瞬间抓 `WATCHDOG_CTRL/LOAD/SCRATCH[0,4..7]`、
`PSM_WDSEL`、`USBCTRL.INTE/INTS` 和 PC，或换板/换 USB 线/换主机做对照；不要凭推测继续改代码。

证据（本地，未入库）：`build/bsfix-attempt.patch`（A+B 的完整补丁）、
`build/backup-local-07a3059-rpi-pico-smp.uf2`、`build/testlogs/bsfix-*.log`、
`build/legacy-6b02e41-rpi-pico-smp.uf2`。所有 speculative 源码改动已撤销，工作树干净。
