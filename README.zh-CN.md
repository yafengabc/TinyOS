# TinyOS

[![Build flashable images](https://github.com/yafengabc/TinyOS/actions/workflows/images.yml/badge.svg)](https://github.com/yafengabc/TinyOS/actions/workflows/images.yml)
[![Latest release](https://img.shields.io/github/v/release/yafengabc/TinyOS)](https://github.com/yafengabc/TinyOS/releases)
[![Online demo](https://img.shields.io/badge/demo-browser-74d99f)](https://yafengabc.github.io/TinyOS/)

[English](README.md) | **中文**

**TinyOS 是一款面向资源受限 MCU、以资源占用为第一设计目标的自研嵌入式操作系统。**
从调度器、任务控制块、内存分配到同步原语，全链路为低资源场景做权衡——
在可控代价下压低静态 RAM、Flash 与栈峰值。

内核用 **C 与汇编**写成，一套内核 + 一套用户态覆盖 **18 个构建目标**——
从 264 KiB RAM 的 Cortex-M0+ 到 QEMU 与 PC。程序跑在**用户态**
（x86 ring 3 / RISC-V U-mode / ARM Thread+PSP），每个进程有自己的**数据窗**、
每个线程有自己的**栈窗**，崩溃只带走自己。

它不是 Linux 克隆，是一套完整可读的系统：调度器、无 MMU 的内存保护、文件系统、
shell、驱动，以及用 Go 写的构建/测试工具链——小到可以通读。

> [!NOTE]
> 设计优先级是 **资源 > 性能 > 功能**。为省资源做的每一处让步都写在
> [`docs/DESIGN-TRADEOFFS.md`](docs/DESIGN-TRADEOFFS.md) 里，代价与触发条件一并列出。
> 需要硬实时或 POSIX 兼容请看 [FAQ 的选型一节](docs/FAQ.md#选型)。

## 核心优势

### 资源优先：每一条都有实测数字

| 能力 | 技术结果 | 代价（成对出现） |
|---|---|---|
| **TCB 静态化** | `threads[]`/`procs[]` 是 `.bss` 定长数组，窗口在静态位图上按 4 KiB 切块——**运行期零堆分配，无 TCB 碎片** | 容量是编译期上界，用满时 `exec` 明确失败 |
| **单一内核栈** | 每核一条，任务状态就是 `thread_t.saved`。省掉每任务内核栈（8 任务 × 4 KiB = 32 KiB，RP2040 的 12%） | 溢出是**全系统级**故障，不是单任务；所以哨兵在 tick 里查 |
| **流式加载直写窗口** | `exec` 读 28 B 信封 → 流式解压**直写 `win_base`**，全程不碰内核堆。C3 堆 56 → 15 KiB，任务区 240 → **320 KiB** | 镜像格式唯一（ELF32 PIE + LZ4TOS），无兼容分支 |
| **编译期彻底裁剪** | 未启用的模块**连同静态缓冲一起**消失：`TOS_DISPLAY` 省 608 B RAM + 1,220 B flash、`panel` 省 960 B + 1,544 B、ktask 池省 1,024 B | 裁剪是编译期的，临时打开要重新构建 |
| **内核 `-Os`/`-Oz` 按目标实测选** | M33 上 `-O2` 让 pipe 快 54% 但 text +39%；**RV32 上 `-O2` 零收益且 pipe 反而慢 15.8%** → 不采用 | M33 放弃 54% pipe 吞吐换 30% flash |

### 隔离：没有 MMU 也有真实边界

| 端口 | 机制 | 数据窗粒度 | 栈区 |
|---|---|---|---|
| ESP32-C3（RV32IMC） | **PMP TOR**，5 条 + 1 条 trap 向量 | 4 KiB | 16 KiB 初始 |
| RP2350 Hazard3 | **PMP NAPOT** | 4 KiB | 16 KiB 初始 |
| RP2350 Cortex-M33 | **PMSAv8 MPU** | 4 KiB | 16 KiB 初始 |
| RP2040 Cortex-M0+ | 软件栈哨兵（无 MPU） | 4 KiB | 16 KiB 初始 |
| x86 / QEMU virt / mps2 | 特权级，无分页 | 64 KiB | 无栈区（旧路径） |

没有页表、没有 TLB、没有地址转换开销。4 KiB 粒度意味着一个小工具的数据窗只有几 KiB
（镜像 + 声明的堆），栈按线程从用户区顶部的**栈区**取。
C3 任务区 **320 KiB**，其中 **300 KiB / 75 个 4 KiB grain** 给数据窗
（栈区 16 KiB + 4 KiB 空洞从顶部划走）。

> [!WARNING]
> **M0+ 与 x86 没有真正的内存隔离**——M0+ 只有栈哨兵，x86 只有特权级，
> 恶意程序能读写内核内存。TinyOS 的隔离防的是"程序写坏自己"，
> **不是"程序攻击内核"**。这是刻意的取舍，不要当安全边界依赖。

### 轻量 SMP：单核镜像不为它付一个字节

SMP 是独立目标（`*-smp`，`cpus = 2`）：每核 run queue、IPI 唤醒、
flash-park 握手（避免两核同时访问 XIP flash 死锁）、每核 SCB/MPU 状态。
`cpus[]` 按 `TOS_MAX_CPUS` 定长——单核板只分配 1 项。

`smpbench` 实测：RP2040 **2.04×**、RP2350 M33 **1.96×**、RP2350 Hazard3 **2.00×**。

> [!WARNING]
> 烧错单核镜像只会看到 `smp: 1 CPU(s)`，看起来像"双核没起来"。
> `*-smp` 是独立目标，不是单核镜像的开关。

### 可观测：资源与延迟都能量化

```sh
tos> free               # kernel / tasks / heap(used,peak) / unused
tos> cat /proc/stack    # 每核内核栈高水位 —— 定 kstack 的唯一依据
tos> cat /proc/lfs      # littlefs 统计 + bounce 计数（未对齐回退是否被走到）
tos> ps                 # wink 数据窗 / stk+sz 栈窗 / cpu 时间列 / %CPU
```

配合 `mbench` / `fsbench` / `piperace`（板端自计时，含 selfcheck）与
`scripts/esp-c3/bench.py`（宿主 5 次取中位）。
**每张发布镜像都带 `build-config.txt`**，写明 heap / max_procs / kstack / opt /
features **以及每个值来自哪一层**——"验收过"不能直接搬到另一个配置上。

### 无 SDK：一个板子是一个目录

18 个目标全部由同一个 `clang` + `ld.lld` 构建，**没有 pico-sdk、没有 ESP-IDF、
没有厂商构建系统**。boot2 stub、ROM 调用表、pad 寄存器、TinyUSB 要求的
pico-sdk 形状 facade 全部 vendored 在 `third_party/` 与 `board/` 下。

树里唯一的预编译二进制是 252 字节的 RP2040 boot2 和可选的 ESP32-C3 WiFi blob。

### 树内自带 C 编译器

`toscc`（`goc32/` 树）把一个 C 文件变成 `tos build` 会放进 littlefs 的
**完全相同的 LZ4TOS blob**——含窗口 hint、stack/heap ask 与 LZ4 块。
自带汇编器与链接器（`internal/as`、`internal/ld`），**无 libLLVM、无 cgo、
无外部工具链**。支持 RV32IMC / Thumb-1 / ARMv7-M / ARMv8-M。

clang 产出的代码更小，所以**发布镜像仍用 clang**；`toscc` 是十秒迭代循环。

## 实测资源占用

单位：字节。`.text`/`.rodata` 在 XIP flash，**不占 SRAM**。

| 目标 | CPU | 核 | `.text` | `.bss` | SRAM 合计 | 任务区 | 数据窗 grain 数 |
|---|---|---:|---:|---:|---:|---:|---:|
| `esp32c3-generic` | RV32IMC | 1 | 59,704 | 47,344 | **48,816** | **320 KiB** | 75 |
| `rpi-pico` | Cortex-M0+ | 1 | 128,272 | 49,408 | **51,464** | **192 KiB** | 43 |
| `rpi-pico2-smp` | Cortex-M33 | 2 | 97,196 | 116,752 | **118,500** | **384 KiB** | 91 |
| `atk-dnr2350am-rv32-smp` | Hazard3 | 2 | 106,424 | 93,664 | **98,544** | **400 KiB** | 95 |

> 数据窗 grain 数 = (任务区 − 栈区初始 16 KiB − 4 KiB 空洞) / 4 KiB。
> **任务区 ≠ 数据窗容量**；栈区按 16 KiB 步进增长时这个数会下降。

C3 板侧 `free`：`kernel 48816 / tasks 327680 / heap 15360 (peak 784) / unused 2144`；
`/proc/stack` **1.7 KiB of 8 KiB**。

完整分解、堆与内核栈的定尺寸方法、裁剪清单：[`docs/RESOURCE-BUDGET.md`](docs/RESOURCE-BUDGET.md)。

## 支持硬件

| 目标 | CPU | 板子 | RAM | Flash | 状态 |
|---|---|---|---|---|---|
| `rpi-pico`, `rpi-pico-smp` | 2× Cortex-M0+ | Raspberry Pi Pico | 264 KiB | 2 MiB | 真机 |
| `rpi-pico2`, `rpi-pico2-smp` | 2× Cortex-M33 | Raspberry Pi Pico 2 | 520 KiB | 8 MiB | 真机，**RP2350 门槛** |
| `rpi-pico2-rv32`, `-rv32-smp` | 2× Hazard3 | Pico 2，另一套 ISA | 520 KiB | 8 MiB | 真机，**RP2350 门槛** |
| `atk-dnr2350am`, `-smp` | 2× Cortex-M33 | ATK-DNRP2350AM | 520 KiB | 4 MiB | 参考板 |
| `atk-dnr2350am-rv32`, `-rv32-smp` | 2× Hazard3 | ATK，另一套 ISA | 520 KiB | 4 MiB | 参考板 |
| `esp32c3-generic` | RV32IMC | ESP32-C3 devkit | 400 KiB | 4 MiB | 真机 |
| `rv32`, `rv32smp`, `rv32nc` | RV32IMC(+A) | QEMU virt | 256 KiB heap | — | CI smoke + soak |
| `arm` | Cortex-M3 | QEMU mps2-an385 | — | — | CI smoke |
| `x86` | i386 | PC / QEMU | — | disk image | 仅本地（见 OPEN-ITEMS） |

`*smp` 目标跑两个核；同板的单核目标是判断"SMP 特有 bug"还是"普通 bug"的基线。

## 快速上手

**需求：Go 1.21+（`go.mod` 声明的版本；CI 用 `stable`）、`clang`、`ld.lld` 在 `PATH` 上——没有别的。** 没有 SDK 要装。

```sh
# 构建任意目标
go run ./cmd/tos build -target atk-dnr2350am        # -> build/tinyos-atk-dnr2350am.uf2
go run ./cmd/tos build -target esp32c3-generic      # -> .bin + -full.bin
go run ./cmd/tos build all                          # 全部 18 个目标

# RP2040 / RP2350：按住 BOOTSEL 插 USB，把 .uf2 拷进 U 盘
cp build/tinyos-atk-dnr2350am.uf2 /media/$USER/RP2350/

# ESP32-C3：一次写完（内核 + 文件系统同一个文件）
python scripts/esp-c3/flash.py --full -p /dev/ttyACM0

# QEMU：启动并驱动 shell
go run ./cmd/tostest smoke -target rv32
```

> [!WARNING]
> **`-target` 默认是 x86。** 不带 `-target` 只产 `tinyos.img`，不会重建
> `build/esp32c3.bin`。烧陈旧镜像会**静默假失败**（无 `[clk]` 行、TIMG 分频跑飞）。

起来的 shell 是 `sh`；试试 `ls`、`cat readme.txt`、`ps`、`free`、
`echo hi > /f`、`cat /f | wc`、`deep 3`、`prot stack`。

### 快速循环（不重刷镜像）

程序就是 littlefs 里的一个文件，一行改动不需要新的 300 KiB 文件系统镜像：

```sh
toscc user/foo.c -target rp2350 -o build/foo.tos   # C -> LZ4TOS blob
tosput COM14 build/foo.tos /bin/foo                # base64 + CRC32 走控制台
tos> foo
```

`tosput` 与板上 `xfer put` 说同一种行协议（raw 模式、stop-and-wait、
CRC32 over what reached flash），任何有控制台的板子都能用，
内核依赖只有 `ttyraw()`。协议与"为什么 stop-and-wait 是必须的"见
[`docs/FILE-TRANSFER.md`](docs/FILE-TRANSFER.md)。

### 桌面循环：tosstudio + csc / rvm / rcc

[tosstudio](https://github.com/yafengabc/tosstudio) 是同一循环的 Windows 编辑器：
连控制台、打开 littlefs 里的 `.c`，**F5** 跑板上 `csc`、**F6** 用 `rvm` 解释、
**F7** 用 `rcc` 编译原生程序并运行。**Save**/**Get** 走 `xfer put/get`，
文件双向流动都不用重刷。

rir 镜像已带 `csc`/`rvm`/`rcc` 与 `xfer`，不需要宿主编译器。

## 按你是谁

| 你是 | 从这里开始 |
|---|---|
| **使用者**（用板子、跑 shell、写程序） | [`docs/SHELL-GUIDE.md`](docs/SHELL-GUIDE.md) → [`docs/GUIDE.zh-CN.md`](docs/GUIDE.zh-CN.md) |
| **移植工程师**（放到新板子） | [`docs/PLATFORM-CONTRACT.md`](docs/PLATFORM-CONTRACT.md) → [`docs/PLATFORM-DESIGN.md`](docs/PLATFORM-DESIGN.md) |
| **内核贡献者**（改调度/内存/锁） | [`docs/CONCURRENCY.md`](docs/CONCURRENCY.md) → [`docs/PROC-THREAD-MODEL.md`](docs/PROC-THREAD-MODEL.md) |
| **方案选型**（要不要用） | [`docs/DESIGN-TRADEOFFS.md`](docs/DESIGN-TRADEOFFS.md) → [`docs/RESOURCE-BUDGET.md`](docs/RESOURCE-BUDGET.md) |

**完整索引**：[`docs/README.md`](docs/README.md)（按受众分层，含"过程记录"归档）。

## 测试

```sh
go run ./cmd/tostest smoke -target rv32            # QEMU：启动 + 命令脚本
python scripts/esp-c3/accept.py -p COM4            # ESP32-C3：42 项验收
python scripts/rp2350/accept33.py --image atk-dnr2350am-rv32-smp \
       --uf2 build/tinyos-atk-dnr2350am-rv32-smp.uf2
python scripts/soak.py --cycles 8                  # exec/heap/segment churn，free 不得漂移
```

硬件结果逐次记录在 [`docs/acceptance/`](docs/acceptance/)（357 张卡）：
ESP32-C3 **42/42**、RP2350 M33 16/16 SMP（`smpbench` 1.96×）、
RP2350 Hazard3 17/17 SMP（2.00×）、PIO 17/17、RP2040 SMP `smpbench` 2.04×、
1000 轮 `dd`+`rm`。ATK 四张镜像都通过 21,200 字节 `cat` 的逐字节 USB CDC 校验。

回归纪律见 [`AGENTS.md`](AGENTS.md) 与 [`docs/TESTING.md`](docs/TESTING.md)；
贡献流程见 [`docs/CONTRIBUTING.md`](docs/CONTRIBUTING.md)。

## 已知限制

> [!WARNING]
> **x86 不分页**：只有特权级隔离，没有每任务内存保护。
>
> **RP2040（M0+）无 MPU**：只有软件栈哨兵，防栈溢出，不防任意写。
>
> **flash 擦除期间中断屏蔽 ~20 ms**：115200 baud 下约丢 100 字节**串口粘贴输入**。
> 文件协议是 stop-and-wait（`rx` 先写后 ACK），所以**不丢文件数据**。
> 不要用"让出式擦除"去修——那会打破 `fs_lock` 的"持锁期间不阻塞"不变式。
>
> **C3 上 `deep 3`（6 KiB）与 `deep 6`（12 KiB）都会被杀**：默认栈 4 KiB，
> **没有隐式增长**——栈不会因为 fault 而变大。guard（栈区下沿的 4 KiB 空洞 /
> 软件哨兵）杀掉任务并打印 `declare TOS_STACK() for the depth you need`。
> 需要深递归就声明 `TOS_STACK()`（`stk` 验证的就是声明本身）。
>
> **RP2350 的 8 KiB 内核栈镜像 `accept33` 仍是 `NOT RUN`**：读数来自 16 KiB 镜像，
> 按 `AGENTS.md` 不算闭环。改 `kstack` 前必须先在目标板读 `/proc/stack`。
>
> **没有 MMU**："保护"指每进程一个数据窗 + 每线程一个栈窗，不是虚拟内存。
> 不能 `mmap`、不能 fork COW。
>
> **没有硬实时**：三级优先级 + 1 ms 时间片，优先级反转无继承机制。

完整清单：[`docs/DESIGN-TRADEOFFS.md`](docs/DESIGN-TRADEOFFS.md) §9（性能让步）、
[`docs/OPEN-ITEMS.md`](docs/OPEN-ITEMS.md)（未结项）。

## 仓库结构

```
kernel/     调度器、进程、tty/console、littlefs glue、devfs、procfs
arch/       x86 / rv32 / arm 三个移植（trap 入口、用户态、PMP/MPU）
board/      一板一目录：时钟、控制台、布局、flash
drivers/    uart, gpio, adc, pwm, spi, i2c, dma, pio, usb, wifi, display
user/       用户态：sh、80+ 程序、libc（msh 源码冻结；py 不在默认镜像）
cmd/        tos（构建/烧写/打包）与 tostest（QEMU harness）
internal/   构建系统、镜像打包器、文件系统镜像生成
goc32/      toscc：树内 C 编译器（无 libLLVM / 无 cgo）
docs/       设计、指南、open/history 日志、acceptance/ 卡片
```

## 许可证

TinyOS 采用 Apache License 2.0，见 [`LICENSE`](LICENSE) 与 [`NOTICE`](NOTICE)。
第三方组件及其完整许可证文本列在 [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)
与 `LICENSES/`。

## 相关项目

- [tosstudio](https://github.com/yafengabc/tosstudio) — Windows 编辑器，走同一套 `xfer` 协议
- [goc32](https://github.com/yafengabc/goc32) — `toscc` 的独立仓库（树内 `goc32/` 是同一份）
- [RV32EMU](https://github.com/yafengabc/RV32EMU) 与
  [RV32EMU-C](https://github.com/yafengabc/RV32EMU-C) — ESP32-C3 模拟器（Go / C），都能引导 TinyOS 镜像
