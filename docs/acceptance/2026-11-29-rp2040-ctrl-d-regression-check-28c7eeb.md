# RP2040 Ctrl-D 回归排查：当前板复现，但 11-25 旧镜像同样失败（2026-11-29）

```text
TinyOS commit:     28c7eeb5cc5e4dcb99671141b268f6bdc8bbdec4
change:            无源码改动保留；诊断补丁与跨核修复假设均已撤销
board/port/image:  RP2040 Pico；UART0 = COM20（CH343），CDC = 2e8a:000a；
                   rpi-pico / rpi-pico-smp，以及 11-25 的 6b02e41 -smp 旧镜像
toolchain:         go 1.27.1 windows/amd64；arm-none-eabi（msys ucrt64）
T0:                PARTIAL — gofmt/go build/go vet PASS；go test FAIL
                   （TestPinnedToolchainSources，未改代码基线同样 FAIL）
T1:                PASS — 清理 files.local 后 18/18（首次 16/18，见 §2）
T2:                NOT RUN — 未保留源码改动；RP2040 无 QEMU 镜像
T3:                FAIL — Ctrl-D 打印后卡死、无 RPI-RP2；HEAD/UP/SMP/
                   11-25 旧镜像全部相同
T4:                NOT RUN
结论:              不是 0.5.0 代码回归；根因未定位，Ctrl-D 仍未修好
```

## 1. 结论先看

用户报告 `Ctrl-D` 在 0.5.0 重构后失效。实测当前板确实失效，但**把 2026-11-25
当时板测通过的 `6b02e41` 重新构建并刷到同一块板上，现象完全一致**。因此不能把这次
失效归因于 0.5.0 的 USB pump 线程化或之后的代码改动；相反，11-25 的“板测 PASS”
与当前板状态之间存在未解释的环境/硬件差异。

本轮尝试过的跨核假设（`f46d885` 把 ROM 调用从 core 0 tick 挪进通用 poller，core 0
tick 仍清 watchdog）被实测证伪：诊断镜像显示看到 `0x04` 的就是 **core 0**。所有
speculative 改动已撤销，工作树干净。

## 2. T0 / T1

日志在 `build/testlogs/`（本地，不入库）：

- `gofmt.log`、`go-build.log`、`go-vet.log`：均空输出、退出码 0。
- `go-test-plain.log` / `go-test.log`：`TestPinnedToolchainSources` FAIL，
  `user/{csc,rvm,rcc}` 与 `../tinyos-script` 不一致。把 `platform.c` 临时恢复成
  HEAD 后在未改代码基线上复跑，同一失败；与本轮调查无关。
  skip 列表 4 项：`TestLittlefsImageRoundTrip`、`TestELFToMini`、
  `TestMiniHeaderFields`、`TestCorruptDetected`。
- `t1-build-all-clean.log`：`all 18 targets built`。首次 `t1-build-all.log` 为
  16/18：`rp2350-generic` 与 `rp2350rv-generic` 的 MKFS 报 `No more free space 0x12`
  （307200 B 分区）；未改代码基线复跑同样失败。根因是本地 `files.local/` 里
  44 个 `t1-*.c` 实验文件被 `internal/build/ramdisk.go` 塞进文件系统镜像。
  已将 `files.local/`、`.trae/` 和两个 `__pycache__` 移到
  `build/local-stash-20261129/`（可恢复、不入库）后全绿。

## 3. T3：板级实测矩阵

所有镜像都通过人工 BOOTSEL 按键刷入；刷机本身正常，能从 `RPI-RP2` 拷回并启动。

| 镜像 | 命令 / 输入 | 结果 |
|---|---|---|
| `28c7eeb` `rpi-pico-smp` | `python build/diag_bootsel.py COM20 10`，UART0 单字节 `0x04` | 打印 `[bootsel] ROM reset_usb_boot()`，10 s 无 `RPI-RP2`，无新启动行 |
| `28c7eeb` + 跨核 flag 修复 | 同上 | 现象不变；假设证伪 |
| `28c7eeb` + 寄存器探针 | 同上 | 见 §4；ROM 调用前的时钟/ROM 前置条件正常 |
| `28c7eeb` + core1 watchdog 探针 | 同上 | core1 在交接期间一行都没打印，说明 core1 也被停住 |
| `28c7eeb` `rpi-pico`（UP） | 同上 | 现象相同，排除 SMP 专属 |
| `6b02e41` `rpi-pico-smp`（11-25 旧镜像） | 同上 | **现象相同**，排除 0.5.0 回归 |

失败后的 USB 设备列表只剩 CH343（COM20）；TinyOS 的 CDC（`2e8a:000a`）已断开，
但 ROM BOOTSEL 设备（`2e8a:0003`）也没有出现，主机上没有 `RPI-RP2` 盘。UART0
上 `uptime` / `ps` 均不再应答，板子卡在 ROM 的 `__wfi()` 里。

`build/accept-bootsel-fix-smp.log` 是修复假设镜像刷入后的 30 项 accept：
29/30 PASS，唯一 FAIL 是 `clock advances with wall time`（delta 1.112 s、wall
1.354 s）；该项与本轮 BOOTSEL 改动无关，且后续旧镜像对照未再单独跑。

## 4. 寄存器探针（调用 ROM 前）

在 `boot(0u, 0u)` 前从 core 0 读到：

```text
[bootsel] ROM reset_usb_boot()
[bsdbg] cpu=0x00000000 ctrl=0x000f4240 load=0x00000000 tick=0x0000160c rosc=0x00fab000 boot=0x000025b5
```

按 pico-sdk `hardware/regs/watchdog.h` 解读：

- `ctrl=0x000f4240`：`ENABLE`(bit30)=0，`TIME`=1,000,000 —— 调用前 watchdog
  disabled，倒计时是旧值；这正是我们自己的 tick 每毫秒清掉的状态。
- `load=0x00000000`：`LOAD` 是 WF（只写）寄存器，读回 0 属正常。
- `tick=0x0000160c`：`CYCLES`=12、`ENABLE`(bit9)=1、`RUNNING`(bit10)=1 ——
  1 MHz watchdog tick 确实在跑。
- `rosc=0x00fab000`：MicroPython `machine.bootloader()` 同款使能值。
- `boot=0x000025b5`：ROM 表查到的 `reset_usb_boot()` 入口，Thumb 位正确、非空。

所以 ROM 调用前已知的前置条件都满足；卡住发生在 `boot()` 之后。由于 core 0 已进
ROM `__wfi()`，本轮加的 core1 周期探针试图观察 ROM 是否 arm 了 watchdog，但 core1
没有任何输出，无法据此区分“ROM 没 arm”和“core1 被停住”。

## 5. 下一步建议（未做）

1. 用 SWD/OpenOCD 在卡死瞬间读 `WATCHDOG_CTRL`/`LOAD`/`SCRATCH[4..7]` 和
   `PSM_WDSEL`，确认 ROM 是否写了 ENABLE、是否被硬件复位。
2. 换一块 RP2040 板或换一根 USB 线/主机口，排除当前板的 watchdog/USB 状态异常。
3. 若必须软件绕开，需要一条不依赖 ROM wrapper PC 的 BOOTSEL 路径；旧的
   “scratch 魔法 + 强制 TRIGGER”已经证明会复位但回到 flash，不能直接恢复。

**不要**把本轮被证伪的跨核 flag 补丁当成修复提交；当前 `board/rpi-pico/platform.c`
已恢复到 `28c7eeb` 原样。Ctrl-D 相关 issue 保持 OPEN。
