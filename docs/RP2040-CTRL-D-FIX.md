# RP2040 Ctrl-D 进 BOOTSEL：修复手记（2026-11-29）

## 0. 一句话

BOOTSEL 的 Ctrl-D 处理只接在 **UART0** 上，板载 **USB CDC** 收到的 `0x04` 被当普通
字节吞掉，永远到不了 `reset_usb_boot()`。补上 CDC 路径后，`rpi-pico` 和
`rpi-pico-smp` 两个镜像都在 **0.5 s** 内出 `RPI-RP2`，accept 各 30/30。

修复提交 `267790d`，验收卡
[`acceptance/2026-11-29-rp2040-ctrl-d-cdc-fix-267790d.md`](acceptance/2026-11-29-rp2040-ctrl-d-cdc-fix-267790d.md)。

## 1. 症状

在 USB CDC 控制台（`2e8a:000a`，Windows 上是 COM29）上按 Ctrl-D：

- 串口断开；
- 等 10 s 以上也不出现 `RPI-RP2` 盘；
- 板子看起来"僵住"。

2026-11-25 的实现文档说这条路是通的（0.81 s 出盘），所以一直按"回归"在查。

## 2. 为什么前几轮一直没定位到

三个误导叠在一起：

1. **11-25 的 PASS 是走 UART0 测的。** 当时 `UART0` 接了一个 USB-UART（COM20），
   Ctrl-D 从那里发，`bootsel_poll_uart()` 能收到。日常使用的是板载 CDC，两条输入
   路径不是一回事，但验收记录没有区分。
2. **SWD 强制进 ROM 的现场被当成了 Ctrl-D 的现场。** 用调试器 halt 之后 resume，
   或手工设 PC/SP 跳进 ROM 的 `_usb_boot`，会看到 `PC=0x000020f0`、
   `SP=0x50100898`。这个组合确实存在，但它不是 Ctrl-D 走出来的。
3. **排查方向被"时钟/watchdog/跨核竞争"带偏。** 因为 ROM 的 USB boot 确实依赖
   watchdog tick 和时钟，前几轮反复改 poller、SOF 中断、SysTick 强制触发，全部
   FAIL——现在看，那些改动都没有触及真正的问题。

## 3. 这次是怎么找到的

### 3.1 先让 SWD 真正可用

旧探头（CMSIS-DAP FW 1.0）缺 `DAP_SWD_Sequence (0x1d)`，OpenOCD 0.12 和 pyocd
都直接拒绝 RP2040（multi-drop 选核必须要它）。换到 FW 2.0 的探头后，
`openocd -f interface/cmsis-dap.cfg -f target/rp2040.cfg` 能识别
`rp2040.core0/core1`，halt、读寄存器、烧 flash 全通。

### 3.2 halt 抓现场

Ctrl-D 之后 halt，读到：

```
PC  = 0x000020f0      ; ROM 内部（ROM 是 0x0–0x3FFF）
LR  = 0x000002b3
SP  = 0x50100898      ; USB DPRAM（0x50100000）
```

反汇编 ROM 的 `0x20e8`：它把栈设到 DPRAM（`msr MSP, 0x501008b0`），然后循环轮询
DPRAM 里的标志字节。`0x2a8` 处正是 `_usb_boot` 的入口形状。

### 3.3 查 ROM 源码，而不是靠猜

拉 `pico-bootrom-rp2040/bootrom/bootrom_main.c`，两个关键事实：

```c
// main(): 只看 BOOTSEL 按钮(CSn)，不看 scratch
if (sum >= 5) _flash_boot();   // 没按 → 启动 flash
_usb_boot(0, 0);               // 按下 → USB boot

// reset_usb_boot(): 写 scratch，然后 watchdog_reboot 到 wrapper
watchdog_hw->scratch[0] = mask;
watchdog_hw->scratch[1] = disable;
watchdog_reboot((uintptr_t)_usb_boot_reboot_wrapper, SRAM_END, 10);
```

也就是说：**普通复位进不了 BOOTSEL**（`main()` 只看按钮）；只有
`reset_usb_boot()` 触发的 watchdog 复位会把 PC 交给 `_usb_boot`。

### 3.4 用反证定位：SCRATCH 全 0

`watchdog_reboot()` 会写：

```c
watchdog_hw->scratch[4] = 0xb007c0d3;      // magic
watchdog_hw->scratch[5] = pc ^ -0xb007c0d3;
watchdog_hw->scratch[6] = sp;
watchdog_hw->scratch[7] = pc;
```

实测复位后 `SCRATCH[0..7]` **全 0**。说明 `reset_usb_boot()` **从来没有被调用**，
`PC=0x20f0` 是我自己 halt/resume 弄进去的，不是 Ctrl-D 的路径。

### 3.5 回到调用者

`plat_console_getchar()`：

```c
c = uart0_getchar();       // UART0 → bootsel_poll_uart() → 处理 0x04
if (c >= 0) return c;
return usb_cdc_getchar();  // CDC → 直接返回，0x04 被当普通字节
```

`bootsel_poll_uart()` 只读 `uart0_hw_getchar()`。**CDC 的字节根本不经过它。**
根因在这里，一行代码就能看出来——但被前面那些"看着很像"的现场掩盖了很久。

## 4. 修复

`board/rpi-pico/platform.c`，三处：

1. `plat_console_getchar()`：CDC 收到 `0x04` 时置 `g_bootsel_req`，返回 -1，
   不把这个字节交给 shell。ROM 调用**不在这个上下文做**——这里可能是 SVCall，
   只有 tick 允许先停掉自己的 SysTick。
2. `bootsel_poll_uart()`：每次调用先检查 `g_bootsel_req`，有请求就调
   `bootsel_enter_rom()`。这样 tick 和 panic 轮询两条路都能兜住 CDC 的请求。
3. `ROSC_CTRL`：`0x00fab000` → `0x00fabaa0`。原值把 `FREQ_RANGE`（bits 11:0）
   清成 0，`ROSC_STATUS.STABLE` 起不来；复位明确不复位 ROSC，bootrom 的时钟就是它。

## 5. 验证

| 镜像 | 启动 | accept | Ctrl-D（刷写后） | Ctrl-D（accept 后） |
|---|---|---|---|---|
| `rpi-pico` | `tos>` | 30/30 | 0.5 s 出盘 | 0.5 s 出盘 |
| `rpi-pico-smp` | `[cpu1] took pid 2` | 30/30 | 0.5 s 出盘 | 0.5 s 出盘 |

配套：T1 `build all` 18/18；T2 QEMU smoke rv32/rv32smp/arm 全 `SMOKE TEST OK`；
T0 有 1 个 pre-existing 失败（`TestPinnedToolchainSources`，stash 后在基线同样失败）。

## 6. 顺手踩到的两个坑

### 6.1 `objcopy -O binary` 会丢掉 boot2

用 SWD 直接烧 flash 时，`objcopy -O binary build/kernel-rpi-pico.elf` 产出的镜像
**不含 `.boot2` 段**（ELF 里只有 LOAD 段，没有对应 section）。烧到 `0x10000000`
等于把主固件放到了 boot2 的位置，ROM 校验失败后进 USB boot，看起来像"固件起不来"。

正确做法：从 UF2 提取完整镜像（`0x10000000` 起，含 boot2）再写：

```python
# 每个 UF2 块：targetAddr 在 offset 12，payloadSize 在 offset 16，数据从 32 开始
```

`0x10000000` 应该是 boot2 的向量表（`00b5324b...`），`0x10000100` 才是主固件
（`b0b40020...`）。两者一对比就能确认。

### 6.2 `ROSC_CTRL` 写值不要整字覆盖

`0x00fab000` 看着像"使能 ROSC"，但它同时把 `FREQ_RANGE` 清零。RP2040 的正确复位值
是 `0x00fabaa0`。这个值不会导致立即崩溃（晶振可能已经稳定），但 `STATUS.STABLE`
会一直是 0，任何等它的代码都会卡住。

## 7. 教训

1. **验收要覆盖实际使用的控制台。** UART0 和 USB CDC 是两条输入路径，一条通不代表
   另一条通。验收卡的 `board/port` 字段应该写明是哪个口。
2. **SWD 手工跳进去的现场不等于产品路径。** 只有 `SCRATCH[4]==0xb007c0d3` 这种
   由 ROM 自己写下的痕迹，才能证明 `reset_usb_boot()` 真的执行过。
3. **反证比正证快。** "scratch 全 0" 一个读数就否定了"ROM 卡在 USB 循环"的整条假设，
   比继续猜时钟配置有效得多。
4. **读上游源码，别读自己的注释。** 这次的关键（`main()` 只看按钮、
   `reset_usb_boot()` 走 wrapper）都在 pico-bootrom 的源码里，几分钟就能确认。
