# 待办（只列**现在**还开着的）

这里只放还没做完的事。已关闭的条目——包括**结论和关掉它的那次实测**——都在
[`HISTORY.md`](HISTORY.md) 里，编号沿用原样（代码注释里写的"OPEN-ITEMS §23.3"之类的
引用，去 HISTORY 里找）。

> 原 §1（RP2040 4 KiB 窗口 + 软件栈守卫）已于 2026-11-17 验收关闭，结论和原始
> 回显在 `HISTORY.md` §43。

## 1b. Pico 2 上的 TinyOS 启动失败（已关闭 2026-11-18）

同一块 RP2350 上换成 **Pico 2** 后，GitHub v0.3.0 发布版和本轮 `atk-dnr2350am-smp` 都在
启动早期 HardFault（`PC=0xeffffffe`），USB CDC 不枚举；官方 MicroPython Pico 2 UF2
则能正常枚举。ATK-DNRP2350AM 上同一轮镜像通过 USB、1000 轮 `dd/rm` 和屏幕命令，
所以这不是 USB 线材/供电问题，也不能用这次 review 的 SMP/锁补丁解释。

**结论（2026-11-18）**：根因是三处叠加，都已修（`cff442f`）：

1. `pll_sys_init()` 在 **flash 里**切 `clk_sys`，切换瞬间的取指要重新对齐 flash 时序；
   W25Q32 有余量、W25Q64 没有。现在切换在 `.data.ramfunc` 里完成。
2. 板级开关 `xip_setup = boot2-w25q080` 在 ROM 已经把这颗 flash 配成 EBh 四线之后
   又写一遍 SRAM 状态寄存器并重设 `M0_TIMING`，把 XIP 弄坏。实测 ROM 的时序在
   150 MHz 下**本来就能用**（切换前后 4 KiB flash 校验和一致），所以内核现在完全不碰 QMI。
   这条开关连同 `boot2_w25q080.S`、`TOS_RP2350_BOOT2`、`boardconf` 的 `xip_setup`
   键已全部删除（2026-11-19）：没有任何板子用它，留着只会让人以为 Pico 2 需要它。
3. 首行串口输出用固定 12 MHz 猜分频（而 `clk_peri` 此时可能已是 150 MHz），
   于是上面两处故障都表现为“零字节”，把排障方向带偏。现在先测 `clk_sys` 再算分频。

现状：`rpi-pico2` 能启动到 shell，心跳级 6/6（`scripts/rp2350/heartbeat.py -p COM19
--target rpi-pico2`），`flash.py --smoke` 7/7。细节见 `docs/PICO2-VS-ATK-BOOT.md`、
`docs/acceptance/2026-11-18-pico2-boot-rp2350-cff442f.md`、`TESTING.md` §5.4。

后续：Pico 2 的四张镜像（ARM / RV32 × 单核 / 双核）已全部通过 T3，见
`docs/acceptance/2026-11-23-pico2-matrix-f91db82.md` 与
`2026-11-24-pico2-matrix-05a0e18.md`；RV32 SMP 的 30 分钟 T4 于 2026-11-27 补跑
（1800/1800 轮），见 `2026-11-27-t4-rv32smp-30min-3f07c44.md`。

仍开着：**GP25 上的 1 Hz 心跳不亮**。心跳走的是 `platform.c` 里写死的
`RP_LED_GPIO`=3（ATK 的 LED、低电平有效），和 `/dev/led0` 的设备表是两条路；
板级设备表只影响后者（issue #27）。

## 2. PIO 的"眼睛两项"（已关闭 2026-11-17）

汇编和回环都是自动判定、已通过；RP2040 和 RP2350 的板载 LED 都已看过：

- `blink` / `blink3`：RP2350 GP3、RP2040 GP25 均约 2 Hz 闪烁（RP2040 见 HISTORY
  §43，2026-11-17）；
- `ws2812`：GP4 接灯带，`pio tx 0 0 0xff0000` 后首像素亮红。Pico 上没有这个
  硬件，手头也没有灯带；视觉项 **NOT RUN**，字表/装入已由 `pio_accept.py`
  判定通过，按用户决定不再作为阻塞项。

注意 RP2350 那次"LED 没闪"是**引脚假设**问题（pad 在 2 Hz 翻转，见 HISTORY
§32.2），不是 PIO 的 bug；换板子先确认用户 LED 到底在哪个 GPIO。

另记一个验收脚本陷阱：PIO 的 32 字指令存储由同一 block 的四个 SM 共享。
RP2040 只有两个 block，早期脚本把 `blink`（PIO1 SM1）和 `ws2812`（PIO1 SM3）
都装在 origin 0，后者覆盖了前者前 4 字；`pio start` 会停在旧 PC，看起来像
PIO 驱动坏了。脚本已把 RP2040 的 ws2812 改到 PIO0 SM3，详见 HISTORY §43。

## 2b. A-0（SMP exec 并发）真机冒烟（RP2040 / RP2350 RV32 / RP2350 ARM 已验）

`kernel/elf.c` 的窗口边界和 `kernel/syscall.c::do_exec` 的 `path` 缓冲已改为 per-call
（HISTORY §44），QEMU `rv32smp` 上通过。

- **rpi-pico-smp**（2026-11-17，`7453bd6`）：10 轮双后台 `piperace 1 8 &`，
  **20/20 `piperace: ok`**；10 轮 `dd`+`rm` bad=0；无 `exec failed`/panic。
- **atk-dnr2350am-rv32-smp**（2026-11-17，`7453bd6`，ATK-DNRP2350AM Hazard3）：10 轮并发
  exec **20/20 ok**；10 轮 `dd`+`rm` bad=0；heartbeat UART/USB 6/6；
  `smpbench` 2.00x。
- **atk-dnr2350am-smp**（2026-11-17，`7453bd6`，ATK-DNRP2350AM Cortex-M33）：UART0 上
  10 轮并发 exec **20/20 ok**、10 轮 `dd`+`rm` bad=0、heartbeat 6/6；
  `smpbench` 2.06x。USB CDC 长输出（`ls`/`crash`）会截断，本轮以 UART0 为准。（2026-11-23 已修，`ea2d89d`，待 Pico 2 复验，见本文件第 5b 节第 5 条）

## 2c. RP2040 板级验收待跑（2026-11-23）

RP2040（`rpi-pico` / `rpi-pico-smp`）从 2026-11-23 起重新是 T3 必跑项
（`docs/TESTING.md` §5.3、`AGENTS.md` 的硬件验收策略）。入口是一条命令：

```sh
python scripts/rp2040/accept.py --uf2 build/tinyos-rpi-pico.uf2
```

**2026-11-25 已补跑**（`5260d28`，Pico `E0C912952D54`，COM19 UART / COM29 CDC）：
`rpi-pico` **UART0 30/30 + CDC 30/30**（长输出经 USB 完整，#46 判据在 RP2040 单核成立）；
`rpi-pico-smp` **UART0 30/30**，CDC **29/30**（仅 `fault isolation` FAIL：crash 后 10 s 内
没读到结尾提示符；同板 UART0 上 3 轮 crash 均正常打印 HardFault、回提示符、uptime 连续
不复位，见 §5d(b)）。人工步骤只有按键进 BOOTSEL；长输出必须走板载 CDC，UART0 不算
USB 证据。证据与镜像 sha：`docs/acceptance/2026-11-25-rp2040-open-items-5260d28.md`。
原 2026-11-23 的 `NOT RUN` 见 `docs/acceptance/2026-11-23-rp2040-back-in-matrix-1cc53c4.md`。

**2026-12-02 新板复验**（issue #98，Pico `E6609CB2D34AB733`，与本条上面那块不是同一块）：
`rpi-pico-smp` CDC **30/30**、UART0 **30/30**；`rpi-pico` 单核 CDC **30/30**、UART0
**30/30**（`fault isolation` PASS）；
三组 300 轮 `piperace 4 32` soak 全过。`4c5bc5d`/`6ccb223`/`cd3186e`/`3e37e08` 四处在
RP2040 上补上了证据，M0+ 的四字展开也一并按 A/B 判定开门（§36）。
证据：`docs/acceptance/2026-12-02-rp2040-new-board-issue98-ef874d0.md`。

**踩坑记录（已定案 2026-12-02）：CH343 走外部 hub 时，打开该串口会让 Ctrl-D 进 BOOTSEL 失败**
（issue #98）。现象：Ctrl-D 之后 CDC 消失、`RPI-RP2` 不出现、UART0 也静默，Windows 留下
`VID_0000&PID_0002`（描述符请求失败）的设备，`pnputil` 各种复位都救不回来，必须断电重上电。
板子没有死：UART0 上仍能打出 `[bootsel] ROM reset_usb_boot()`，说明请求已交给 ROM，失败在
ROM 的重新枚举阶段。

**两次错误归因的过程**：最初归因"CH343 插着就会挂"，把 `267790d`..HEAD 之间 8 个提交逐个
刷板后全部 0.4 s 成功，推翻；再归因"这次上电以来 COM19 被打开过"，靠"没碰 COM19 就成功、
碰过就挂"的二分支撑——但这个二分两侧恰好同时换了 USB 拓扑，漏掉了真正的变量。

**真正的变量是 CH343 挂在哪**。同一块板、同一份固件、同一套交互（打开 COM19 → `echo hi`
确认收到回显 → CDC 发 `0x04`）：

| CH343 位置 | 只开端口 | 真实交互后 Ctrl-D |
|---|---|---|
| 外部 hub（`LOCATION=1-12.2`） | 挂 | 挂 |
| 主板直连（`LOCATION=1-11`） | 成功 | 成功 ×4（1.9–2.0 s） |

同时排除：TX 线（拔掉/插着都试）、DTR/RTS（那根线没接）、时序（上电后等 5 s 再发同样成功）、
是否真发字节（open-only 也复现挂）。

机理：RP2040 是全速设备，走 hub 必须过 TT；打开 CH343 后 hub 上有活跃流量，ROM 经 watchdog
复位重新枚举时 SETUP 被 TT 排队或丢弃，于是停在"有 D+ 上拉、读不出描述符"。断电恢复是因为
hub 的 TT 状态被清空。Windows 系统日志里没有任何 USB 错误，说明不是过流/端口重置这类有记录的
事件。

**结论：不是固件缺陷，是 USB 拓扑问题。** 刷机/进 BOOTSEL 时把 CH343 插主板口，不要经过 hub；
必须走 hub 时，别在同一 hub 上同时打开该串口。证据见
`docs/acceptance/2026-12-02-rp2040-new-board-issue98-ef874d0.md` §5。**本项关闭。**

**Ctrl-D 进 BOOTSEL（2026-11-25，板测 PASS）**：以前一直不通，根因是 ROM 的
`reset_usb_boot()` 走 `watchdog_reboot(wrapper, SRAM_END, 10)`，而本板故意停了
watchdog tick（RP2350 用 REBOOT2，所以那边一直好用）。现在 `clocks_init()` 启动
1 MHz tick，Ctrl-D 只保留一条 ROM 路径：`bootsel_poll_uart()` 里调用（本内核的 idle 在
SVCall 里，IPSR=0x0b，没有可达的 thread mode——远程版本的 `IPSR==0` 条件因此永远
不成立，实测 Ctrl-D 无反应），先停 SysTick，再 `reset_usb_boot(0,0)`；scratch 魔法、
SOF 强制触发和复位后二次调 ROM 都已删除。实测：UART0 发 `0x04` →
`[bootsel] ROM reset_usb_boot()` → 0.81 s 出现 `RPI-RP2`，从该卷刷回同一镜像成功。
操作与失败采集见 [`RP2040-BOOTSEL.md`](RP2040-BOOTSEL.md)，证据见
`docs/acceptance/2026-11-25-rp2040-ctrl-d-bootsel.md`。 panic 之后的 Ctrl-D 同样可用：请求在 `bootsel_poll_uart()` 里直接
交给 ROM，而 panic 自旋正是反复调用它（不再依赖已停的 tick）。

**2026-11-29 复测：当前板 Ctrl-D 再次失效，但不是 0.5.0 代码回归。** HEAD
（`28c7eeb`）的 UP/SMP 镜像，以及把 11-25 当时板测通过的 `6b02e41` 重新构建出的
SMP 镜像，在同一块板上都是打印 `[bootsel] ROM reset_usb_boot()` 后卡死、无
`RPI-RP2`、shell 不再应答。诊断镜像显示调用 ROM 前 core 0 的 1 MHz watchdog tick
在跑、ROSC 已使能、ROM 函数指针有效；core1 探针没有输出。跨核 watchdog 竞争的
修复假设被证伪并已撤销，没有源码改动保留。根因未定位，此项保持 OPEN；细节见
`docs/acceptance/2026-11-29-rp2040-ctrl-d-regression-check-28c7eeb.md`。

**2026-11-29 追加修复尝试：全部 FAIL，未留源码改动。** 在 `8c0a768` 上试了
① main + USB SOF 中断强制 watchdog（进 ROM 前保留 CDC、开 `DEV_SOF`，USB IRQ 见
`scratch[4]==0xb007c0d3` 后写 `WATCHDOG_CTRL.TRIGGER`）；② main + SysTick 强制
watchdog（`usbpump` 线程进 ROM，tick 不碰 USB，只在看到同一个魔数时触发）；③
远端 `backup/main-local-2026-11-27` `07a3059` 整包镜像。①②都能打印
`[bootsel] ROM reset_usb_boot()` 但不出盘；③打印 `Ctrl-D disabled`、连 ROM 都没进。
三种方案连同更早的旧镜像对照在同一块板上全部失败，已撤销 speculative 源码改动。
随后用官方 MicroPython v1.29.0 在同一块板上执行 `machine.bootloader()` **成功出盘**，
推翻了“板级/ROM 硬件问题”的推测；根因在 TinyOS 软件，尤其要注意 TinyOS 的 1 kHz
SysTick 每毫秒清 watchdog，而 MicroPython RP2 端口是 tickless。此项继续 OPEN。详见
`docs/acceptance/2026-11-29-rp2040-bootsel-fix-attempts-28c7eeb.md`。

**2026-11-29 定位并修复（`267790d`）：根因是 USB CDC 路径根本不处理 Ctrl-D。**
`plat_console_getchar()` 在 UART0 无字符时直接 `return usb_cdc_getchar()`，CDC 收到的
`0x04` 原样交给 shell，从来没进 `bootsel_enter_rom()`——2026-11-25 的 PASS 是走 UART0
测的，日常使用的板载 CDC 一直没接上这条路径。SWD 现场也印证：`SCRATCH[0..7]` 全 0
（ROM 的 `watchdog_reboot()` 本应写 `scratch[4]=0xb007c0d3`），说明 `reset_usb_boot()`
从未被调用；此前"卡在 ROM `0x20f0`"是 SWD 手工跳进 `_usb_boot` 的假象，不是 Ctrl-D
的实际路径。修复：CDC 收到 `0x04` 时置 `g_bootsel_req`，tick 的
`bootsel_poll_uart()` 每次先检查该请求并调用 ROM；同时把 `ROSC_CTRL` 写值从
`0x00fab000` 改为 `0x00fabaa0`（原值清零 `FREQ_RANGE`，`STATUS.STABLE` 起不来）。
实测 Ctrl-D over CDC → 0.5 s 出现 `RPI-RP2`，accept 30/30 通过。证据见
`docs/acceptance/2026-11-29-rp2040-ctrl-d-cdc-fix-267790d.md`。本项转为 **FIXED**
（UP 与 SMP 镜像均已上板验证：accept 30/30 ×2，Ctrl-D 均 0.5 s 出盘；SMP 启动带
`[cpu1] took pid 2`）。

## 5b. USB：还有三件事

0. **RV32 端口不能删 `usb_cdc_wait()`**（2026-11-19 已回退）。Hazard3 端口没有 USB
   中断，`usb_cdc_poll()` 就是控制器唯一的事件泵；删掉等待后 ATK Hazard3 首次启动
   在 `tos>` 之后立刻 trap（`mcause=0x3` breakpoint、`mepc=0x10013d0a`，该地址处是
   `li a0,0; ebreak`，即 panic 路径）。恢复后启动很快、CDC 立刻枚举。ARM 两个端口
   没有这个问题。**待查**：那个 `ebreak` 具体是哪个断言（当前发布 ELF 已 strip，
   需要一次带符号的构建）。

0b. **RP2040 reset → `tos>` 的 10 s 已解决**（`998efe5`）：共享 shim 用 RP2350 的
   bit 28 命名 USBCTRL，RP2040 是 bit 24，`unreset_block_wait()` 白跑 100 万次
   （实测 6.0 s）。改成按 `TOS_ARM_M0P` 选位后实测 **1.75 s**，且 CDC 瞬间枚举。
   注意这块板的 `TIMERAWL` 约 23 kHz，临时计时点不要当 µs 读。

0c. **RP2040 有界 pump 四项真机数据已补齐，#31 于 2026-11-20 关闭**：
   `rpi-pico-smp` 人工 BOOTSEL 刷机，PC 口 16 次（8 次精确打点 0.52–0.58 s）、
   hub 5 次（0.36–0.47 s）、充电头无主机 5 次（0.35–0.45 s），0 trap；
   `flash.py --smoke` 7/7，GP25 目视 6/6。这一组数据是在加第 2 条的唯一序列号
   （早期 4Bh flash 命令）**之前**测的；序列号后来已实现并双板实测（见第 2 条）。
   卡片：`docs/acceptance/2026-11-20-rp2040-boot-pump-31.md`。

1. **`usb_delay_ms()` 标定偏慢**：注释按每次迭代约 3 周期算，实测约 9 周期，
   所以“200 ms”实际约 614 ms（RP2040，`998efe5` 之后 `usb init` 里剩的那 0.7 s
   基本就是它）。要么按实测重算，要么只在 `SIE_STATUS.CONNECTED` 为真时才做
   D+ 掉电重连（冷启动不需要），见本条第 3 点。
2. **USB 序列号（2026-11-20 三项都已完成）**：RP2350 两个端口从
   `SYS_INFO_CHIP_INFO` 取芯片 ID（ATK 实测 `DB8EA31104F9F060`，M33/Hazard3 一致）；
   RP2040 改为从 flash 发 4Bh 读 W25Q16JV 的 64 位 UID——`plat_flash_unique_id()`
   弱钩子 + RAM 里的 SSI 命令，板上 CDC 序列号从 `0001` 变成
   `E6609CB2D34AB733`，重启后不变。注意这块 flash 的 4Bh 应答**没有 08h 长度字节**，
   UID 直接在 `rx[5..12]`（与 pico-sdk 一致）。**双板不撞号已实测**：第二块
   RP2040（16 MiB flash、只有 CDC）同插得 `464A383332112312`，与第一块的
   `E6609CB2D34AB733` 不同，重启后均不变。读不到时回退 16 个 0。卡片：
   `docs/acceptance/2026-11-20-rp2040-unique-usb-serial.md`。
3. **主机侧枚举延迟**：固件侧 `usb init done` 已降到 158 ms（RP2040 实测），但
   Windows 把 CDC 配置起来仍要几秒——`usb_cdc_init()` 里 200 ms 的 D+ 掉电重连是
   给"刷完 UF2 后 ROM 的 MSC 节点"准备的，冷启动时并不需要。目标是只在需要时做，
   省掉每次冷启动的 205 ms（`usb_delay_ms(200)` + 5）。

   2026-11-20 读代码后的现状（**还没改**，因为判据要冷/暖对比，冷启动要人工拔电）：
   - `usb_clock_init()` 是**清** `RESETS` 的 bit（RP2040 bit24 / RP2350 bit28），
     不是打脉冲；真正把控制器状态清掉的是 `tud_init()` → `dcd_init()`。
   - 所以"进 BOOTSEL 没进过"这件事，唯一可能读到的证据是**进 `usb_clock_init()`
     之前**的 `RESETS.RESET` 这一位（USBCTRL 是否已被 ROM 放开）以及放开之后、
     `tud_init()` 之前的 `SIE_STATUS` 快照。两者都还是假设，得靠 A/B 数据说话。
   - 测法已落地：新增 `/proc/usbboot`（`g_usb_boot[8]`，三个 CDC 驱动在
     `usb_cdc_init()` 里填），输出进 `usb_clock_init()` 之前的 `RESETS.RESET`、
     `tud_init()` 之前的 `SIE_STATUS`/`SIE_CTRL`、焊盘写完之后与 D+ 重连之后的
     `SIE_STATUS`、以及掉电期间的总线状态。
   - **2026-11-20 已有两组数据（Pico 2 RV32 SMP）**：
     ① **BOOTSEL 刷机后首启**：`resets_at_entry=087db93f usbctrl_released=1`、
        `sie pre-tud_init=00000005`（VBUS + 全速）、`sie while down=00080001`；
     ② **ROM `reboot`（暖重启）**：**逐字节相同**。
     也就是说"USBCTRL 是否已被 ROM 放开"这一位**分不开**这两种情况——ROM 的普通
     启动路径同样把 USB 留在活的状态（它要靠 USB 判定进不进 BOOTSEL）。
   - 因此 A3 的前提被削弱：真正需要 200 ms 掉电重连的恰恰是这两种情况，而候选判据
     对它们没有区分度。**结论倾向"不做"**：这 200 ms 换不来正确性，只是每次启动
     省 200 ms；而判据若错，代价是 CDC 不枚举（本机 UART0 TX 又是坏的）。
     还剩③冷启动一组数据没取（要人工拔电，见第 5 条与 A4）；若冷启动也读
     `usbctrl_released=1`，这条优化直接关掉、不再讨论（这组数据单独跟踪 [#71](https://github.com/yafengabc/TinyOS/issues/71)）。
   - **2026-12-02 补齐③（结论：不做，本条关闭）**：Pico 2 M33 SMP（`fb3023c`）三次
     人工拔电冷启动，全部是 `resets_at_entry=097db93f usbctrl_released=1`、
     `sie pre-tud_init=00000005`、`dplus drop ran (200 ms)`，与①②逐字节相同
     （只差 `resets_at_entry` 的 bit 24）。判据对"刷机首启 / 暖重启 / 冷启动"三种场景
     一致地没有区分度，拿它做条件不可能正确。**`usb_delay_ms(200)` + 5 保留原样，
     不做这条优化；#71 关闭，不产生实现 issue。** 代价只是每次启动多 205 ms。
     卡片：`docs/acceptance/2026-12-02-pico2-usbboot-coldboot-fb3023c.md`。
   - 风险：改错的后果是 CDC 不枚举，而本机 UART0 的 TX 现在又是坏的（第 5 条），
     等于板子要人工按 BOOTSEL 才能救。**动手前先修好 UART0**，或者确认
     `bootsel_poke` 那条 CDC Ctrl-D 通路在"枚举成功但 shell 不答"时仍然有效
     （2026-11-20 实测有效）。

4. **Hazard3 不能照搬 ARM 的有界 pump —— 重开并保留等待（2026-11-20）**：
   **结论先读**：曾按 Pico 2 的 28 次冷启动删掉等待并关 #29；ATK-DNRP2350AM
   接台后第一次无等待启动就复现 `mcause=0x3 mepc=0x10016362`
   （`usbd_control_xfer_cb` 的 `TU_ASSERT(0 == xferred_bytes)`），
   等待已恢复、#29 已重开并以「跨板差异无法定位」结案。
   卡片：`docs/acceptance/2026-11-20-rv32-atk-trap-reproduced.md`。
   下面保留 11-19 至 11-20 的取证过程作为历史。
   原问题：把 RV32 的
   `usb_cdc_wait()` 换成 ARM 的 `USB_BOOT_PUMP`（40 000 次 `usb_cdc_poll()`）后，
   刷入即**启动挂死**——CDC 不枚举、UART 也是 0 字节，只能按 BOOTSEL 刷回。RV32 的
   `usb_cdc_poll()` 比 ARM 重得多（自己搬 tx ring + `usb_tx_drain()` + `plat_spin_*`），
   ARM 上“~250 ms”的数字不适用于它。

   **2026-11-20 已量**：`/proc/usbpoll`（新口，端口钩子 `plat_usb_poll_ns()`，
   其他端口弱符号返回 0）用 mtime 在固定时间片里测稳态单次 poll：
   `2666 / 2666 / 2659 ns`，即 **2660 ns/poll，250 ms ≈ 94 000 次**。
   注意这条数据**否掉了原来的解释**：40 000 次 × 2.66 µs = 106 ms，远达不到挂死的
   量级，所以那次挂死不是“预算太大”，更可能是 RV32 现有循环里那个 **40 周期间隔**
   被去掉导致的（ARM 的 pump 是紧循环）。

   **2026-11-20 补上预 tick 那一档（上面那条只是稳态，不是同一 regime）**：新增
   `plat_boot_us()`（读 TIMER0 `TIMERAWL`，1 MHz；**不能用 `plat_now_ns()`**——RV32
   mtime 由 `plat_timer_init()` 在 `plat_early_init()` 之后才清零重开，boot console
   阶段读到常数，第一版探针因此报出「72 588 次 / 0 ms」），`usb_cdc_wait()` 自计时，
   `/proc/usbpoll` 第二行 `bootpump:`，启动行 `[C] usbwait`。Pico 2 RV32 SMP：
   - 有主机：72 183 / 1 730 780 次、346 822 µs、**4 804 ns/poll**、mounted；
     暖重启 71 869 次 / 345 340 µs / 4 805 ns/poll，稳定。
   - 跑满界（临时 `usb_cdc_replug(0)` 强制无主机，实验代码已撤）：**1 730 780 /
     1 730 780 次、8 295 302 µs、4 792 ns/poll、bound reached**。
   结论：① 40 000 次按这里单价是 **192 ms**，“预算太大”彻底否掉；② 现有等待其实
   是 **8.3 s**，注释写的“约 1.5 s”错了 5.5 倍（3/260 这个系数假设 0.87 µs/次）；
   ③ 预 tick 比稳态慢 1.8×（4.8 vs 2.7 µs）。11-19 那次挂死**仍未解释**，不得以
   “预算太大”结案。卡片：`docs/acceptance/2026-11-20-pre-tick-usb-pump-cost.md`。

   **2026-11-20 复现尝试（#29 仍不关）**：带符号镜像（`TOS_KEEP_SYMS=1`）、UART0
   刷机前开抓、CDC 节点 + shell 应答双通道看（新工具
   `scripts/rp2350/pump_repro.py`）。① 40 000 次紧泵：`[C] polls=40000/40000,
   us=108677`，CDC/shell 正常，20/20 重启（0.28–0.29 s）；② 完全去掉等待：
   **没有 trap**，UART0 上没有 `mcause=0x3`，CDC/shell 正常，20/20 重启
   （0.18–0.19 s）。差异必须记住：本次板子是 Pico 2 而非 11-19 的 ATK 板，
   11-19 镜像未提交且锁序 bug 今天才修（`695db5b`），GP0 线当时是坏的，
   且本次没做拔电冷启动。按 #29 边界**保留等待**，风险继续挂这里；
   要删等待需先补两块板各 20 次冷启动。卡片：
   `docs/acceptance/2026-11-20-rv32-tight-pump-no-repro.md`。

   **2026-11-20 补人工冷启动（次数以日志为准）**：无等待镜像 + `cold_watch.py`
   （UART0 常开，CDC 节点与 shell 双见证），操作者未数拔插次数，监视器记到
   **30 个 `[A] pre-pll`**（其中 28 次完整进 shell）、
   28 次走到 `tos> `、**0 个 `mcause=`**。两段无 shell 的分别是监视器启动时
   正好赶上刷机首启、以及插拔瞬间 0.25 s 后的第二次复位，都不是 trap。
   至此「当前代码可删等待」的证据只差 ATK 板（未接台）；正式镜像已刷回，
   产品代码未动，等用户决定是否删等待。卡片：
   `docs/acceptance/2026-11-20-rv32-nowait-cold-start-20.md`。

   **2026-11-20 那个 trap 解释清楚了**：`mcause=0x3` 是 **breakpoint = `ebreak`**，
   与访存错误无关。全镜像一共 47 条 `ebreak`，**全部**在 TinyUSB 的
   `TU_ASSERT/TU_VERIFY`（`tusb_verify.h:87` 的 `__asm("ebreak\n")`）里，
   所在函数清一色是 USB 栈：`tud_task_ext`(9)、`process_set_config`(5)、
   `tu_edpt_validate`(4)、`usbd_open_edpt_pair`(4)、`dcd_event_handler`(3)…，
   内核自己一条都没有。所以那次挂死**是 TinyUSB 的某个断言在本机被触发**，
   panic 打印的 PC 落在 USB 栈区间（当前镜像同区间是 `dcd_rp2040_irq`/`dcd_event_handler`）。
   触发器的具体断言没法定：11-19 那个镜像不在库里（本地实验，未提交），地址在现行
   镜像里落在指令中间。要钉死它，按下面的安全方式重做，**不要**在只靠 CDC 的时候刷
   （断言型 hang 在枚举前，UART0 又可能是哑的，只能人工按 BOOTSEL）：
   ① 用 `TOS_KEEP_SYMS=1` 构建带符号镜像；② 只改 `usb_cdc_wait()` 的循环写法，
   `ebreak` 的地址减去所在符号基址（`nm -n`）就能对到具体断言；③ 板子先接好
   能用的 UART0（见第 5 条）再刷。
   （上面这段是当时的复现计划，已执行但 trap 未再出现；等待现已删除，计划作废。）
5. **UART0 只丢发送（TX）方向——不是固件问题，是 GP0 这根线拉不高**（2026-11-20 结案）。
   现象：BOOTSEL 刷机后的那一轮起 UART0 连续 **0/20** 无输出，CDC **20/20** 正常，
   暖重启也救不回来（2026-11-19 RV32 两次，11-20 ARM 镜像稳定复现）。
   2026-11-20 用三个新自检口把它查透了（卡片：
   `docs/acceptance/2026-11-20-uart0-tx-diagnosis.md`）：
   - **收方向一直正常**：在 UART0 上发 `uptime`，回显从 CDC 出来——时钟分频、RX、
     `plat_init` 的 UART 初始化全都是好的，**原“ROM 改了 pad/时钟”的假设验伪**；
   - `/proc/uart0`：`CR/IBRD/FBRD/LCR_H`、引脚 mux（FUNCSEL=2）、焊盘
     （`iso=0 od=0 ie=1`）与正常启动逐项相同；
   - `/proc/uart0tx`：GP0 **空闲读回低**（UART 空闲本应为高），发送时只有 44/65536
     次采样越过阈值；
   - `/proc/gp0drive`：改由 SIO 直接驱动拉高（回读 `pin_mux=5`、`sio_oe` bit0 已置），
     **仍 2048/2048 读低**；同一时刻 gp1（适配器 TX）、gp25（LED）稳定读高，
     证明回读链路与整个 bank 正常。
   - `/proc/gp0drive` 之后做了**拔线对照**（人工 1 分钟，`build/gp0_watch.log`）：
     拔掉接在 GP0 的适配器线束 → `driving 1 high=2048 low=0`；插回 → 立刻
     `high=0 low=2048`。**一拔就高、一插就低**，同一 pad、同一固件。
   结论：**板侧与固件都没问题，是线束/适配器把 GP0 拉在低电平**（跳线错位、接到 GND、
   或适配器 RX 端有强下拉/分压）。修复动作在台面上：换线/换适配器、接对引脚
   （适配器 RX ← GP0，适配器 TX → GP1，共地）；修好后的判据是 UART0 能双向跑通，
   而不是只看 `/proc/uart0tx`。
   影响：闸门/启动日志不能把 UART0 当唯一见证通道，刷机后先看 CDC；
   但 UART0 的**输入**是可信的（本轮所有诊断命令都是经 UART0 发进去、CDC 读结果的）。
   附带结论：板子"卡死"时（CDC 枚举着但 shell 不应答）**Ctrl-D 仍然有效**——
   `scripts/rp2350/bootsel_poke.py <port> 25 --dtr` 能踢回 BOOTSEL，说明 tick 与 USB
   控制器还活着，只有 shell 不响应；1200-baud touch 对 TinyOS 无效（那是 pico-sdk 的
   复位接口）。

6. ~~**RV32 SMP：`reboot` 之后约一半的启动要 34 秒才出声**~~ —— **已修（2026-11-20）**。
   根因不是启动慢，是 **`reboot` 自己没能把芯片带下去**：两核以相反顺序抢同一对锁。

   - `usb_cdc_flush()`（RV32 端口）先取 USB 锁（SIO 自旋锁 30）再调 `usb_tx_drain()`，
     而 `usb_tx_drain()` 的既有顺序是 **先 `g_tx_lock` 再 USB 锁**。核 0 在 reboot 路径
     里持 USB 锁等 `g_tx_lock`，核 1 的 1 ms tick 在 drain 里持 `g_tx_lock` 等 USB 锁，
     互等死锁。命中率约一半，正好对应“tick 那一刻在不在 drain 里”。
   - 判据来自两处：`.noinit` 环形日志显示 `reboot` 进入后 431 ms 走到
     `usb_critical_enter()` 返回、**没有** `usb_tx_drain()` 的标记；`stall_probe.py`
     显示那 33 秒里 **CDC 设备节点一直在**（芯片没复位）。33.56 s ≈ 2 × 16.78 s 的
     “两个看门狗周期”是巧合：2026-11-20 用一句 `for (;;) ;`（看门狗已 armed、无人
     `wdt_feed()`）直接量过，**一次挂死的清场时间就是 ~33.5 s**，不是 16.78 s。
     结论：这块板子上任何挂死都要等 33 秒才回来，所以“它最后回来了”不是通过判据。
   - 修复：`usb_cdc_flush()` 改成先 `usb_tx_drain()`（自己按正确顺序加锁）、再单独取
     USB 锁做 FIFO flush；另外 `plat_reboot()` 置 `g_rebooting`，`plat_console_flush()`
     在该标志下不走 USB（要复位的机器不该等主机或等一把即将被复位的核握着的锁）。
   - 验证：46 次连续 `reboot` 全部 0.50–0.58 s（修前同口径约一半 34 s）；
     `gate_boot.py -n 10 --cpus 2` **10/10 PASS**（uart0 10/10、cdc 10/10、
     uptime 0.31 s）。卡片：`docs/acceptance/2026-11-20-rv32-reboot-stall.md`。
   - 顺带留下：`.noinit` 环形启动日志（只在上一轮没走到 shell 时打印）、
     `plat_boot_stage()`（`kmain()` 各阶段之间打点，端口可选的弱钩子）、
     `scripts/rp2350/stall_probe.py`。
   - 仍然成立的两条经验：**单槽标记会被下一次启动覆盖**（`WATCHDOG_SCRATCH(3)` 的
     `prev_phase` 往往是恢复启动留下的）；**ROM 自己在用 `WATCHDOG_SCRATCH(4..7)`**，
     自记只能用 0..3 或干脆用 `.noinit`。

5. **ARM（RP2350）USB CDC 长输出截断 —— 已修，待 Pico 2 复验（#46，2026-11-23）**：
   现象是在 ~192 B 处停住、后面全丢（128 B FIFO + 已交给端点的 64 B 包）。根因是
   `tud_task()` 只挂在 idle 钩子上：有任务一直 runnable 时 `sched_idle` 不进，
   CDC 端点不再被重新武装，`tud_cdc_write_available()` 恒为 0，`usb_cdc_putc()`
   逐字节丢。

   修法（`ea2d89d`）：tick 只 `PENDSVSET`；`arm_handle_pendsv()` 在"回到 Thread mode
   前的那一个边界"跑 `board_poll_deferred()`（PendSV 优先级 0xE0，抢不了调度器和
   系统调用，所以没有内核锁、USB IRQ 仍可抢占）。只在**用户帧 + pending-exception
   检查之后 + core 0** 置位。idle 泵保留作兜底。TX FIFO 128 → 512 B：泵跑不进
   产生字节的那个系统调用，512 覆盖树里最大的单次控制台写。

   T2 证据：QEMU arm 上用临时探针（数 IPSR==14，未提交）跑两个并发 spinner，
   ~5 s 内 2534 次 PendSV、每 tick 一次、无 fault，之后 shell 正常。**T3 未做**：
   Pico 2 / ATK 都不在机。上板判据见
   `docs/acceptance/2026-11-23-usb-deferred-pump-ea2d89d.md`：`ls /bin`、`ls -l /`、
   `cat`、`help` 完整；`run bench &` 期间敲键有回显；单核与 SMP 各一次
   `heartbeat 6/6`。若仍截断，先查 PendSV 有没有真被置位（`g_usb_irq_count`、
   `arm_handle_pendsv` 打点），再查 FIFO 512 与 `usb_cdc_putc()` 的 flush 边界。

   仍然不做的：ARM kernel thread（只为 1 ms 泵不划算）、USB IRQ 里跑 `tud_task`
   （历史上第一次中断就死锁）、**无条件**在系统调用内部跑泵（PendSV 低于 SVCall，
   泵本来就进不来）。唯一的例外是写者自己被环满卡住时主动推一趟，见 §5c 与
   `docs/acceptance/2026-11-25-usb-tx-flow-control.md`。

## 5c. USB 控制台“每核 TX 环 + 有界锁”之后，板上待跑的三项（2026-11-25，`694945a`）

状态：**Pico 2 已跑（2026-11-25，`d7a3c8a`）：(a) 部分达标、(b) 原 NOT MET，
按“写路径反压 + 短写重试”修复后 ARM 两镜像已 MET；随后补上 RV32 的 PendSV
等价边界，RV32 两镜像也 MET。ATK-DNRP2350AM 四镜像已板测（2026-11-25，
`cat` 21 200 B 两路逐字节一致、各 3 轮，见本卡“ATK 四镜像板测”一节）。(c) RP2040
已于 2026-11-25 补跑（单核 CDC 30/30、SMP CDC 29/30，详见下方 c 条与
`docs/acceptance/2026-11-25-rp2040-open-items-5260d28.md`）**。Pico 2 实测记录见
`docs/acceptance/2026-11-25-usb-tx-ring-pico2-d7a3c8a.md`
（含修复后复测与 ATK 两节）。

**ATK 板测顺带修掉一个面板镜像的挂死**（`kernel/screen.c` `putc_locked()` 的
TAB 展开：光标在最后一列时 `stop == cols`，换行把 `cx` 归零后条件仍成立 →
无限重画，控制台静默、看门狗 ~33 s 复位；只在面板镜像开启且输出里出现
“行尾 TAB”时触发）。修法是按格数计数而不是与目标列比较。这条只在
ATK（有 ST7789 面板）上可见，Pico 2 没有面板、该分支不可达，所以 Pico 2
不用重跑。别再把 `[S] site=` 的最后一条当成“卡在这里”的直接证据：每画一格
96 B 就有数百条探针，16 条环里永远只剩最后一次写。

**已在 Pico 2 上测到的结论（先看这里，别重复跑）**：四镜像重建 4/4；
`cat` 21 200 B 文本经 CDC 的结果是 ARM 单核 0/3 完整（只出 255–271 B）、
ARM SMP 3/6 完整（失败时 276 B）、RV32 单核 0/3 完整（1 216 B）、
RV32 SMP 3/3 完整；UART0 四条都完整。计数器：`N = 0`、`U = 0`，
但 `D` 随失败的 `cat` 等量增长（3 次失败 ≈ 64 KB）。改动前的 `0a30b69`
每次出 576–581 B，所以不是本轮引入，但 (b) 的目标没达成。RV32 用的是
`drivers/usb/rp2350rv`，不在 `694945a` 的改动范围内，它的计数恒 0 是
“没有这套计数器”。另：`/proc/usbboot` 自己 330 B 的输出在 CDC 上经常丢
最后一行，计数要从 UART0 读。

**修复后复测（2026-11-25，本提交；四镜像 + 四个 RV32 目标重建通过）**：
`cat` 21 200 B 经 CDC 的结果是 ARM 单核 9/9、ARM SMP 3/3、RV32 单核 9/9、
RV32 SMP 9/9 全部完整（均为 21 621 B、首尾行与提示符齐全）。四条镜像 CDC 口
关闭时 heartbeat 仍 6/6；把 CDC 口打开但不读（Windows 侧缓冲写满）后，UART0 上
的 `cat` 仍完整、提示符 2.19 s 回来，250 ms 截止路径不会把 shell 卡死。
做法是三层 + 一个 RV32 边界：板级 `plat_console_can_take()` 报 CDC 余量
（默认弱符号恒 1）、内核 `console_write_some()` 满时短写并在 250 ms 后转为
“照旧丢弃”、用户库 `write_all()` 把 0 字节当作背压并 `yield()` 重试；RV32 因为
没有 PendSV，在 `arch/rv32` 的 tick 返回用户态处补了一个等价边界（开中断调用
`board_poll_deferred()`，tick 仍是 1 kHz、时间不漂）。细节与逐轮数据见验收卡
“方案 1”与“方案 1 扩展到 RV32”两节。

这一轮把写方向也搬出了锁（`putc()` 只入本核 256 B 环，
泵在锁内搬进 TinyUSB），并把“抢门超时 → 永久无锁”改成“计数 + 跳过本次操作”，
RP2040 的 `usb_cdc_lock()` 也从无界自旋改成有界获取。上游侧只做了 T0/T1/T2（18 目标、
arm QEMU smoke、soak 2/2）与构建；板级由 Pico 2 先跑（结果见上），ATK 与 RP2040
仍未跑。背景、代价与验证清单：
`docs/acceptance/2026-11-25-usb-tx-ring-bounded-lock.md`。

**方案 A 已撤回（`ba657e4` → 本提交）**：曾让环满时的写者自己循环调
`usb_cdc_poll()` 等主机。撤回的理由是它违反 `kernel/plat/console.h` 的契约
（“putc may drop … blocking on a peer would stall every other core's output”），
而且把“谁推进泵”塞回了写路径。

**方案 B（已实施）：`write` 如实返回短计数** —— `putc` 环满即失败，
`console_write()` 在第一个失败处停下并返回实际接受的用户字节数，`process_write()`
的 `FD_CONSOLE` 返回它，用户态 `write_all()` 重试（`n == 0` 时 `yield()` 后重试，
**不能把 0 当终止**）。`cat` 的循环会被 tick 抢占，泵每 1 ms 排空，最终写完。
计数必须精确到 `plat_console_putc()` 的返回值，不能用 `plat_console_tx_room()`
预判（SMP 会竞争；“没枚举”要区别于“环满”）。已知边界：`kprintf`、tick echo、
fault/panic 没有重试语义，仍按契约丢。(b) 的判据因此是“**短计数 + 重试后完整**”。
细节：`docs/acceptance/2026-11-25-usb-tx-flow-control.md`。
RV32 的 `drivers/usb/rp2350rv`（1 KiB 环、泵只在 CPU 0）用同一机制即可，
它的 `usb_cdc_tx_room()` 要从“tud 空闲”改成“环空闲”。

**实际落地的是“预判 + 短写”，不是改 `putc` 的返回值**：新增板级弱钩子
`plat_console_can_take(need)`（默认 1；ARM 报本核环余量，RV32 报 TinyUSB FIFO
余量；未枚举时恒 1，所以不会把“没主机”误判成“满”），`console_write_some()`
在钩子说不行时停下并返回已写字节数，250 ms 拿不到空间就转回“照旧丢弃”，
`write_all()` 对 0 字节 `yield()` 重试。这样不用改 18 个目标的 `putc` 签名；
代价是同核的 tick echo 在检查与 `putc` 之间抢进环时，那一个字节仍会丢（不是截断，
且 echo 本来就是可丢的）。RV32 的 `usb_cdc_tx_room()` 语义没动，预判用 FIFO 余量
（比环更紧，生产者不会走到环的丢弃阈值）。

三项都请走 **CDC 控制台**（UART0 上那一路不经过这段代码，测了不算数）。

- **a. 计数器**：跑完下面 b 的长输出，以及一次
  `run prot heap`（等 4 s）+ `deep 3`（等 8 s）之后，`cat /proc/usbboot`。
  新增的最后两行是
  `lock timeouts N  ungated=U` 和 `console tx dropped=D  handed=H`。
  **判据**：`N = 0`、`U = 0`，长输出后 `D` 很小或为 0（短计数 + 重试生效时不该
  有大量丢弃），`H` 随输出字节数增长。`694945a` 实测：`N=U=0` 但 `D +64 263`。
  `U = 1` 说明这块板的 SIO 三个候选门一个都没拿到（只有 boot 期探测失败才会如此，
  等于整个启动无锁运行）；`N > 0` 说明确实有路径在锁上卡了 ~20 ms，把当时的
  命令和前后行一起记下来——那表示还有一条没人想到的长临界区。
- **b. #46 回归（单次 >16 KiB 输出不截断）**：`cat` 一个 ≥16 KiB 的文件（或
  `ls -l /bin` 反复拼接），比较行数/字节数与源文件。**判据**：完整、结尾有换行、
  中途没有空洞。注意第 5 条已定的边界仍在：单次 >512 B 的系统调用写是有界丢字节，
  这轮没有改变它；验的是“连续输出不再在 ~192 B 停住”。
- **c. RP2040 —— 2026-11-25 已跑（`5260d28`）**：两镜像 `accept.py` 见 §2c；
  `cat /proc/usbboot` 重插后基线 **N=0 U=0 D=0 H=758**（(a) 判据 PASS）。gap 2→1 ms
  实验：42 KiB / 128 KiB 各 3 次，**NAK 全 0、CRC 全通过，但 D 从 836 涨到 7742**
  （42 KiB ≈+710/次、128 KiB ≈+1428/次）——按判读是**环满（时序不够）**，D=0 未达成，
  说明 2 ms gap 是必要值；实验值已用 finally 恢复为 2 ms、未提交。SMP CDC 的
  `fault isolation` FAIL 与 gap 无关（UART0 3 轮证明板级 fault 正常）。细节与逐轮数据见
  `docs/acceptance/2026-11-25-rp2040-open-items-5260d28.md`。

  **决定（2026-11-25）：RP2040 的 fault / panic 报告只走 UART0。** 新增 weak 钩子
  `plat_console_mirror(on)`（`kernel/plat/console.h`；`panic()` 与 `arch/arm/platform.c`
  的两处转储在打印期间调用），`board/rpi-pico` 实现为"置位后 `plat_console_putc()`
  不再镜像到 CDC"。理由就是上面这段：M0+ 的 HardFault 高于所有 IRQ，dump 期间
  USB 完成中断和 tick 泵都进不来，镜像只能收到半份报告。`scripts/rp2040/accept.py`
  在 CDC 控制台上把 `fault isolation` 记为 **skipped**（仍要求提示符返回、无 panic），
  UART0 行保持严格检查。CDC 环回到 **256 B**，背压改由板级 `plat_console_can_take()`
  提供（与 RP2350 同款：环满 → 短计数 → `write_all` 让出 → tick 泵）；按文件大小
  定环不可持续。
  卡片：`docs/acceptance/2026-11-25-rp2040-fault-uart0.md`。

  > **2026-12-04 更新**：用户态 fault 报告已不是 UART-only——延迟到泵线程后
  > 双 console 都发（见下面的根因修复）。本条现在只描述 panic / 内核 fault
  > 的同步转储。

  **2026-11-25 定位更新（两个候选补丁均已撤回，修复未落地）**：在 ATK-DNRP2350AM ARM SMP
  上同时打开 UART0（COM14）与板载 CDC（COM26，DTR=True）抓同一次 `crash`，UART0
  997 B 完整、CDC 267–311 B，首差在 262/306 B，正是 256 B per-core TX ring 写穿；
  `D` 增量与丢失字节数相等。 RP2350 的 fault 优先级可降到 0x40，USB IRQ(0x00) 与
  SysTick(0x20) 能抢占，所以 prompt 会在 dump 被截断后补出来；M0+ HardFault 固定在
  所有 IRQ 之上，整段 dump 期间 pump 抢不进来，prompt 也会落进满环。UART0 不丢不是
  因为环大：硬件 FIFO 只有 16 B，`plat_console_putc()` 每字节等 `FR.TXFF` 清零，
  由 UART 控制器自行按波特率发送，不依赖中断/pump。
  曾试在 `arch/arm/platform.c` 的 `process_exit()` 前调用 `plat_console_flush()`：
  ATK ARM SMP 无回退，但 RP2040 SMP 实测 **ACCEPT FAIL 25/30**，`crash` 后 30 s
  CDC 无 prompt，已撤回。第二个方案是在 `board/rpi-pico/platform.c` 的
  `plat_console_putc()` 里读 `IPSR`，仅在 `IPSR != 3` 时写 CDC（M0+ dump 只走
  UART0）：刷入后单连接探针里第一次 `crash` 只回 41 B（停在
  `about to execute an illegal instru`），第二次 0 B，CDC 之后完全沉默；UART0
  同一时刻仍是完整 HardFault dump + prompt。说明按异常号判别会把正常线程态输出
  也一起挡掉，已撤回该补丁并重建基线镜像。当前 `fault isolation` 仍按失败记录，
  修复未落地。

  **2026-12-04 根因与修复（`2636f7d`）**：`.noinit` 快照把失败钉在“fault 落在
  USB 属主核（core 0）”上——失败轮 `cpu=0`、`sie=40040001`（CONNECTED 被清）、
  `fifo=504–509`；通过轮 `cpu=1`、`sie=40050005`、`fifo=512`。真正停摆的不是
  dump 本身，而是 `process_exit() -> sched_switch()` 在该核找不到可运行任务
  （USB 泵在 1 ms 睡眠），于是**在 HardFault 里**进入 `sched_idle()`；M0+ 的
  HardFault 优先级 -1，任何 IRQ 都不能抢占，唤醒泵的 SysTick 永远不来，core 0
  直到复位都停在 WFI。把报告延迟到泵线程只把概率从 4/10 提到 8/10，因为要打印
  报告的那个线程本身也醒不过来。
  修复：`sched_switch()` 在 `g_fault_exit` 置位且无可运行任务时返回一个 Thread
  模式续帧；`process_fault_thread_idle()` 在 PSP 上带中断运行，经 SVC 回到
  Handler 完成调度（没有 current 的 SVC 走 `process_fault_yield()`）。报告仍由
  泵线程打印、行间 pump USB，但**不再对 CDC 静音**——静音会和 shell 提示符竞争
  并把它截断（实测 51/56 B）。CDC 会话现在能看到完整 dump；UART 在 CDC 会话里
  是尽力而为的 tap。
  板测（RP2040 Pico，COM29 CDC / COM19 UART）：SMP 15/15，随后 600 s
  **11873 次 crash 循环**全部回提示符且报告完整；180 s 主树重建镜像 3562 次同结果；
  SMP 与单核的 accept 在 CDC 和 UART 上各 30/30。T0 仅剩既有本地
  `TestPinnedToolchainSources` 漂移（§15），T1 18/18，T2 smoke 3/3。
  Pico 2 / ATK 未上板（`NOT RUN`）。卡片：
  `docs/acceptance/2026-12-04-fault-owner-core-rp2040-2636f7d.md`。

  **2026-12-04 跟进（`fb83f4b`）**：把“延迟到泵线程”补成板级选择。
  `plat_fault_defer()` 弱默认 0，即同步打印（2636f7d 之前的路径）；
  rpi-pico / rp2350-generic 只在真有打印机（泵线程，或 tick/PendSV 回退态）
  时返回 1，rp2350-generic 还补上了缺失的 `plat_fault_pump()`。没有这一层，
  QEMU 和其它无泵 ARM 板会排队一份没人打印的报告（755fa55 上 `crash` /
  `prot stack` 只回提示符、没有 dump）。同时：fault-idle 续帧显式保留
  `priv = 1`（否则 M33 的 MPU 拒绝内核自己的取指，异常帧都压不进去，B2）；
  延迟槽改为每核一个，`plat_irq_save()` 下取出后再打印（B4）。有泵的板上
  dump 落在提示符之后，`scripts/rp2350/accept33.py` 的 D 组因此改用
  `cmd_fault()` 等标记；QEMU arm 冒烟新增 `-expect MemManage`，CI 的 arm 腿
  用它钉住“报告必须真的打印”，不再只看提示符。板侧（Pico 2 / ATK /
  RP2040）复测仍为 `NOT RUN`，见 #105。

  **2026-12-04 RV32 同路径（`82947a3`）**：RV32 的用户 fault 也是“trap 入槽、
  泵线程在 hart 0 打印、行间泵 USB、双 console”，`plat_fault_defer()` 弱默认 0
  让 QEMU / C3 保持同步打印。和 ARM 的差别只剩“hart 0 而不是 core 0”这层命名；
  三个 RP 端口的用户 fault 路径现在是一套机制。RP2350 RV32 的板测同样
  `NOT RUN`，已并入 #104 的复跑项。

  **2026-12-05 报告首行丢失（决定：不改，记录）**：RP2040 SMP 的 10 分钟 crash
  循环两轮里，第一轮第 114 轮丢了首行 `[pid N] HardFault at ...`（其余 440 B
  完整、提示符正常），第二轮 11894 轮无丢失。根因是 `kprintf()` 的 `out_lock`
  trylock 在争用时整行丢弃（`kernel/console.c`），是控制台的既定语义，不在
  fault 路径；可靠重试需要“报告行原子化 + 失败重排队”的新机制（还要处理新
  fault 覆盖旧报告），实测收益 8e-5，暂不做。crash soak 的判据按“提示符 + 报告
  体（含 `cfsr`/`control`）完整”执行，首行丢失按已知限制记录。

若 (a) 出现 `N > 0` 或 (b) 仍截断，先看 `/proc/usbboot` 的 `handed` 是否还在增长：
增长说明泵在工作、问题在主机/端点；停住说明泵没被调度，回到 §5b 第 5 条的 PendSV 检查。

## 5d. ARM 异常优先级/向量号补丁（`87ede23`）的板上待跑两项（2026-11-25）

状态：**a 已 PASS（2026-11-25），b 仍 NOT RUN**。补丁内容：SHPR1 的 `[31:24]` 在
ARMv8-M 上是 SecureFault（不是保留字节），也按 `ARM_PRIO_FAULT` 写；`arm_default_handler`
改成 `mrs r1, ipsr`，不再把所有非常规向量都报成 `vec 0`。本机 T0/T1/T2 与 6 个 RP2
目标 + `arm`(M3) 构建 PASS。背景与推导：
`docs/acceptance/2026-11-24-arm-securefault-priority.md`。

- **a. Pico 2 ARM（M33）——已 PASS（2026-11-25，`d7a3c8a`）**：板上重跑 `0a30b69`
  （含 `87ede23`），两块 ARM 镜像的故障转储都读到 `shpr1=0x40404040`（SecureFault
  字节由 `0x00` 变 `0x40`，MemManage 仍在 `bits[7:0]`）；`rpi-pico2` heartbeat 6/6 +
  五例 `prot` 全 MemManage，`rpi-pico2-smp` heartbeat 6/6、smptest 11/11、dd 50/50、
  smpbench 2.05x。父提交 `05a0e18` 上同一行是 `0x00404040`，见
  `docs/acceptance/2026-11-24-pico2-matrix-05a0e18.md` 注 5。ATK 板不在场，ARM hammer
  未重跑（不是关闭门槛，保持 `NOT RUN`）。
- **b. RP2040（M0+）—— 2026-11-25 已跑（`5260d28`，见 §2c 与验收卡）**：`rpi-pico`
  UART0 + CDC 两路 `ACCEPT OK 30/30`（含 `fault isolation`）；`rpi-pico-smp` UART0
  `ACCEPT OK 30/30`（含 `fault isolation`）。**SMP CDC 一行 29/30**：`fault isolation`
  FAIL（crash 后 10 s 没读到结尾提示符），但同板 UART0 连续 3 轮 crash 都正常打印
  `[pid N] HardFault at 0x2001409a`、回提示符、uptime 366→370→373→376 s 不复位
  (`prompt_in_crash=True, panic=False`)。板级 `arm_default_handler` 的 IPSR 读取在 M0+
  上生效无疑；CDC 那一项判为**串口/输出时序问题，不是 fault 逻辑**，单列待查，
  不阻塞本补丁的板级结论。该输出时序项的根因与待复测补丁见 §5c(c) 的 2026-11-25
  定位更新。

## 6. goc32：工具链已自包含，剩下前端缺口

`goc32` 不再调用 clang/ld.lld：汇编器在 `goc32/internal/as`，链接器在
`goc32/internal/ld`，两者都已用 QEMU 上的 RV32 / Cortex-M3 程序验证过，并且
**生成的每一条非跳转指令都和 clang 汇编器逐字节比对过**（RV32 3,378 条 / Thumb
3,273 条）。native32 的 ARM 后自增问题（`*s++ = c` 丢旧指针，`gmsh` 的
`echo hi` 崩）已经修好，`gmsh` 在 Cortex-M3 上能跑 `echo hi` / `ls` / `free` /
`ps`。

**目标码大小不是 goc32 的目标**：发布镜像和预编译的 `msh` 仍由 clang 构建；
goc32 的定位是不装 clang 时的单文件开发循环（`goc32` + `tosput/xfer`）。所以
RV32 上 goc32 版 `msh` 需要 20 KiB 窗口这件事，不需要去追平 clang 的 16 KiB。

功能宏已经跟着构建走：`tos build` 在 `build/build-config-<target>.txt` 里记下
用户程序的 `-D` 列表，`goc32` 自动导入（`TOS_KTHREADS`、`TOS_MAILBOX`、
`TOS_<FEATURE>`），并在启用时一起链接 `thread.c`。用 `-config` 打开
kthreads/mailbox/net 构建后，`goc32` 编出的 `gmail`（mailtest）在 QEMU 上
跑通；`-no-build-defines` 可以关掉自动导入。


还剩前端缺口：浮点 IR 和多数 GCC 扩展 asm，在代码生成之前就被拒绝。132 次
`user/*.c` 构建里有 111 次能走完整条流水线；其余是浮点/soft-float、扩展 asm，
以及没有 `main` 的库编译单元（`lib.c`、`syscall.c`、`thread.c` 等），不是
汇编/链接失败。`for` 初始化里的声明和带 clobber 的空 asm 屏障已经支持。

## 7. 明确"先不做"的设计项（有理由，别当遗忘）

- **PMP region 位图分配**（`ffs(~mask)`）：Hazard3 的 8..10/11..15 是硬连接线，
  今天实现就是死代码，等第二个从 bootloader 手里接管 PMP 的平台（HISTORY §34）；
- **内核工作队列 / 优先级继承**：现在只有一个延迟用户（USB 轮询）和很短的控制台/
  fs 临界区，出现"整文件拷贝期间持锁"这类真实需求再说；
- **MTD / PSRAM**：`plat_block_*` 够用，接第二种存储时再引入；PSRAM 到板后
  先按 §9 的"数据池"形态做，不要直接做成任务窗口；
- **`connected/disconnected`（`-ENOTCONN`）**：按原话不成立——控制台是 UART+CDC
  复合体，UART 永远“连着”；状态已经能从 `/proc/cdcstat` 看到。

## 8. 文档与博客

- `README.md` / `README.zh-CN.md` 是入口，长手册在 `docs/GUIDE.zh-CN.md`；
- 计划中的系列文章（设计取舍、每一次真机事故的复盘）放在 `docs/blog/`，目前还没开始写。

## 9. P4 的 PSRAM 最终做成什么样（2026-11-16）

PSRAM 本身还在 §7 的"先不做"里，但**形态和升级门槛先记下来**，免得板子到了以后
顺手把它做成一等任务窗口，再回头拆。

**目标形态：数据池，不是任务窗口。** `mem_domain` 加第二项时不带可执行标志，
`win_alloc()` 只接受可执行域——"PSRAM 上的地址不能 `exec`"是代码约束，不是文档
提醒。三个阶段，逐级解锁：

- **A 数据池（先做）**：文件系统 page cache、大块 buffer、网络/图像/音频接收缓冲。
  用户拿到的是句柄或偏移，不是可直接跳进去的地址；分配走独立的
  `kalloc_domain()`，不经过窗口分配器。
- **B 大块映射（中期）**：允许进程在自己的地址空间里挂一段 PSRAM（读写、不可
  执行），这样大 buffer 不用拷进 4 KB 窗口，窗口仍然留在片上 SRAM。
- **C 可执行窗口（最后，可能永远不做）**：任务窗口直接落在 PSRAM。要动 loader、
  `process_user_ok`、保护后端和调度，且每条路径多一个"快/慢窗口"分支。

**升级到 C 的门槛（三条全满足才讨论）**：

1. 有程序真的需要 >768 KB 的**可执行**镜像（现在最大的用户程序差两个数量级）；
2. 片上窗口区在高负载下真的耗尽——是 `ps` 能看到的碎片，不是猜的；
3. PSRAM 上的 `priotest` worst-case 仍可接受，且外部内存 MMU 页粒度 ≤16 KB。

**到板后必须先用 TRM 确认**：

- 外部内存 MMU 的页大小、能否同一物理页做 cached + uncached 双映射；
- cache line 大小、两个 HP 核的 cache 是否硬件一致（大概率不是）；
- PSRAM 的 DMA 可达性与对齐要求（不对齐就要 bounce buffer）。

两个已知的坑：ESP32-S3 的外部内存是 **64 KB 页**，若 P4 相同，PSRAM 上"最小窗口"
就是 64 KB，4 KB 窗口语义直接失效；cache miss 的延迟比片上 SRAM 高一个量级，
所以实时任务的栈和热路径不能放进去。计划里的 C3/C4 接缝
（`plat_dcache_clean/invalidate`、`mem_domain.flags`）就是为这三件事留的位置，
相关契约见 [`ARCHITECTURE-NEXT.md`](ARCHITECTURE-NEXT.md) 的 C3/C4 与 B-7。

## 11. C3 的 PWM/SPI/I2C 还差电气验收（2026-11-18）

2026-11-18 在 COM4 上把三条用户态路径跑通了。软件层结果：

- `pwm`：6 通道；`pwm 3 1000 50` → `pwm: GP3 = 1000 Hz, 50%`；`pwm 3 off` → `pwm: GP3 off`；
- `i2c`：1 条总线；`i2c scan 0`（100 kHz 与 400 kHz）→ `i2c: 0 device(s)`，无器件时不 panic；
- `spi`：1 条总线；`spi loop 0 -1 1000000` → `recv 00 00 00 00`（没有 MOSI→MISO 跳线，
  按预期 mismatch）；`spi loopback 0` → `internal loopback failed`（C3 没有内部回环位，
  文档已写明）。

还没做的是电气/外部器件层：

1. **LEDC**：用示波器或 LED 看 GP3 的 1 kHz/50% 波形——软件只能证明配置被接受。
2. **SPI2**：把 MOSI 跳到 MISO，`spi loop 0 -1 1000000` 应回读 `55 aa 00 ff`。
3. **I2C**：接一个从设备（BME280/SSD1306 等），`i2c scan 0` 应列出地址。

关闭条件：三项各一条实机记录（命令 + 输出或波形），写进 `docs/acceptance/`。
跟踪：issue #26（已按三步清单写好，谁在板边 5 分钟能关）。

## 12. rcc / RV32 原生路径的能力边界（2026-11-21）

RV32 原生链路 `csc -> rvm -> rcc -> ELF` 已在 QEMU rv32 和 C3 上跑通 40 个程序
用例（`docs/acceptance/2026-11-21-node-hash-rv32-8d15cbc.md`，前几轮见
`2026-11-21-node-256-rv32-945fbe0.md`、
`2026-11-21-func-table-rv32-b461b91.md` 和
`2026-11-20-rv32-native-suite-rv32-0ae04d7.md`）。下面几条是**已知边界**，不是
回归；写下来免得下次当成 bug 重新查。

1. **`csc`：256 个函数、单函数 256 个 AST 节点。** `src/csc.c` 用紧凑签名表
   （`Sig` 20 B + 名字池）取代了 340 B 的 `Func`，板上 256 个函数约 11 KiB，和
   以前 32 个函数一样大；`NODE_MAX` 从 128 提到 256，但 `Node` 同时从 124 B
   压到 **56 B**（标识符只存 64 位 FNV 哈希，声明名和字段路径放每个函数重置的
   3 KiB 文本池），所以 `csc` 窗口只从 127 KiB 涨到 **131072 B（128 KiB）**。
   现在 `many25`/`many32`/`bigcode`/`bigir` 都能在板上
   `csc -> rcc -> exec`。仍编不过的是**更长的单函数**：`bigbody` 有 90 条语句、
   约 450 个节点，需要 `NODE_MAX` 512；这类用例继续由宿主 `csc` 生成 RIR2。

2. **`rcc` 的板上上限是约 2000 IR。** C3/rv32 现在是 RIR2 ≤ 40 KiB、`PC_MAX`
   2048、4096 个标签（实测约 1.45 标签/IR）、text ≤ 48 KiB、256 个函数。RIR2
   不再整文件驻留：指令区用 4 KiB 滑动块读，函数表（≤1 KiB）、字符串池（1 KiB）、
   arena（512 B）各读一次；`RIR_MAX` 只作为输入大小校验保留。板上 BSS 从 71.9 KiB
   降到 37.6 KiB，窗口 124 → **88 KiB**，宿主编译时间多约 2%。宿主仍放宽到
   RIR2 256 KiB、16384 PC/标签、1024 个函数，`hugeir`（2948 IR）只在这里跑。再往上
   （8000+ IR）要把标签改稀疏、放宽 `PC_MAX`/`LABEL_MAX`；`label_off`/`label_seen`/
   `pc_label` 收窄到 u16/位图还能再省约 15 KiB。

3. **`rvm` 不再有整程序 IR 上限。** 指令区改成按页读取（`PAGE_IR` 256 条，
   一次 5120 B；宿主 8 页、板上 2 页），`ir[]` 不再整块驻留，`IRMAX` 只做头部
   校验（65536 条）。`bigcode`（535 IR）、`many100`（898 IR）、`bigir`（1436 IR）
   和 `hugeir`（2948 IR）因此从 native-only 转成普通用例：宿主同时校验解释器和
   原生镜像。板上只有 2 页，跳转到 512 条以外的代码会换页，只是变慢，结果不变。

4. **qemu-virt ramdisk 只有 512 KiB。** 40 个 `.tos` 约 200 KiB，整套一次装不下，
   冒烟要分批；`files.local/` 只用于本地暂存，不提交。

5. **RP2350 Hazard3 的 T3 仍是 NOT RUN。** C3 已跑 `many100`（板上 `csc` 111 个
   函数 + `rcc` 1208 标签）、`many32`、`bigcode`（板上编译，535 IR / 780 标签）和
   `bigir`（板上编译，1436 IR / 2062 标签）；RP2350 上同一批 RV32IM 镜像尚未上板。
   按 2026-11-19 的硬件策略，它属于关闭条件的一部分，等板子排期（跟踪 [#69](https://github.com/yafengabc/TinyOS/issues/69)）。

6. **RP2040 板内链路已验收（2026-11-21）。** `csc -> rcc -> exec` 三例（整数/字符串/
   浮点）在 M0+ 上跑通，输出与 `rvm` 逐行一致；窗口实测 `csc` 128 KiB、`rcc`
   100 KiB、`rvm` 44 KiB，而用户区只有 216 KiB——`csc`+`rcc` 加起来 228 KiB 装不下，
   所以三个工具只能作为文件分时运行，这就是 `configs/rpi-pico-rir.conf` 的取舍依据。
   工具是 `scripts/elfwin.py`（#39 把它列为证据，但此前两仓都没有，本轮补上）。
   卡片：`docs/acceptance/2026-11-21-rir-rp2040-f466efa.md`。

## 13. ARM Thumb-2：stage 2 完成，Thumb-1 与 RP2350 仍待做（2026-11-21）

`rcc` 按架构选择后端（`rv32.inc` / `thumb2.inc`）。Thumb-2 已在 QEMU
`arm`（mps2-an385, Cortex-M3）跑通 28 个用例，覆盖整数、字符串、Q16.16
float 和 native 系统调用；输出与 `rvm` 一致：

- 寄存器：RIR 0..6 在 r4..r10，RIR 7..15 在帧槽；参数走 `data_argbuf`，
  返回值 r0，helper 只用 r0..r3/r12 并保存 r4-r11。
- 地址不依赖重定位：`e_la` 用 `bl .+4` 取 PC 再减链接期偏移，镜像仍是两个
  PT_LOAD、没有 PT_DYNAMIC。
- 数据段按 32 字节对齐（MPU 最小区域），否则 arena 头几个字落在只读代码段。
- 循环计数用 `SUBS`（Thumb 的 `SUB` 不设标志），`print(float)` 去尾零、
  `printf("%.Nf")` 保留 N 位。

**还没做**：

1. ~~RP2350（Cortex-M33）真机 `NOT RUN`，目前只有 QEMU 的 M3~~ → **已验（2026-11-21）**：
   Pico 2 上 `rpi-pico2-smp` + 44 个 Thumb-2 语料，心跳 6/6、`strict 37/37` 两轮，
   卡片 `docs/acceptance/2026-11-21-thumb2-rp2350-ae8c7c7.md`。~~单核 ARM 目标带语料时
   到不了 USB 枚举~~ → **已修（2026-11-21，`5557f33`）**：QMI 探测写 `DIRECT_CSR` 时把
   CLKDIV 清成了 0（SCK=150 MHz，芯片不回应），有界等待跑满 1e6 次把启动拖过 2.1 s
   看门狗；保留分频 + 快速失败后单核能启动并枚举。卡片
   `docs/acceptance/2026-11-21-pico2-uni-arm-boot-5557f33.md`。单核还剩一条**控制台输出
   约 192 字节截断**（#46），与启动无关。
   **勘误（2026-11-22，HISTORY §105）**：修复有效，但上面的机制写错了——实测探测只花
   47 µs（SMP）/108 µs（单核旧参数），探测期间看门狗一次都没被喂（SMP `probe_dbg`
   in=out=1），所以不是"等待跑满 1e6 把启动拖过 2.1 s"。单核用旧参数（CLKDIV=0、bound=1e6、
   无阶段喂狗）今天仍能启动；只有把**退出时写 0** 那一行恢复，才稳定复现失败。真正的
   要害是探测退出时把 CLKDIV 清成 0，XIP 恢复后 flash 时钟分频丢失；SMP 没有这个现象
   是另一条尚未查明的差异，不是"有人替它喂狗"。**再勘误（§106）**：RV32 单核
   （`rpi-pico2-rv32`）心跳 6/6，而它的探测代码与修复前 ARM 逐行同构（进入写
   EN|ASSERT、退出写 0、bound=qmi_spin_limit），XIP 恢复函数也相同——所以
   "退出写 0 是要害"也不成立。目前只能说这是 **ARM 单核专有**，与探测写法
   不是简单因果；
2. native 的 GPIO/ADC/PWM 只有编译覆盖，没有外设实测；
3. QEMU mps2 的 600 KiB ramdisk 装不下整套用例，冒烟要分批。

**三个后端同语料（2026-11-21）**：同一套 44 个程序现在在 Thumb-1/RP2040（#38）、
Thumb-2/M33（#40）、RV32/Hazard3（`docs/acceptance/2026-11-21-corpus-rv32-rp2350-67a70ea.md`）
上都跑过 `strict 37/37`。RV32 端不需要另写运行器——`thumb1-prep.py --arch rv32` 用
`RCC_ARCH_RV32` 后端出镜像，期望输出仍来自宿主 `rvm`，所以判据和金标文件完全一样。

## 13b. ARMv6-M（Thumb-1）：后端完成，等 RP2040 上板（2026-11-21）

`thumb1.inc` 覆盖了 Thumb-2 的全部 RIR 操作（整数、字符串、Q16.16 float、
native、`capture`），47 个语料中除 2 个故意编译失败的用例，其余在 QEMU mps2
（Cortex-M3 执行 v6-M 子集）上全部与 `rvm` 输出一致；表驱动反汇编检查确认
48 个镜像的代码段只含 ARMv6-M 编码。RP2040 没有 QEMU 模型，真机仍是 `NOT RUN`。

与 Thumb-2 的差别：

- 只有 r0..r7 能作基址和 ALU 操作数，所以 RIR 0..3 在 r4..r7，RIR 4..15 在帧槽；
- 没有 `movw/movt`：常量用 `movs/lsls/adds` 逐字节拼，`e_la` 固定 7 条指令并
  保存 r2/r3（helper 会把状态放在 r3）；
- 条件跳转只有 ±256 B，长分支一律 `b<inv> +4; bl target`；只有“跳回 helper 入口”
  那条必须用真正的 2 字节 `B`（BL 会覆盖被调方刚保存的返回地址）；
- 没有 `udiv/sdiv/mls/smull`：软件除法（32 次移位减法）和 16×16 分块乘法；
- 窗口约 90 KiB（与 rv32 相同量级）。

**RP2040 上板：已通过（2026-11-21 16:18，撤回解除）。** 当天 15:39 曾以"板上
HardFault"撤回 `7a25c54` 的卡片；16:14 按原样重建得到**逐字节相同**的镜像
（sha256 `39c9ae20…`），重刷后心跳 6/6、`thumb1-run.py --set all` 连续两轮
`strict 37/37`、7 个观察项无 fault，撤回解除（卡片顶部有复现记录）。

撤回时看到的 fault 另有来源：当时板上是 #39 的 rir 测试镜像。`tos build` 那时只传
`-mcpu`，`rcc.c` 对任何 `__arm__` 都落 `thumb2.inc`，M0+ 镜像里装着一个 Thumb-2
代码生成器，它产出的程序在 `0x2001000a`（窗口首条指令）就 fault——即 HISTORY §97，
已由远端 `7c51dae`/`451fa4d` 修掉（`[target] rcc_arch`，配置期拒绝 thumb2 配
ARMv6-M）。44 个镜像本身经 `v6mcheck.py` 复核为纯 v6-M（`OK (44 image(s))`）。

**板上工具链可以装下（2026-11-21 实测，M0+ 构建）：** `configs/rpi-pico-rir.conf`
把 csc/rvm/rcc 放进同一个镜像，窗口分别是 128 / 44 / 100 KiB。三者不同时运行，
峰值 128 KiB，RP2040 的 256 KiB SRAM 够用；`__aeabi_lmul` 由 M0+ 的 libgcc 提供。
C3 上实测 `csc` 2.4 KB 源 140 ms、`rcc` 95 IR 130 ms，44 个程序一轮约 30–60 秒，
RP2040 大约翻倍。因此测试可以只 stage 84 KiB 的 `.c`，在板上依次
`csc -> rvm -> rcc -> exec`，一次覆盖三个阶段（`thumb1-prep.py --source` +
`thumb1-run.py --source`）。

镜像大小不再需要改 `ramdisk_sectors`：MKFS 装不下时构建会把 ramdisk 翻倍重试，
直到板子的分区上限（仅 `fs_backing = flash`；disk/embedded 保持固定，因为镜像要
原样进 RAM）。所以 44 个测试镜像可以直接 stage，RP2040 和 Pico 2 都不用手改板子。

**2026-11-24 追加：这条当时漏了 ATK 的 RISC-V 半边。** `0b5e224` 只改了
`board/rp2350rv-generic` 的 conf 与 layout，`board/atk-dnr2350am-rv32` 仍写着
`grain = 4k` 且没有 `stack_align`——它继承的 `layout.c` 却是 16 KiB，于是
`board_config_check()` 在 `kmain` 里直接 panic。没有 QEMU 模型、ATK 又不是门槛，
所以一直没人看见。现在 ATK 的 conf 是 16 KiB + `stack_align = 1`，并且
`internal/build/layoutcheck.go` 在**构建期**比较 conf 与要链接的 `layout.c` 的三个
数（grain/stack/guard），不一致直接拒绝构建，不用等上板。

**RP2350 RV32 的窗口粒度是 16 KiB，不是 4 KiB。** PMP 端口把栈放在独立的
NAPOT 区域，`stack_request_ok()` 要求栈提示整除 `PLAT_APP_GRAIN`，而板上工具
（csc/rcc）要 16 KiB 栈。所以 `board/rp2350rv-generic/layout.c` 覆盖 ARM 基线
的 4 KiB，用 16 KiB（24 个窗口）；`board.conf` 里配 `stack_align = 1`，构建把它
生成成 `TOS_APP_STACK_ALIGN`，内核钩子读同一个值。`tos build` 通过
`mklfs --grain` 在打包时校验每个程序的栈提示，不合格直接报程序名——以前只有内核
在 exec 时才拒绝（#44）。ARM 半边用 MPU，保持 4 KiB。

**NAPOT 块预算不够时逐级降级，而不是每次调度刷一行。** Hazard3 只有 8 个软件
可写 region，其中一个（entry 5）固定给 trap vector，所以窗口只有 7 块可用。
16 KiB 粒度下，页粒度的 code/data 切分可能把窗口拆成 8 块：实测 rcc 的 96 KiB
窗口（wx 在 +28 KiB）在**一半的 16 KiB 对齐基址**上需要 3 code + 4 data + 1
stack = 8 块——所以失败看起来是随机的，取决于 `win_alloc` 把窗口放在哪。旧代码
会带着半套 PMP 继续跑，并在每次任务切换时打印
`[pmp] window needs more NAPOT blocks...`。现在
`board/rp2350rv-generic/pmp_map.h` 的 `pmp_map()` 按保护强度依次尝试：页粒度
切分 → 按粒度对齐切分 → 整个 image RWX → 整个窗口 RWX。只有最后一级（会盖住
guard hole，`prot heap`/`prot stack` 不再触发）在开机时提示一次；四级都放不下
时才把用户内存全部关掉并只报一次。算法由 `internal/build/pmpmap_test.go` 在
宿主机上编译真实头文件、枚举 32–192 KiB 的所有页粒度切分来验证，并固定了 rcc
（必须降级）和 csc（必须保持完整保护）两组实测几何。

**取指跨两个 PMP 条目的规则（2026-11-24）。** RISC-V 规定一次访问只有在**单个**条目
覆盖它时才算匹配，所以一次取指横跨两个条目（即使两边都给 X）必须 fault。Hazard3 的
映射是页粒度 NAPOT：一段 `.text` 会被 `pmp_cover()` 拆成几块，块边界就在页边界上。
带 RVC 时 32 位指令可以落在 `page_end-2`，一条取指覆盖两个条目，于是 `rcc` 在
`0x20026ffe` 报 `instruction access fault`（同一份源码挪 0x30 字节，崩点跟着变成
`0x20025ffe`）。修法是一条**板级策略**，不是 build system 里的板级分支：
`board/rp2350rv-generic`、`rpi-pico2-rv32`、`atk-dnr2350am-rv32` 的 `board.conf` 写
`[user] rvc = auto`，意思是“先按 target 的 ISA（带 C）编，哪个程序链接出来会跨页，就只
把那一个程序换成不带 C 重新链接”。新加一块同样的板子只加这一行；Go 里没有任何板名/芯片
名。`rvc = no` 则是整镜像不用 C，`rvc` 不写就是今天的默认（允许 C）。

落点是 `internal/build/build.go` 的 `compileUserTree()`：默认树在 `build/user/`；链接
完全部程序后，用 `checkCodePages()` 的同一个指令遍历器读镜像，只把**跨界的那几个**程序
（连同公共运行库的一份）编到 `build/user/noc/` 并重链一次（4 字节指令不可能跨界，一遍
即够），日志打印 `RVC bin/xxx: rebuilt without compressed instructions`。
`buildFSImage()` 里的同一个检查是最后的门禁。

**边界按页算，不按 grain 算。** 曾经以为“块边界只落在 grain 的倍数上”，于是把检查收紧
到只看 16 KiB 线——**这是错的，而且正好放过了 rcc**：RX run 的结尾是
`page_down(.data 起点)`（那一页因为不能拆，整页变成 RWX），这个边界是**页**的倍数，
不一定是 grain 的倍数。实测 rcc 的 code run 是 0x7000（28 KiB），崩点
`0x20026ffe` 就是 28 KiB−2，正是这个边界。所以检查器看每一个 4 KiB 页边界（保守：
有些页边界落在同一个 NAPOT 块内部，本来不会 fault；宁可多回退一个程序，也不漏掉
rcc 这种）。

实测（16 KiB 粒度的 `rpi-pico2-rv32` / `-rv32-smp` / `rp2350rv-generic`，与 4 KiB
粒度同样）：`edit pio sh csc rcc rvm` 六个程序被换成 no-RVC；`msh` 的 `code run`
只有 4 KiB，没有内部页边界，保留 C。

所有情况下 `msh` 都保留 C（窗口 **16 KiB**），内核也保留 C。只有被换掉的
程序变大（同一份源码 no-RVC 比带 C 大 +23%…+47%）。

**这条上游已经改过（2026-11-24 补记）。** Hazard3 **v1.1** 的 release notes，
“General Improvements” 里写着：

> Relax PMP X permission checking to allow instructions to straddle two PMP regions
> which both have the necessary permissions.

同版本还把取指权限查表从“两个半字”改成“自然对齐的取指字”（PPA optimisations）。
也就是说“跨条目必 fault”是 **v1.1 之前的实现选择**：规范允许实现更严格，但上游自己
把它放宽了，所以按“坑/bug”写是有依据的。RP2350 用的是更早的版本（v1.0.1 的 notes 里
“It is not present on the Hazard3 version used on RP2350” 也印证了这一点），所以这块板
仍然需要 `[user] rvc = auto`；将来换到 v1.1 及以后的实例，那一行可以直接去掉，压缩
指令和体积都回来——策略是板级事实，不需要改构建器。

硬件依据（不要再猜）：Hazard3 的 `PMP_GRAIN` 是 RISC-V 的 G 参数，**最小 region =
1 << (G + 2)**，G > 0 时 NA4 写入会被强制成 OFF；RP2350 的实例化是 **G = 3**，即
**32 字节最小粒度**、NAPOT only（TOR 关）、8 个可写 region（pico-sdk
`runtime_init_stack_guard.c` 的注释与 RP2350 datasheet §3.8.3 一致）。所以：

- 4 字节粒度**不可能**——不用再上板复验；`pmp_map.h` 的旧注释“sub-page NAPOT 不
  生效”其实说的就是这条，已改成引用 G = 3。
- 32 字节的“桥接条目”是可能的：在跨界的 32 字节 chunk（`[boundary-16,
  boundary+16)`，天然 32 字节对齐）上放一个小 NAPOT RX region，跨界的指令就整个
  落在它里面。代价是每个出问题的边界多占一个条目，而预算只有 7 个（rcc 本来就要
  降级），所以只是**备选**，不替代去 RVC。
- 另一个思路是让 code run 整个落在一个自然对齐的 2^k 块里（没有再切分就没有边界），
  但只对小程序成立（把 code 补到 16 KiB 边界）。

这条不再靠上板才发现：`internal/build/codepage.go` 的 `checkCodePages()` 在打包用户
镜像时逐条走指令流（低两位 0b11 = 4 字节，否则 2 字节），任何指令跨 4 KiB 边界就
直接**构建失败**并打印地址。门限是那条板级策略：`[user] rvc` 非空（`auto`/`no`）的
rv32 目标才检查。TOR 端口（QEMU/C3）没有这条策略，它们的映射一段只有一个条目，跨页
无害，所以不检查、也不因此变大。
负例：往 `user/<prog>/opt` 里塞 `-march=rv32imac`（opt 追加在命令行最后）时，
`bin/rcc` 在 `0x00000ffe` 被拦下；把门限临时放开到 QEMU 时 `bin/edit` 同样被拦。

RP2040 刷写走 BOOTSEL；仓库里没有自动化 UF2 流程，`scripts/rp2040/autoflash.py`
只负责等待盘符并拷贝。板级验收现在是一条命令：
`scripts/rp2040/accept.py --uf2 build/tinyos-rpi-pico.uf2`（等 BOOTSEL → 刷机 →
身份/时钟/堆/文件系统/exec/写回/fault 隔离/长输出/两轮 dd+rm 全跑，末行
`ACCEPT OK n/n`）。2026-11-23 起 RP2040 重新是 T3 必跑项（`docs/TESTING.md`
§5.3），长输出那一项要走板载 CDC——UART0 覆盖不到 USB 路径（#46 就是那条）。

## 14. 用户态堆：first-fit 空闲链表（2026-11-21）

`user/heap.c` 取代了原来的 bump 分配器：`malloc` 先扫空闲链表找可复用的块并切出
需要的大小，`free` 标记后与地址相邻的空闲块合并，只有整张链表都不够时才 `sbrk`。
形状与 FreeRTOS `heap_4` 相同。

已知边界，暂不打算在本轮补：

- **不收缩 `brk`**：`free` 让内存可复用，但不还给窗口，所以栈不能长进已释放的
  堆尾。这样 `sbrk` 只增不减，和 `kthread`、`deep` 的栈增长路径都不冲突。
- **没有 `realloc` / `calloc`**；需要时在 `heap.c` 上补。
- **不是线程安全的**：kthreads 共享组窗口，两个线程同时 malloc 会竞争；和原来的
  bump 指针一样。`thread_create` 只在创建时分配，运行中的线程各自 malloc 才需要
  锁。
- 块头 16 字节（32 位目标），所以 `TOS_HEAP(n)` + 一次 malloc(n) 需要 n+16 的区域；
  `bench`/`wheap`/`mem` 已各留 64 字节。声明多个块时每块再占一个头。

固定块池（`mempool` 形状）仍然是确定性要求高的程序的更好选择；这里只把“free 是
空操作”这个最容易踩的坑去掉。

`configs/arm-rir.conf` 是 test-only 镜像（`rir = true`、`scripting = false`），
任何发布配置都不要打开它。

## 15. pinned 工具链副本单侧同步（2026-11-22，**已解决**）

> **状态：2026-11-22 已修复。** 双方 pinned 源已同步完毕（TinyOS 侧到
> `2731bcb`，`tinyos-script` 侧到 `04815b6`）；当前
> `go test -count=1 ./...` 全绿，无需 `-skip`。以下保留问题当时的记录与
> 复现方法，供以后两侧再次漂移时参照。

`76408d1` 把 div 语义与 spill guard 的改动同步到了 TinyOS 侧的
`user/{csc,rvm,rcc}`，但没有同步 `../tinyos-script/src/` 对应的四份源文件。
在有 `../tinyos-script` 检出的工作区里，`TestPinnedToolchainSources` 因此从
`76408d1` 起在 T0 红：

```
pinned_test.go:44: user/csc/csc.c differs from tinyos-script/src/csc.c;
copy it across and commit both
```

**限定条件**：该测试在找不到 `../tinyos-script` 时是 Skip（`pinned_test.go:23`），
所以 CI 与单独 checkout 的 TinyOS 仍然是绿的；只有同时检出两个仓库的开发机上会红。
这不是"CI 该红却绿"，而是本地一致性检查只在两棵树都在时生效。

在干净 worktree（HEAD = `76408d1`，无任何本地改动，且兄弟仓库存在）上已复现
同一条失败，确认不是别的改动引入的。`go test -count=1 -skip
TestPinnedToolchainSources ./...` 全绿，所以影响面仅限这一对一致性检查。

修法：把 TinyOS 侧的四份改动同步回 `tinyos-script/src/`，两边各提交一次；
不要为了让 T0 变绿而删除或放宽 `pinned_test.go`。**已按此完成**（2026-11-22）。
以后若两侧再次漂移，本地 T0 报告要显式写出这条 FAIL 及基线证据，不能写成"T0 全绿"。


## 16. 结构性限制清单（2026-11-23）

和“用户堆只增不减”同类的东西：不报错、不崩溃，用着用着才发现。按影响排序，
每条给出证据位置；修不修、什么时候修由需求决定。

| # | 限制 | 证据 | 表现 | 建议 |
|---|---|---|---|---|
| 16.1 | **任务窗口不可压缩**：每个窗口必须连续，释放只留空洞 | `kernel/process.c:1384`（`win_alloc` 扫空隙，无搬迁） | 混合大小的 exec churn 后，大窗口（C3 上 `csc` 要 128 KiB）可能在“总空闲够”时仍失败；退出任务或重启才恢复。错误会报最大空闲块 | 可用“大窗口从高端分配/尺寸分档”缓解；彻底解决需要 MMU。先记录，不修 |
| 16.2 | **路径上限 64 字节（保留，取舍）** | `TOS_PATH_MAX`（`include/tos.h`）= 64；内核 syscall/cwd 和用户态工具共用 | 路径 ≥63 字符直接 -1，不截断。嵌入式上路径都很短 | 试过 128（`.bss` +544 B）和 256（+1696 B，另加每个 path syscall 的栈）；按“明显增体积不做”保留 64。真出现长路径需求再提 |
| 16.3 | ~~目录项名字 32 字节 + 点文件被吞~~ **已修（2026-11-23）** | `kernel/ramdisk.c`（`DENT_NAME 64`、只跳过 `.`/`..`） | 修前：`ls` 只显示 31 字符，点文件建得出来但列不出来。修后 C3 上 42 字符名字完整显示，`.hidden` 可建、可列、可读 | — |
| 16.4 | ~~全局打开文件数 8，但每进程 FD 12~~ **已修（2026-11-23）** | `kernel/ramdisk.c`（`MAX_OPEN 12`） | 修前系统级第 9 个 open 失败；修后与 `MAX_FDS` 一致。代价：`.bss` +1088 B（含 16.3 的 640 B），`.text` +80 B | — |
| 16.5 | **内核堆不可压缩** | `kernel/heap.c:6-12,104-140`（first-fit + 相邻合并） | 长期混合大小的分配（pipe 2 KiB、`argbuf = argc×256`、文件缓存）碎片化后，`kmalloc` 可能失败；只合并、不搬迁 | 当前规模可接受；压力测试里关注 `free` 的 peak/used |
| 16.6 | ~~栈只能翻倍增长，且与堆争窗口~~ **已删（2026-12-02）** | `kernel/process.c`（`process_stack_grow()`/`plat_window_grow_reserve()` 已删除） | 2026-11-28（`60cee31`）起 reserve 全为 0，增长在栈区端口上已只会拒绝；这次把死代码清掉，x86/QEMU 上“窗口有富余就翻倍”的路径也不再有。栈大小 = 默认值或 `TOS_STACK()` 声明，溢出打印“declare TOS_STACK() for the depth you need”并杀任务 | 保持；`/proc/stack` 的说明同步改为“default N KiB, or what the image asks” |
| 16.7 | **用户堆峰值不归还** | `user/heap.c:10-16` | `free` 合并后复用，但 brk 只增；一次性大分配永久抬高水位（空间仍可复用） | 设计如此；若需要可加“顶部整块回缩”，收益有限 |
| 16.8 | **控制台输出会丢字节** | `kernel/console.c:102`（trylock 失败整块丢）、`drivers/usb/rp2350/usb_cdc.c:603`（环满丢） | 长输出在 SMP 竞争或 USB 单核下不完整；#46 是后者 | #46 用 USB kthread 修；UART 路径的丢弃是刻意的 |
| 16.9 | 行输入 255 字符、raw 队列 512 B | `kernel/tty.h:23`、`kernel/tty.c:145` | 超长粘贴/命令行截断；`xfer` 有流控所以不受影响 | 记录即可 |
| 16.10 | 不 wait 的子进程退出码最多记 8 个 | `kernel/process.c:42`（`LAG_MAX 8`） | 父进程连续 spawn 超过 8 个不 wait，最早的退出码丢失 | 记录；需要时按需调大 |
| 16.11 | `uptime` 32 位毫秒 | `board/*/platform.c` 的 `plat_uptime_ms`、`kernel/syscall.c:577` | 连续运行 49.7 天回绕；`uptime` 和 `ps` 的 `cpu%`（用 age 算）都会出错 | 若要长跑，改 64 位（syscall 返回仍 32 位的话另开 API） |
| 16.12 | 文件位置/大小 32 位 | `user/lib.h:169`（`lseek(int off)`）、`include/tos_abi.h:22`（`size uint32_t`） | 单文件 >2 GiB 不能 seek，>4 GiB 大小溢出；与 FAT32 上限一致 | 若将来上 FAT/大文件再改 ABI |
| 16.13 | littlefs 只增不缩 | `kernel/ramdisk.c` 的 `lfs_fs_grow` 路径 | 分区/镜像只能向大改；缩小要重刷 | 记录 |
| 16.14 | 固定容量：`PIPE_SIZE` 2 KiB、mailbox 4 条、`MAX_PROCS` 16/18 | `kernel/pipe.h:33`、`kernel/mailbox.c:18`、`kernel/process.c:35` | 满了会阻塞/返回错误，属于显式行为 | 不需要改 |
| 16.15 | ~~csc 的 native 表没有 `yield`/`poll`~~ **已加（2026-11-23）** | csc 表新增 `yield()` / `ready(fd)`；rvm 与 rcc 三个后端都实现 | `yield` 不再按 tick 量化；`ready` 是非阻塞 poll，事件循环可以只 step 就绪的 fd | 见 `files/tests/ready.c`；完整 `poll(fds,n,timeout)` 仍未暴露（csc 没有结构体指针） |
| 16.16 | **内核 flash 占用：board 层内联膨胀**（2026-11-25 立项） | `board/rp2350-generic/platform.c` 单 TU：`-O2` 78.6 KiB、只给 10 个冷打印函数加 `noinline` 后 19.1 KiB、`-Oz` 9.3 KiB；`-fsave-optimization-record` 显示 `diag_*`+`early_*` 被内联 171 次 | 该 TU 占 RP2350 内核镜像 47 %（`rpi-pico2-smp` 179.7 KiB、ATK SMP 185.9 KiB），其中约 64 KiB 是复制出来的冷代码 | 专项研究见 [#56](https://github.com/yafengabc/TinyOS/issues/56)：P1 冷路径 `noinline`（RAMFUNC 只 noinline 不加 cold）→ P2 扫其它 TU → P3 再谈逐文件 `-Os`；判据与测试矩阵写在 issue 里 |
| 2026-11-25 已落地一部分：`[target] opt` 旋钮（`TOS_OPT` > config > target > `-O2`），`esp32c3-generic` 默认 `-Oz`（板级 5 轮 A/B 无退化，app 100.7 → 81.6 KiB，C3 accept 42/42）。M33 的 `-Oz` 与 P1 仍未做 |

## 17. x86 镜像超出 300 KiB（2026-11-25，pre-existing）

**已解决（2026-11-26，`fc20ca6`）**：PC 镜像的 littlefs 从 75 块/300 KiB
增到 113 块/452 KiB（`ramdisk_sectors` 904、`PLAT_LFS_BLOCKS` 113），
18 个目标全部可构建；x86 在 QEMU 里起机并通过 smoke。下面的原始记录保留。

`go run ./cmd/tos build all` 现在是 **17/18**：`x86` 在 `MKFS` 阶段报
`lfs.c:691: No more free space`（`image already at the 307200-byte partition`）。
在**未含本次 RP2040 改动**的 HEAD 上同样失败，所以不是这次引入的；`docs/CI.md` §8
写过这个失败模式（"精简该目标的用户程序或扩大分区"）。

怀疑与 2026-11-25 落地的控制台短写/`write_all` 改动（`1a5f3e3`，每个用户程序多几
十字节）叠加后刚好压过 300 KiB，但没做 bisect。处理选项：
① 把 x86 的 `ramdisk_sectors` 从 600 提到 800（+100 KiB，PC 上不心疼）；
② 或从 x86 的默认程序表里去掉 `coremark`/`pio` 之类的大件；
③ 或先只记录，等下次动 x86 时一起处理。

## 18. exp/thread-sched：rv32 QEMU 上 `threadbench` 挂起（2026-11-25，pre-existing）

在 `exp/thread-sched` 上用临时的 `kthreads = true` 配置构建 `rv32`，`threadbench`
在 QEMU 上没有任何输出、也不返回提示符（等 22 s）；同一镜像里 `hello`、`kthreadtest`
正常，`kthreadtest` 的 488 次兄弟切换/0 次保护重编程也通过。用 **2ec7d57（S1）**
的 worktree 跑同一配置，`threadbench` 同样挂起，所以不是 S3a 引入的。

- 影响：只有这个基准程序在 rv32 QEMU 上；ARM QEMU（`configs/arm-kthreads.conf`）上
  `threadbench` 正常，`kthreadtest` 在 rv32/arm 都正常。
- 没做的事：没有 bisect，也没在真机上复现；C3 kthreads 镜像需要板。
- 处理方向：先用 `-d int`/`gdb` 看是卡在 `sched_pick` 还是用户循环；如果只是 TCG 太慢，
  把 `ITERS` 调小或加一个 `threadbench small` 入口。

## 19. S4：USB 泵线程的 Pico 2 RV32 板测（2026-11-25，UP + SMP 已跑）

§21 的每核 trap 状态已修，SMP 镜像可直接用。代码在 `exp/thread-sched`
（见 `docs/THREAD-MODEL.md` §2f）。镜像：

```sh
go run ./cmd/tos build -config configs/rpi-pico2-rv32-usbpump.conf
# build/tinyos-rpi-pico2-rv32-smp.uf2
```

默认镜像不启用 `usb_pump`，行为与今天一致（tick 返回用户态时 poll）。

1. 启动先看 UART0 与枚举（CDC 出现前 UART0 先说话，避免把"主机还没枚举"当成死机）：

   ```sh
   python scripts/rp2350/pump_repro.py --uf2 build/tinyos-rpi-pico2-rv32-smp.uf2 \
       --uart-port COM19 --watch 40 --log build/pump-repro.log
   ```

   期望：UART0 走完全部阶段，`[usb] pump thread pid N on cpu 0` 出现一次，
   CDC（2e8a:000a）出现并应答 shell。SMP 启动时这行可能被另一核的控制台输出
   竞争吞掉（`kprintf` 是 trylock），以 `/proc/ktask` 里是否有 `usbpump` 为准。

2. CDC 上：
   - `cat /proc/ktask`：应有一行 `usbpump`，size 6144，used/hw 是真实高水位
     （S0 的测量点；这个数字决定以后要不要把池缩小到 4 KiB 或分池）。
   - `ps`：**ktask 不会出现在 ps 里**——`kernel/process.c` 明确跳过 `p->is_ktask`
     （2026-11-09 起就是如此），所以这里看不到 `usbpump` 属正常；泵的栈高水位看
     `/proc/ktask`。
   - `cat readme.txt`、`ls /bin`：短写路径。
   - 一个 ~21 KiB 文件 `cat`：CDC 收到的字节数等于 `wc` 的 bytes+lines，两轮逐字节
     一致（§5c 的判据）。
   - `crash`：UART0 与 CDC 都会收到 dump（Pico 2 RV32 实测两路 102 B 完全一致、
     D/H=0），shell 继续；只有 RP2040 的 M0+ 路径才是“只走 UART0”。
   - `smpbench`：两个 hart 都跑满；泵固定在 core 0，core 1 的吞吐不应被拖。
     （UP 镜像只有 1 个 hart，本轮 UP 基线上该行不适用。）
   - `heartbeat` / `uptime`：tick 仍 1000 Hz。
3. 回退：用默认配置重建（`go run ./cmd/tos build -target rpi-pico2-rv32-smp`），
   确认 `[usb] pump thread` 不出现、控制器仍由旧钩子轮询。

2026-11-25 UP 基线实测（Pico 2 RV32 UP，UART0 COM19 / CDC COM27）：泵线程 `pid 1 on
cpu 0`；`/proc/ktask` 为 `0 6144 652 652 usbpump`；`/bin/rcc` 23 000 B 经 CDC
两轮均 23 138 B、逐字节一致；`heartbeat` 6/6；回退镜像无 `[usb] pump thread`。
§21 随后由 `0cdb250` 修复，SMP 镜像的同一清单待补测。

2026-11-25 SMP 实测（`0cdb250` 后，rpi-pico2-rv32-smp）：`cpus=2`、CDC 0.28 s
出现并应答；`/proc/ktask` 仍为 `0 6144 652 652 usbpump`；`/bin/rcc` 两轮均
23 138 B、完全一致；`crash` UART0/CDC 各 101–102 B、D/H=0，shell 继续；
`smpbench` 1.89x（single 205 ms，dual 216+204 ms）；`heartbeat` 6/6。**启动那行
3/3 次都没有出现**，但泵由 `/proc/ktask` 的 used=652（栈确实跑过）与 CDC 在
`g_idle_poll=NULL` 下仍正常确认，判为启动期控制台竞争丢行，不是泵没起。
回退镜像（默认 `-target rpi-pico2-rv32-smp`）无泵行、`/proc/ktask` 不存在。

结果写 `docs/acceptance/`，注明板子、端口、镜像与 `cat /proc/ktask` 的 used/hw。

## 20. 用户态 malloc/free 不是线程安全的（2026-11-25，**已解决**）

**已解决（2026-11-25，本提交）**：`SYS_MUTEX_TRY`(54) / `SYS_MUTEX_UNLOCK`(55)。
test-and-set 在内核里做——用户态在 M0+ 和 C3 上没有原子指令，单核上也是 trap
（中断已屏蔽）才排除抢占——SMP 用一把内核 guard 自旋锁串行化，解锁在 guard 的
release 屏障里写 0。`user/heap.c` 只在 `TOS_KTHREADS` 下取这把锁，等待时 `yield()`；
非线程程序一条指令都不多。`abi/syscalls.csv` 与 `goc32/abi/syscalls.snapshot.csv`
同步。

回归：4 线程 × 200 次 × 2 块（写反向校验和），rv32 / rv32smp / arm 各 10 次全过
（此前 rv32 10 次失败 2 次、rv32smp 1 次）。已知代价：线程程序每次 malloc/free
两次系统调用。

**阻塞式随后也做了**：`SYS_MUTEX_LOCK`(56) 在字被占时进入 `ST_WAIT_MUTEX` 睡眠，
解锁把所有权直接交给第一个等待者；线程死亡时把持有的字交出去（fault 在 malloc 里
不会卡死同进程其他线程）。`ps` 会显示 `mutex` 状态。细节见
`docs/THREAD-MODEL.md` §2k。

下面是当时的分析，保留作记录。

`user/heap.c` 的自由链表属于整个进程，而线程共享窗口。`kthreadtest` 的压力用例
（4 个线程各 200 次 malloc/free，两个块上写反向校验和）在 QEMU 上暴露了它：

- rv32（单核）10 次运行失败 2 次：一次内核打出
  `[pid 1171] thread stack overflow ... killing`——堆里的块被发两次，写坏了相邻的
  线程栈；`kthreadtest: FAIL concurrent malloc/free keeps every block intact`。
- rv32smp（两核）10 次运行失败 1 次：
  `[pid 1636] store access fault at 0x80100514 (address 0x5352515c)`——块头/指针已经
  不可用。
- arm（单核）10 次全过，说明这是**概率**窗口，不是只在 SMP 上才有。

失败率不定，所以这条用例没有留在默认 `kthreadtest` 里；`heap.c` 的注释本来就写着
"Not thread-safe"。`thread_create()` 自己也会 malloc（栈 + start record），因此
"线程里不要 malloc" 不是可接受的契约。

修法选项：

1. **内核辅助的 mutex**（推荐）：`SYS_MUTEX_TRY` / `SYS_MUTEX_UNLOCK`，在系统调用里
   对用户提供的锁字做 test-and-set（内核用 `proc_lock` 或一把专用自旋锁串行化两核），
   用户在 0 返回时 `yield()`。M0+ 与 C3 没有原子指令，这是唯一不依赖目标原子扩展的
   做法；代价是 `TOS_KTHREADS` 程序每次 malloc/free 多一次系统调用（非线程程序不受
   影响，因为锁只在 `#ifdef TOS_KTHREADS` 下编译）。解锁需要 release 语义（内核里
   加屏障）。
2. **每线程堆**：线程只用自己的 free list，`TOS_HEAP` 的区域要切分，跨线程 free 需要
   归还给所有者；语义更复杂，但 malloc 不付系统调用。
3. 不修、写进契约：不能接受，`thread_create` 本身就在 malloc。

已排除的快速方案：`__atomic_exchange_n` 加锁在 RP2040（M0+）和 ESP32-C3 上链接失败
（`undefined symbol: __atomic_exchange_4` / `__atomic_store_4`），这两个目标没有 A
扩展；所以不能只改 `user/heap.c`。

S4 的 USB 泵线程不经过用户堆，所以不阻塞板测；但 S5/合回 main 之前必须在这条上给出
结论。

## 21. ktask 的 trap 标志是全局的：SMP 上会串核（2026-11-25，**已解决**）

**已解决（2026-11-25，本提交）**：`ktask_running` 变成每核的
`ktask_cpu[MAX_CPUS]`，由 `mscratch` 指向（布局 0 = flag，4/8 = trap 入口的
t1/t2 暂存），`process_ktask_trap_init()` 在 `plat_init()` 和每个次核启动时设置；
`ktask_entry_sp` 也改成每核数组，start.S 的 bootstrap stub 用 mhartid 索引。
trap 入口不再需要第二个 scratch 寄存器，也不需要 mhartid。

回归：`configs/rv32smp-ktasktest.conf`（ktask 在 CPU 0、shell 在 CPU 1）启动正常，
`[ktest] ktask ran 5 sleeps + yield, cpu_bad=0`，`/proc/ktask` 显示 `656/656 ktest`，
不再 panic。泵镜像已切回 `rpi-pico2-rv32-smp`。下面是当时的分析，保留作记录。

`kernel/process.c` 的 `ktask_running`/`ktask_entry_sp` 是全局变量；`arch/rv32/start.S`
的 `TRAP_ENTRY` 用 `ktask_running` 决定“这个帧放哪个栈、要不要切内核栈”，因为
`mret` 会把 `mstatus.MPP` 强制写成 U，不能靠 MPP 区分 ktask 和用户任务。

复现：把 `configs/rv32-ktasktest.conf` 的 target 临时改成 `rv32smp` 并启动一个
ktask。CPU 0 跑 ktask 把全局置 1；CPU 1 上的 shell 一进 trap 就看见 1，走 M 路径，
帧落错栈，`process_tick()` 的 `kstack_check()` 立刻 panic：

```
kernel stack out of bounds: sp=800ffd40
```

影响：S4 的 USB 泵是 ktask，`rpi-pico2-rv32-smp` 上一旦泵被调度就会 panic。
**修好前泵只在单核镜像上测**：`configs/rpi-pico2-rv32-usbpump.conf` 已改为
`rpi-pico2-rv32`（UP）。WiFi 的 ktask 在 C3 是单核，不受影响。§19 的 SMP 项先别跑。

修法（需要改 trap 入口，单独做，配 QEMU + 板测）：

1. `ktask_running`/`ktask_entry_sp` 改成每核数组，start.S 用 `mhartid` 索引。
   难点是 trap 入口只有一个 scratch（`mscratch` 存 t0），读 mhartid 要第二个寄存器。
   可选：
   - 用 `sscratch` 存每核指针——C3 与 Hazard3 没有 S-mode，不能依赖；
   - 在入口用 sp 下面的 8 字节临时保存（用户 sp 正好在栈底时会覆盖 canary，
     极端但真实存在）；
   - 让 `mscratch` 常驻指向一个每核结构（flag + scratch），入口用 `csrrw` 交换、
     建帧后恢复；
   - 换一种不经过 `mret` 的 ktask 返回路径，让 MPP 保持 M，彻底去掉 flag——
     改动最大，但最干净。
2. 验收：`rv32smp` + ktask selftest 不再 panic；泵在 `rpi-pico2-rv32-smp` 上跑完
   §19 的全部项；UP 镜像不回归。

SMP 的回归用例是 `configs/rv32smp-ktasktest.conf`；泵的板测用
`configs/rpi-pico2-rv32-usbpump.conf`（`rpi-pico2-rv32-smp`）。

## 22. M33 / RP2040 的线程矩阵待跑（2026-11-25）

**状态（2026-11-26）**：E3 已把 ARM 内核线程做成可用的执行上下文（特权 Thread mode +
每线程 PSP 栈，`238d381`），泵镜像为 `configs/rpi-pico2-usbpump.conf`。

- **M33（Pico 2 ARM）**：板侧已复验（2026-11-26），证据与结果在
  `docs/acceptance/2026-11-26-e3-usbpump-m33-09da1cd.md`
  （`/proc/ktask 4096 248 248 usbpump`、三个退出探针、smpbench 2.00x、
  threadbench 57%、26,502 B rcc 两轮一致、crash ×5）。
- **RV32（Pico 2 Hazard3）**：还没验，板侧回头补。RV32 的泵镜像在
  `configs/rpi-pico2-rv32-usbpump.conf`，`/proc/ktask` 里看 `usbpump` 的 size/used。
- **RP2040**：泵已迁到内核线程（`fc70612`），真机按下面的清单跑。**默认行为**是
  “泵线程是唯一 owner，创建失败直接 panic”——这样板测看到的是失败，不是被
  遮住的假象。`usb_pump_fallback = true` 是**补充状态**（可选）：泵启动失败时
  改用 tick/idle 轮询，控制台继续工作；它不是第二个泵，只在创建失败后进入。
  回退状态没有板测，也没有一个干净的“制造失败”钩子；真要发布那种镜像时，
  用 `scripts/rp2040/accept.py` 跑一块板并把结果写卡。

S4 的 USB 泵是 ktask，**只在 RV32**（`__riscv`）：M33（Pico 2 ARM / ATK）和
RP2040 不跑泵，也不需要跑 §19。但 S1–S3b、用户线程库（join 归还栈、`kmutex`、
堆锁）和线程栈守卫是共享代码，需要在 M-profile 上复验。本机只有 ESP32-C3
（COM4），没有这两类板；QEMU 的 `arm` 目标是 mps2-an385（Cortex-M3），只能算
M-profile 代理，不是 M33。

已备好并构建通过的镜像：

- `configs/rpi-pico-kthreads.conf`（RP2040 M0+ UP）
- `configs/rpi-pico-smp-kthreads.conf`（RP2040 SMP）
- `configs/rpi-pico2-smp-kthreads.conf`（Pico 2 M33 SMP）
- `configs/atk-dnr2350am-smp-kthreads.conf` 与
  `configs/atk-dnr2350am-rv32-smp-kthreads.conf`：修掉过时的 target 名
  （`rp2350smp`/`rp2350rvsmp` 已不存在）

板侧步骤（用板自己的 CDC 控制台）：

1. 刷对应 UF2。
2. `kthreadtest`：create/join、200 次循环、cwd、阻塞 mutex（`ps` 里 `mutex`）、
   持有者 fault、并发 malloc/free、线程栈溢出。**RP2040 与 M33 都重点看溢出用例**：
   线程栈在组的数据区，MPU 抓不到，只有软件 canary 能发现；期望打印
   `thread stack overflow ... killing`，`join` 得到 139。
3. `threadbench`。
4. `ps`：睡眠线程应有 `thrN` 行，`stk/sz` 的分母是 4，分子是它自己的用量。
5. 结果写 `docs/acceptance/`（板、端口、镜像、commit）。

期望：`kthreadtest: all ok (0 failure(s))`；RP2040（无 MPU/无原子）与 M33（MPU+
原子）都通过；M33 SMP 还要确认两个核都能跑线程（`cpu` 列变化）。

**板级行的跟踪（2026-11-26）**：上面需要板子的项已拆成独立 issue，一项一项关闭——
#60–#63（RP2350 四个镜像的 T4）、#64–#65（RP2040 两个镜像的 T4）、
#66–#67（RP2040 的 T3：accept + kthreadtest + `/proc/ktask`）、
#69（RP2350 RV32 板上工具链）、#70（ATK 四镜像，非门槛）、
#71（Pico 2 冷启动的 USB 重连取舍）。线程探针的清单仍以本节为准。

## 23. `tostest emu|emutest|bench` 指向退役的 C 模拟器（2026-11-26）**已解决**

**已解决（2026-11-26）**：三个入口都改到仓内的 Go `rv32emu/`，`emutest` 也重新
成了判据。改动：

- `findEmu()` 找 `build/rv32emu(.exe)`；`emu build` 在 `rv32emu/` 里
  `go build -trimpath -o build/rv32emu(.exe) .`，与 release 的
  `dist/tools/rv32emu` 同一个二进制。
- `startEmulator()` 去掉 `-clk wall`（Go 版没有这个开关，它按 APB 周期计时），
  仍是 `-elf <kernel> -ramdisk <ramdisk>`：这是 `-flashimg` 之外的第二种入口，
  emutest 用它拿到干净的 littlefs 镜像。
- `emutest` 的期望按当前 C3 镜像重写，并且**漏一条就失败**（以前只打印 WARN，
  退出码照样是 0，所以清单烂了很久没人发现）。新增两条不变式：
  `KERNEL PANIC`/`System halted`/`[bus] unmapped` 任一出现即失败。
- `reboot` 检查挪到进程表填满之前：`reboot` 本身是 /bin 程序，表满时根本启动
  不了——旧清单最后的 "reboot observed=false" 就是这么来的，不是模拟器不支持。

顺带修掉两个真问题：

1. **内核**：`exec` 在进程表满但线程槽还有空时走 `proc_retire()`，而那条线程
   `p->proc == NULL`，`proc_retire()` 无条件关 12 个描述符 → `proc_fd_table()`
   返回 NULL，`fd_slot()` 对 NULL 表做下标。C3 模拟器上表现为
   `exec: process or thread table full` 之后 11 行 `[bus] unmapped read @0x18..`。
   现在 `fd_slot()` 对没有进程表的线程返回 NULL，`proc_retire()` 只对主线程关
   描述符；emutest 的 `[bus] unmapped` 不变式会盯住这个回归。
2. **测试**：`script` 那条以前一直在**当时的默认 shell（msh）**里
   `source etc/demo.sh`，而 msh 不支持 if/while/`$(...)`，于是每行都被当成程序
   执行（`exec: '/bin/if' not found`）。脚本语言在 `/bin/sh` 里，夹具本身没
   问题；当时改成跑 `sh etc/demo.sh`。现在 msh 已冻结、sh 是内核启动的 shell，
   这条不会再出现。

仍然存在的覆盖缺口（不是回归，记在这里免得下次又以为是）：

- **Python**：`py` 在 `defaultUserExclude` 里，任何镜像都不带，所以原来的
  `py demo.py` / `py pytest.py` 检查删掉了。要恢复得先决定解释器进不进镜像。
- **窗口耗尽**：C3 是 `max_procs = 8`，shell + 7 个 `hold` 就把进程表填满，
  先撞到的是进程表而不是窗口分配器，所以 `largest free block is 0 KiB` 这条在
  C3 上到不了。现在断言的是 `process or thread table full`；窗口耗尽的路径要
  一个有 10+ 窗口的目标才测得到。
- **栈增长**：C3 默认栈 4 KiB、窗口只留一步增长，`deep 6` 必死（`deep.c` 的注释
  早就这么写）。检查改成 `deep 3`（4→8 KiB 后存活、journal 完整），
  `deep 6 0 8` 则断言 "malloc stopped" + "stack overflow ... killing"。

现在的证据：`tostest emutest` → `EMU TEST OK (boot 89 ms, reboot 146 ms,
0 missing)`；`emu test` → `SMOKE TEST OK`。同一棵树刷 C3 真机（COM4）：
`accept.py` 42/42、`soak.py` 20 轮 0 error（卡
`2026-11-26-c3-real-board-646e92d.md`）。

顺带：`scripts/esp-c3/soak.py` 的循环里也有 `py demo.py`，同样假设镜像带解释器，
第一次上板就报了 3 个 `exec: '/bin/py' not found`。现在先看 `ls /bin`，没有 `py`
就不排这条（日志里写 `py=False`）。

## 24. rv32 QEMU：`wheap` 在 `a004448` 之后挂死（2026-11-26）

同一份 `build/kernel-rv32.elf`，只切换 `kernel/syscall.c` 做 A/B：

- `a004448`（超长路径改为拒绝）：`wheap` 无任何输出，15 s 不回提示符；
  `python scripts/soak.py --targets rv32` 因此整轮失败——`wheap` 是 cycle 里第一条
  批量命令，它一挂，后面 27 条命令全部被吞（`piperace ok 0/3`、`protection faults 0`、
  `deep ran 1/3` 都是这个原因，不是各自的问题）。
- `a004448^`（旧 resolver）：`wheap: 12 KiB declared, 12 KiB taken, pattern intact`，
  提示符正常返回。

所以不是 RP2350 默认 features 那一轮引入的：改动文件里没有 rv32 路径，而且回退一个
文件就恢复。`rv32smp` 与 `arm` 的同一轮 soak 都通过，说明是 rv32 单目标特有的路径。

与 §18 不是同一件事：§18 是 `threadbench` 在 **kthreads 配置**下挂，这里 `wheap` 在
默认配置下挂。

没做的事：没看 `wheap` 具体用了哪些路径 syscall、没确认 `resolve_path()` 返回 -1 之后
哪个调用点进了死循环。`a004448` 的提交说明里写 soak 3/3，与这里矛盾，先怀疑两边
镜像/工具链差异，但 A/B 在同一台机器上是稳定的。

**复测（2026-11-26，`4614b4c` + 当前工具链）**：不复现。

```text
tos> wheap
wheap: 12 KiB declared, 12 KiB taken, pattern intact
tos>
python scripts/soak.py --cycles 3 --targets rv32
rv32     PASS  tasks      20054016     19584  (3 cycles)
```

同一份 `kernel/syscall.c`（只改 `resolve_path`/`path_segments` 的返回值）在干净的
`build/kernel-rv32.elf` 上跑 `wheap` 与 soak 都通过，所以原 A/B 很可能跑在未重新链接的
旧镜像或另一棵树上。板侧若能给出当时 `build/build-config.txt` 与镜像的 sha256，
可以再对一次；在那之前本条按“未复现”记录，不加代码改动。

**板侧复核（2026-11-26，`2a9a69a`）**：不复现。`wheap` 正常返回
`12 KiB declared, 12 KiB taken, pattern intact`，`soak.py --cycles 3 --targets rv32`
3/3 PASS。本机早先那次 A/B 的 soak 跑了 8:48，本轮串行只用了 1:27。原因不是 A/B 里的
`syscall.c`，而是时序：被测镜像的 `build/build-config.txt` 是
`opt -O2 (kernel)`（现在另有 `user_opt` 一行），QEMU TCG 解释执行 -Oz 的用户程序本来就慢，
而 `soak.py` 给每条命令只有 15 s（`--commandwait-ms` 默认 15000）。那次又同时跑着
板测的 dd/heartbeat/reboot，`wheap` 的长输出越过窗口后，后面 27 条命令全被串进同一段
输出，于是整轮被判失败。这是**测试超时假象**，不是内核 bug，也不是 `a004448` 的回归。
按"未复现"结案，不加代码改动；证据在 `docs/acceptance/2026-11-26-issue46-thread-matrix-pico2-2a9a69a.md`。

## 25. B-6b：`remote_ep` 的真实 lower（LP / C6 companion）等硬件（2026-11-26）

`docs/ARCHITECTURE-NEXT.md` 的 C7 已经把 `remote_ep_send/recv/poll`、
`link_state(ep)`、`last_rx_tick`、`remote_ep_irq()` 与容量参数 `remote_ep_caps()`
的形状冻结，mock + QEMU 那一半是 B-6a。**B-6b 是另一半：LP 与 C6 companion 各实现
一份真实 lower**，需要那块硬件或对应的 companion 端，目前没有对象可接，所以
`remote_ep_poll`/`remote_ep_irq` 仍只由 selftest 驱动。

这一项原来挂在 issue #2 的 Phase 表里；#2 在 2026-11-26 关闭（索引已过期：目标数
从 12 变 18、Phase A/B 全部收口），B-6b 是唯一没有收口的条目，迁到这里。硬件到位
时单独开 issue，**实现时不要改 C7 的契约形状**。

## 26. M33 的 `-Oz` 内核起不来（2026-11-27，**已修复** `83d9b0e`）

`TOS_OPT=-Oz` 构建 `atk-dnr2350am-smp` / `atk-dnr2350am` 后，UART0 输出到
`[D] cpu0` 和 `TinyOS/RP2350 ...` 就反复重启（M33 UP/SMP 都是），没有 `[E] usb`、
没有 CDC、没有 shell；RV32 的 `-Oz` 能走到 `[U] usb hw=1 cfg=1` 和 banner，随后静默。
`-O2` 同镜像正常。`-Os` 也一样，不是 `-Oz` 特有。

**根因**：`rp2350_flash_detect_jedec()` 里的 `uint8_t tx[5] = {0x9f,...}` 在
`-Os/-Oz` 下被 clang 提升成 flash 里的 `.L__const.rp2350_flash_detect_jedec.tx`。
这个函数在 `[B]` 之后、XIP 关闭的窗口里执行 QMI direct-mode 交换，`tx[i]` 一读
flash 就 fault/复位；`-O2` 把数组放栈上，所以只有 size 级别出事。`wdt_enable()`
空操作对照仍然复位，排除了看门狗。

**修复**（`83d9b0e`）：两个 RP2350 端口都不再用数组，直接写立即数
`i == 0u ? 0x9fu : 0x00u`。验证：ATK 上 M33 `-Oz`/`-Os` 和 RV32 `-Oz` 都能进
shell；O2 不变（CoreMark 478、smpbench 37–38 ms / 2.00x）。

**性能测量注意**：`TOS_OPT` 同时作用于内核和用户程序（`internal/build`
的 `ccFlags()`），所以“O2 内核 vs Oz 内核”的 CoreMark 对比里，CoreMark 自己
也被换了 `-O2`/`-Oz`。隔离实验：O2 内核 + Oz CoreMark = 290 iter/s，Oz 内核 +
Oz CoreMark = 289；Oz 内核 + O2 CoreMark = 477，O2 内核 + O2 CoreMark = 478。
即分数差几乎全部来自 CoreMark 的编译等级，不是内核。要量内核本身，需要把
用户程序固定在同一优化等级（或给 build 加独立的 user opt 旋钮，尚未做）。

证据与命令：`docs/acceptance/2026-11-27-kernel-opt-o2-vs-oz-9518609.md`；原始启动
日志 `build/opt/Oz/boot6s.raw`、`build/opt/Oz-up/boot8s.raw`、
`build/opt/Oz-rv32/boot15s.raw`、`build/fix/Oz/boot8s.raw`（本地）。和 #56 的
P1/P2 是两条线：P1 是 `-O2` 冷路径内联膨胀，这里是 `-Oz` 的 XIP-off 常量读。

**决定（2026-11-27）**：RP2350 的八个硬件目标默认 `opt = -Os` + `user_opt = -O2`。隔离测量（三版内核的用户程序逐字节相同）：CoreMark O2/Os/Oz = 478/487/476，smpbench 三轮均值 1.95/2.02/1.87——`-Os` 比 `-O2` 小 30%、单线程快 1.9%、SMP 最好；`-Oz` 体积再小 12 KiB，但 SMP 扩展性掉到 1.85–1.90。C3 保持 `-Oz`；QEMU 目标保持 `-O2`；`rp2350-generic` 与 `rp2350rv-generic` 两个芯片基线仍 `-O2`（bring-up 用）。证据：`docs/acceptance/2026-11-27-user-opt-knob-a626381.md` 的板测一节。


## 27. RP2350 tick 的 64 位取模：`-Oz` SMP 损失的根因（2026-11-27）**已修** `809774c`

`board/rp2350*-generic/platform.c` 的 tick 用 `g_ticks % {10,50,500,1000}` 做
看门狗、`[U] cfg` 跟踪、1 Hz LED 和 BOOTSEL 串口逃生，而 `g_ticks` 是 `uint64_t`。
`-O2` / `-Os` 把它强度削减成乘法，`-Oz` 不削减，生成 `__aeabi_uldivmod`
（RV32 是 `__umoddi3`）调用：一个 tick 四次，每次约 3k 周期，150 MHz 下约 12.5k
周期 = 83 µs。只有 core0 执行这一段（core1 在 `[U] cfg` 之前就返回），所以表现
是“只有 core0 慢”，与调度器、tick 频率、USB 泵都无关——之前那些排除实验
（无 pump、屏蔽 USB IRQ）之所以全部无效，是因为它们都没碰到这里。

**修法**：tick 里从 `(uint32_t)g_ticks` 取节拍。周期最大 1000 tick，截断只在
49.7 天回绕时改变相位，且 `plat_timer_init()` 每次启动清零 `g_ticks`。RV32 板同改。

**板侧测量**（ATK M33 SMP，DWT）：core0 tick 体 12,508 → **219 周期**，
core0 worker 12M 迭代 400 → **353 ms**（与 core1 相同），smpbench 1.87 → **2.01**。

**影响**：`-Os` 不受影响（本就强度削减，smpbench 2.02），所以八个 RP2350 硬件
目标默认 `-Os` 的决定不变。`#73` 里 `-Oz` 的 1.85–1.90x 是带着这个 bug 测的，
若要重新评估 `-Oz`，必须用本修复后的镜像重跑，不能引用旧数。证据：
`docs/acceptance/2026-11-27-tick-32bit-cadence-809774c.md`。

## 28. `board/rpi-pico2` 的 8 MiB 是克隆板，官方 Pico 2 只有 4 MB（2026-11-27）

`board/rpi-pico2/board.conf` 写 `flash_bytes = 8m`，注释也说 “The Pico 2 carries a
W25Q64”。这是**克隆板**的事实：本端口开发时用的是一块 RP2350A 克隆板，焊 W25Q64
（8 MiB），历史验收卡也都写着“Pico 2 克隆板（RP2350A，8 MiB W25Q64）”。
Raspberry Pi 官方的 Pico 2 焊的是 W25Q32，**4 MB**，与 ATK 相同。

影响面很小：`flash_bytes` 只作为 littlefs 上限（`TOS_FLASH_BYTES`）和构建期
“镜像是否超过分区”的校验，不进 UF2 打包；而 `plat_lfs_blocks()` 只向下自适应
（探测值小于配置值就用探测值），所以同一张 `rpi-pico2` 镜像刷 4 MB 板会得到
`df` 3,670,016，和在 ATK 上实测一致，不会越界。

**因此 4 MB 的官方板不需要单独 target**，但要清楚两件事：① 它拿不到克隆板的 8 MiB
余量；② 板级外设仍是 Pico 2 的 pinout（GP25 LED 高电平、无用户键、无 panel、无 TF），
这一点在 ATK 上代跑镜像覆盖不到。官方 4 MB 板尚未实测，`board.conf` 的 `8m`
仍按克隆板保留（改成 4m 会让克隆板少用 4 MiB，且要重跑一遍验收）。

补三条已核实的证据（2026-11-27）：ATK 与官方 Pico 2 用的是同一颗 4 MiB W25Q32
（JEDEC `EF 40 16`），克隆板的 W25Q64 才是不同的那一个；四张 Pico 2 UF2 的真实写入
范围是 `0x10000000..0x10100000`（1 MiB），4 MB 板余 3 MiB，`0x10ffff00` 的 256 B
是 RP2350-E10 的 ignore 块、ROM 不写；把 `flash_bytes` 临时改成 `4m` 构建，与 `8m`
的产物**逐字节相同**（`925328b1…`，2,097,664 B），因为该值只作 littlefs 上限和构建期
校验，不进镜像。所以“官方 Pico 2 的 4 MB 上能跑”在软件与 flash 条件上已经验证，
板上 `df` = 3,670,016 也印证 lfs 被裁到 4 MiB − 512 KiB。

## 29. RV32 Hazard3：低 64 KiB「可不保护」，`.rodata` 可写是页粒度（2026-11-27）

两条平台事实，来自 #78 / #79 的实测（Pico 2，`rpi-pico2-rv32-smp`，`d258735`）。
此前 `pmp_map.h` 与几份验收卡引用的 "OPEN-ITEMS 31.0" 指的就是本条。

### 29.1 低 64 KiB 对 U 态可读写，但**不需要**保护

```text
$ prot null            -> survived        # 读 0
$ prot dev 0x0         -> survived        # 写 0
$ prot dev 0x4000      -> survived
$ prot m               -> rom: [0] before=4026531840 after=4026531840 write ignored
```

`0xF0000000` 被写成 `0xDEADBEEF` 后读回仍是 `0xF0000000`：**bootrom ROM 物理上忽略
写入**。所以「U 态能写这一页」不会改坏任何东西，也不构成可利用的提权面——它是一块
只读存储器，只是没有 fault 而已。真正被拒的（`prot heap`/`prot stack`/UART0/未映射）
都照常 fault，说明保护本身是好的。

原因仍是 PMP 8..10 被 bootrom 硬连成 RWX 且写入是 no-op。可以用条目 0（编号更小，
优先级更高）把它盖成「无权限」，实测也有效（`prot null` 变成 `load access fault`），
但代价明确：

| 程序 | 窗口 | rung（无条目 0） | rung（有条目 0） |
|---|---|---|---|
| `prot` | 16 KiB | SPLIT，2 块 | SPLIT，2 块 |
| `threadbench` / `coremark` | 48 KiB | SPLIT，5 块 | SPLIT，4–5 块 |
| `rcc` | 112 KiB | **SPLIT，7 块（用满预算）** | **SNAP，4 块** |

即：为了拒绝访问一块本来也写不动的 ROM，`rcc` 这类大窗口程序要从 SPLIT 掉到 SNAP
（最多一个 grain 的 `.text` 变成可写）。**不值得，所以不启用条目 0**，代码保持现状。
若将来出现「低地址真的可写」的芯片，再按 `PMP_LOW_ENTRY` 的思路加，并重跑上表的 rung。

### 29.2 小程序写 `.rodata` 不 fault：4 KiB 页粒度，不是 IMAGE 降级

`prot rodata` 在小镜像上 survive，曾被怀疑是 `pmp_map()` 降级到了 `IMAGE`（整镜像
RWX，丢 RX）。实测否掉了这个猜测：

- 该窗口的 rung 是 **SPLIT**（`mode=0`），只用 2 个块、16 KiB，离降级很远；
- `prot` 的段布局是 `.text 0x0..0x1b2`、`.rodata 0x1c0..0x30b`、`.data 0x320..0x360`，
  **全落在第一个 4 KiB 页内**；一页只能有一种属性，含数据就是 RWX（`pmp_page_attrs`）。

反过来验证：给 `prot` 加一个 8 KiB 的 `const` 数组把 `.rodata` 撑到第二页后，
写 `.rodata` **立即 `store access fault`**。所以这是页粒度的必然结果，程序一旦大到
让 `.rodata` 独占页就正常。`pmp_map.h` 的注释（"that RWX page is the known
limitation"）说的就是这件事，不是 bug。

结论：`prot rodata` 在 RV32 上的结果取决于**程序大小与段布局**，不能当作「RX 失效」的
判据；要验证 RX，得用 `.rodata` 独立成页的镜像。

## 30. 合作线程在 software-guard 端口的 syscall 会被主线程守卫误杀（2026-11-28，pre-existing）

**2026-11-29：`co_create`/`thread.c` 已删除，这条随旧模型一起关闭。** 现在
的模型是 `thread_create()`（内核可见、独立栈）和无栈 `user/pt.h`；下面保留
的是当时的问题记录。

`thread.c` 的合作线程栈在程序的堆里，内核看不见。x86 和 RP2040 的
`plat_user_stack_guard()` 返回 1，`process_stack_guard()` 在每次 syscall 拿当前
`sp` 去比**主线程**的栈区；合作线程调用 `printf`/`poll` 时 `sp` 在堆里，于是被当成
主线程爆栈：

```
[pid 2] stack overflow (sp 0x00112fd0, stack 0x0011f000..0x00120000)
[pid 2] no room to grow it; killing
```

复现：`tos build -config configs/x86-threads.conf` 后跑 `threadtest`（worker 里有
`printf`）。用**未修改**的 `thread.c` 也一样，所以是既有问题，不是 2026-11-28 加的
线程守卫引入的。rv32/ARM 的 `plat_user_stack_guard()` 返回 0，`process_stack_guard`
对主线程直接放行，所以那边合作线程正常。

修法（未做）：让内核知道合作线程的栈区间——加一个注册 syscall（创建时登记
`base/top`，退出时注销），`process_stack_guard()` 命中任一区间就放行，越界仍按该
区间判断。这同时能把合作线程的守卫从“库内下次 yield 检查”升级为“syscall 时检查”，
但它是 ABI 变更（`abi/syscalls.csv` + goc32 快照），需要 C3 与板测。

**2026-11-28 处理（配置级放行）**：编译 `TOS_THREADS` 时，`process_stack_guard()`
对主线程直接放行（`thread_is_main(p)` 分支），合作线程的 syscall 不再被误杀；
kthread worker 不是主线程，检查保留。代价是该镜像失去主线程的 syscall 栈检查：
x86/RP2040 上这是唯一的栈边界，所以 `user/lib.h` 与 `configs/x86-threads.conf` 都
注明了“合作线程不推荐，新代码用 thread_create()”。x86-threads 下 `threadtest`
已通过（worker 的 `printf` 正常）。按进程注册栈区间的完整方案仍未做——只有将来
合作线程要在有软件守卫的板子上正式使用时才需要。

## 31. 栈区方案：每线程独立栈窗、删除 guard（2026-11-28，C3 原型 2 已实现）

设计见 [`STACK-AREA-DESIGN.md`](STACK-AREA-DESIGN.md)：线程栈（含主线程）从用户区
顶部向下分配，每栈一个 4/8/16 KiB 窗口，靠默认拒绝提供边界；栈区与数据区之间只
保留一个 4 KiB 空洞，删除所有 per-window guard。收益是每个带栈实体省 4 KiB、每任务
少一条 PMP/MPU 区域、堆与栈分离；代价是每个进程两个窗口、ARM landing 消失、
x86/RP2040 保留 canary 但只能尽力而为（大帧仍可跳进邻栈），且线程栈指针不再
能跨线程传递。

状态：**C3、RP2350、RP2040 的栈区都已实现**。C3 默认 42/42、kthreads 全过；
RP2350 四个 Pico 2 镜像在 `0218d2b` 上 T3 全过（accept 19/19、20/20、21/21、
22/22，kthreadtest 全部 all ok，free/stk 16384→32768→16384），两个 SMP 的
10 分钟 soak PASS（#83/#85）；M33 SMP 的 pending SVCall 修复见 §32。RP2040 在 `19ce517` 启用 16 KiB 栈区，canary 放在块内（无 MPU，尽力而为），
`PLAT_APP_MAX` 下移到 0x20040000。2026-11-29 复盘后改成：exec 先分配栈、
再分配数据窗（新窗口不能顶住栈区增长）；没有对齐要求的端口（RP2040/x86 平坦，C3/qemu-virt 的 TOR PMP，RP2350
M33 的 PMSAv8）`PLAT_WIN_ALIGN_BUDDY=0`，只按 grain 对齐（108 KiB 的
csc 窗口不再跳到 0x20020000 压住栈区；Hazard3 NAPOT 和 ARMv7-M MPU 仍用
buddy 保 W^X）。Hazard3 的 `PLAT_APP_GRAIN=4 KiB`，4K 程序不再被撑成 16K；
只有 `>32 KiB` 的窗口用 `PLAT_WIN_GRAIN_MAX` 回 buddy；PMP SNAP 用
`PLAT_PMP_SNAP_GRAIN=16 KiB`，栈区给 NAPOT 16 KiB 块，`stack_align=0`。
初值仍 16 KiB，16 KiB 栈临时长到 32 KiB、退出缩回。RP2040 在 `28c7eeb` 上
T3 已过（rpi-pico / rpi-pico-smp 均 30/30），T4 10 分钟 36 cycles PASS；
`killintos` console 交错本轮未复现但固件未修，另见 #93。x86 的栈区暂不打算开，
canary 留在旧布局。

## 32. M33 SMP：被杀线程遗留的 pending SVCall 落到下一个任务（2026-11-28 报，2026-11-29 修）

`rpi-pico2-smp` 上 `kthreadtest` 在“线程栈溢出只杀该线程”之后失败：新线程
在第一个 SVC 处异常（`psp` 仍在它自己的栈块内），cwd 两项 FAIL；有时前台
进程直接退出（`tos>` 返回）；调试镜像上还出现过无输出挂死。M33 单核、
Hazard3 单核/双核都通过。

### 真正根因

不是栈/帧被复用（那是第一版假设），而是 **pending SVCall**：

1. 任务执行 `svc` 时如果更高优先级的异常（tick）已经 pending，核心把
   SVCall 挂起，先取 tick；
2. 这个任务的栈刚刚溢出，tick 的异常入栈失败（MSTKERR，`cfsr=0x10`），
   升级成 MemManage，任务被杀；挂起的 SVCall 没有随任务消失；
3. `sched_switch()` 返回另一个帧后，异常返回时 SVCall 被取在**本核即将
   恢复的那个帧**上；`syscall_dispatch()` 拿该帧的 `r0` 当调用号：
   - 从未运行的新任务，准备帧的 `pc = entry|1`（奇数），`r0` 是入口参数，
     dispatcher 返回 -1，trampoline 在 `ldrd [r0]` 上 UNALIGNED —— 两条
     cwd FAIL；
   - 已经运行过的任务，执行它当时 `r0` 指向的系统调用 —— leader 可能因此
     退出、prompt 回来。

**为什么第一版判断像对的**：`psp=0x2007cfd0` 在栈底下方 0x30，
`process_thread_exit` 刚唤醒 joiner、`finishing=0`，新线程又复用同一块，
所有证据都指向“slot/栈块被回收复用”。`4945413`（退出侧清 `current`）
只改变了哪个帧被重新同步，pending call 还在，所以现象从 cwd FAIL 变成
“整进程退出”——**症状变了不等于修好了**。

**为什么只有 M33 SMP**：需要 SVC 与 tick 的精确竞争 + MSTKERR；rv32 的
trap 不往用户 PSP 压帧，Hazard3 没有这个组合；M33 单核命中率低，双核
另一核的 joiner 把窗口放大。`0xF00`/`32 B` landing 的修复（21c90a8）与它
无关，退回 `0xF00` 仍复现。

### 修复（`0218d2b`，`4945413` 已 revert）

- `arm_svc`：丢弃不可能属于当前帧的 SVCall —— Handler mode 里的（真实
  SVCall 只从 Thread mode 来）或落在一个准备帧上的（stacked pc 奇数）。
- `arm_handle_fault()`：把 SVCall 临时提到故障 handler 之上，让被杀任务
  挂起的调用在**内核栈**上被取走并丢弃，而不是交给下一个帧。边界：只对
  可配置优先级的 fault 有效（M33 的 MemManage/BusFault/UsageFault 都是
  0x40）；M0+ 的 HardFault 固定 -1，靠 `arm_svc` 的奇数 pc 检查覆盖
  未运行任务的情况，且 M0+ 是单核 + 软件栈守卫。
- 同时把真正的“退出线程离开 CPU 才能回收 slot/栈块”做对：worker 只标
  `ST_THREAD_ZOMBIE` + `cpu`，同核 `sched_switch()` 在切换前 retire；
  `reap_on_switch` 区分已被 joiner 取码的 zombie；`finish_group_locked()`
  遇到任何 on-CPU 的组内 slot 就推迟；`process_exit`/`retire_and_reap`
  跳过 on-CPU 兄弟；`join` 只回收 `cpu < 0` 的 zombie；`task_kill_prepare`
  同理推迟；`process_pending_owned()` 拒绝被打断的 launch 留下的 stale
  pending-start word。

### 验证

- `rpi-pico2-smp` `kthreadtest` ×3 all ok（含 overflow、两条 cwd、1000
  mixed、leader 存活）；`rpi-pico2`、`rpi-pico2-rv32`、
  `rpi-pico2-rv32-smp` 全部 all ok（2026-11-29）。
- QEMU rv32/rv32smp/arm smoke ok；M0+ `rpi-pico` 构建 ok；`go vet` 干净；
  `go test` 只剩既有的 `TestPinnedToolchainSources`（本地镜像）。
- 还没跑：`accept33` 21/21、`free`/`stk` 的 16384→32768→16384；这两条
  绿了才关 #82/#91 并写 `2026-11-29-...-0218d2b.md`。

### 复盘（下次怎么更快）

1. **例外边界要单独打桩**。调度器/栈状态都正常、`psp` 在块内、`cfsr` 只有
   MSTKERR 时，下一步应该看 `ICSR.VECTPENDING`、异常返回的帧和
   `syscall_dispatch` 里的 `r0`，而不是继续查 slot 复用。
2. **症状变化不是进展**。`4945413` 把 cwd FAIL 变成整进程退出，应当在
   当时就判“没修好”，保留原 repro，不要在第一个 plausible mechanism 上
   收盘。
3. **复用窗口是真 bug，但不是这个 crash 的 trigger**。最后的重构把两者
   都做了：pending SVCall 的丢弃 + 真正的 deferred reclaim。不要因为第一
   个诊断错了就把第二个也扔掉。
4. **板子专属的时序 bug 要有“可观测的边界”**：MSTKERR、pending exception、
   准备帧（`pc` 奇数）、stale pending-start word 都是可以打日志的点；把这
   四样做成一次调试镜像的固定 dump，下次少走两天。

## 33. ATK 面板：raw 跳过镜像 + 脏行刷新的上板验收（2026-12-01）

`f751ef5` 让 raw 模式（`xfer`、`edit`）不再逐字符镜像到面板；`92a3282` 把
cooked 输出也改成影子网格 + 脏行位，`screen_tick()` 每 5 个 1 kHz tick 用
`plat_display_row()` 刷一次脏行（`console_shutdown()` 再补一次）。
QEMU 没有 ST7789，这两项只能上 ATK 验；本机没有 ATK 板（COM4 是 C3 的
CH343），所以 T3 `NOT RUN`，证据卡
[`2026-12-01-lcd-dirty-rows-qemu-c3-92a3282.md`](acceptance/2026-12-01-lcd-dirty-rows-qemu-c3-92a3282.md)。

板上要跑（默认 `build all` 镜像即可）：

```sh
python scripts/rp2350/accept33.py --image atk-dnr2350am-smp \
  --uf2 build/tinyos-atk-dnr2350am-smp.uf2      # 面板镜像开着跑一遍
# xfer get 计时（raw 路径，不再画屏）：tosstudio -cli COM26 get，对比 0.6.0 的秒级/块
# 交互观感：ls /bin、cat 大文件、edit、^C
# panic 最后一屏：crash 后确认最后一行已经到面板
```

判据：`xfer get` 与 `put` 同量级（不再按字符计秒）；`cat`/粘贴/`edit` 不拖
慢 tick（`uptime` 仍 1000 Hz、`piperace`/soak 不回归）；滚动不丢行；
`screen mirror off` + `fb` 行为不变。结果写一张
`docs/acceptance/2026-12-0X-lcd-dirty-rows-atk-<sha>.md` 并在本节链接。

## 34. USB 的 `xfer get` 计时：控制台 sink 选择 + 宿主块读（2026-12-01）

USB 上的 `xfer get` 以前只有 ~11.5 KB/s，原因不是协议（块是 1024 B、CRC 只在
末尾算一次），而是每个控制台字节还要同步写进 115200 的 UART0 并等它的 FIFO。
现在“谁在输入，谁就是控制台”：USB 在用时 UART 降级为 best-effort，UART 一
有输入立刻切回，10 s 无 USB 输入自动回落，fault/panic 报告强制走 UART 的
阻塞路径（但仍把能装下的字节放进 USB 环）。策略只有一份
（`kernel/console_sink.c`），RP2040 / RP2350 的 CDC 和 ESP32-C3 的 USJ 共用；
`ee80c64` 把 `tosput` 的控制台读从 1 字节一次改成 4 KiB 块读（`tosstudio`
同样改动，带单测）。

本机三条 USB 路径都碰不到：只有 C3 的 CH343（UART），没有 ATK/Pico 的 CDC，
也没有 C3 的原生 USB。所以要上板量，**两块板**：

```sh
# 1) ATK（ARM 或 RV32），默认 build all 镜像；CDC 口按设备管理器
tosstudio -cli COM26 put big.bin /big.bin
time tosstudio -cli COM26 get /big.bin big.bin      # 64 KiB
tosstudio -cli COM26 get /big.bin big.bin            # 再跑一次，排除缓存

# 2) CDC-only 的 ESP32-C3：只用原生 USB（303a:1001 那个 COM），不插 CH343
tosstudio -cli COMx put big.bin /big.bin
time tosstudio -cli COMx get /big.bin big.bin

# 对照：同一命令走 UART0 应保持 ~7 KiB/s，且两路字节一致
```

看三件事：

1. **时钟**：64 KiB 的 `get` 从 ~6 s 降到 1.5 s 左右（预测 40 KB/s；USB 全速
   64 KB/s ÷ base64 4/3，再减每块一次 ACK）。实测值写进卡片，别用预测。
   **2026-12-01 首测 ATK CDC 27 KB/s**——但那是用 `transtest.py` 量的，而它的
   `read_line()` 当时还是 `read(1)`（一条 D 行 1377 次驱动往返），所以这个
   数字是宿主按字节读的上限，不是板子的。`tosstudio v0.1.3` / `tosput`
   `5278461` 改了驱动超时，`transtest.py` 本轮也改成块读（`read(4096)` +
   2 ms 超时 + 跨行缓冲，C3 UART 实测 7.4 KiB/s，线速）。这条数字要用这三者
   之一复测后再更新。
2. **UART 仍完整**：USB 传输期间同时抓 UART0 会看到 best-effort 的丢字，
   这是设计；但传输结束 10 s 后（或一敲 UART 键）UART 必须恢复逐字节完整——
   ATK 用 `accept33.py` 在 UART0 上跑一遍确认。
3. **fault/panic 仍完整**：USB 会话里 `crash`，UART0 上要看到完整 dump；
   CDC-only 的 C3 则确认 dump 至少完整出现在 USB 上（`console_shutdown()`
   的 `usj_flush()`/`usb_cdc_flush()` 负责推最后一屏）。

C3 原生 USB 这一路还有一项之前就没验过的：USJ 的 RX 中断、TX 环 + IN_EMPTY
中断（见 §5b/§10）。这次一起量。


**已上板（2026-12-02，issue #102）**：C3 原生 USB（`303A:1001`）首次真机验收，首测
直接暴露了一个真缺陷——USJ TX 环确定性滞留（连续 20 条 `uptime` 只有 10 条当次返回、
严格交替），根因是 RX trap 里 `usj_irq_service()` 在 echo 产生前清掉 IN_EMPTY 唤醒源。
修复见 `7401a4d`（`usj_putc()` 同步推第一包，IN_EMPTY 只管后续包）。修复后：

- 连续 `uptime` 20/20 → 100/100；`accept -p COM10 --no-reset` 41/42（唯一缺 banner，
  `--no-reset` 的预期行为）；
- `transtest` 1K/16K/64K 全部 crc32 通过，**GET 峰值 161 KiB/s**（UART0 对照 ~7 KiB/s）；
- `rawstorm 4096×2` 0 lost；`/proc/cdcstat` 全 0（100 条压力后 dropped 仍 0）；
- sink 切换、双口 crash report、拔插重枚举都按设计通过。

复查追加 `29270d9`：共享的 `usj_tx_drain()` 在任务上下文和 IN_EMPTY 中断里都可能
推进 tail，中断若落在 FIFO 写与 tail 更新之间会重复/跳过字节；现在这段有界循环在
`plat_irq_save()` 下执行。
**守卫删除（2026-12-02，`559847b`）**：#100 的板级 A/B 在同一枚 ATK RV32 上
（`piperace 4 32` ×300，命令走 UART0）给出——守卫开 202 ms / 633 KiB/s，
默认 175 ms / **729 KiB/s（快 13.4%）**；两组 0 panic / 0 复位，`smpbench` 的
dual wall 相同，当初要压的 0.15x 双 hart 不对称没有复现。于是
`cdc_has_reader()`、`g_cdc_fix`、probe 窗口和 `/proc/cdcfix` 全部删除，RV32 的
ring 与 ARM/RP2040 变成同一个“满丢新”策略。`/proc/cdcstat` 改为
`pending %u dropped %u`，并且 RV32 的 `usb_cdc_putc` 现在会统计 ring 满导致的
真实丢弃（此前忽略 `cdc_tx_ring_put` 的返回值，"dropped 0" 不代表没丢）。
`tud_cdc_tx_complete_cb` 保留一个空的真实定义：Hazard3 上未定义的弱符号会跳成
自环。RV32 板级复测并入 #102 的最终一轮。

## 35. RP2350 RV32 的 `uptime` 曾经走 tick（2026-12-01，`e6d2782` 已改，待复测）

`board/rp2350rv-generic` 是唯一用 `g_ticks` 算 `uptime()` 的端口。tick 在 ISR 里
`mtime_set_cmp(mtime_read() + g_interval)` 重排、且只在 cpu 0 累加，于是：空闲
1000 tick = 1020 ms，满载 2 MiB 拷贝 tick 报 25 ms、硬件 43 ms（ATK RV32 SMP，
`mbench clock`，issue #95）。后果是所有 `uptime` 派生的 RV32 基准数字偏快，
`docs/PERF-REPORT-2026-12-01.md` 已加更正说明。

修复：`plat_uptime_ms()` 改读 mtime（和 C3/QEMU/ARM 一致）；tick 的 compare 改
累积 `g_next_cmp += g_interval`，两核用 spinlock 只推进一次，整拍落后时跳
`now + g_interval`（不补发）。

板上复测（未跑）：

```text
tosstudio -cli COM26 run "mbench clock"     # atk-dnr2350am-rv32-smp
```

- `sleep 1000` 的 hardware 列应 ≈1000；`2 MiB copy` 两列都应 ≈43 ms。
- 若 hardware 仍 >1000，说明 tick handler 本身超过一拍（`sleep` 会变长），
  是另一个问题：需要在 `plat_timer_tick()` 里量 handler 时间，或把
  `g_ticks` 改成由 mtime 推算。

## 36. M33 soak 在手写展开拷贝下复位：板侧结论是 SMP 竞态（2026-12-01）

`3a3916c` 的四字展开在 ATK M33 SMP 上 2–10 轮 soak 内复位（HardFault pc/lr 在
`.bss`、INVSTATE；`process_stack_check` 打出 `stack_top` 是一个内核地址
`0x2001bf80`，`sp` 是 flash 指针|1）。RV32 同镜像 20 轮干净，QEMU 三目标也干净。
板侧的 A/B 与故障转储在
[`acceptance/2026-12-01-atk-unrolled-copy-crash.md`](acceptance/2026-12-01-atk-unrolled-copy-crash.md)，
复测计划在 issue #96。

**板侧结论：不是展开本身的错，是 SMP 竞态被更快的 churn 暴露**（18–20 轮“单个
变体通过”对 2–10 轮的 MTBF 没有统计力度）。所以 `90bb59c` 只做止血，不等于
“展开有害”：

- 四字块只留给 RISC-V（`#if !defined(__arm__) && !defined(__i386__)`），
  M33/M0+/i386 回到 `3a3916c` 之前的单字循环；
- 同一提交修掉 `memmove` 反向块内升序的真 bug（host 穷举 555 例失败 → 降序 0 例），
  并新增 `copies_harness.c`（对齐 × 长度 × 重叠 -40..+40，旧顺序会红）；
- x86 仍需要 204 扇区的启动预算（`104064 > 103936`），`PLAT_LFS_LBA = 205` 保持。

**打开这个门之前**：竞态修好、并在 M33 上跑到 40+ 轮干净之后再恢复四字块。
快速版是唯一稳定的 reproducer，板侧调试时直接用同样的一行 `#if` 打开。

**已重新打开（2026-12-02）**：竞态已修（见 §36.1 末尾，`6ccb223`），gate 改为
`#if !defined(TOS_ARM_M0P) && !defined(__i386__)`——M33 恢复四字展开，M0+ 与
i386 保持单字循环。默认 SMP 镜像 `piperace 4 32` 跑到 400 + 300 cycles 全过、
零 panic 零复位（此前展开版 2–10 轮必崩）。所以展开块本身无问题，§36 的
2–10 轮复位是每核内核栈顶那个 SMP 缺陷的表现。

**M0+ 也开门了（2026-12-02，issue #98）**：RP2040 板上做了 A/B，`mbench` 每项 64 MiB、
各 3 次，门关闭那组两个启动会话逐毫秒一致（可重复）：

| 项目 | 门关闭 | 门打开 | 变化 |
|---|---|---|---|
| `memcpy` | 836 ms / 78.3 MiB/s | 670 ms / 97.8 MiB/s | **−20% 时间 / +25% 吞吐** |
| `memset` | 519 ms / 126 MiB/s | 361 ms / 181 MiB/s | **−30% / +44%** |
| `memmove` | 1211 ms / 54.0 MiB/s | 1221 ms / 53.6 MiB/s | +0.8%（向后路径不吃四字块） |
| `pipe` 4 MiB | 291 ms / 14.1 MiB/s | 260 ms / 15.8 MiB/s | **−11% / +12%** |

三个 300 轮 soak（SMP 门关闭/门打开、单核门打开）全过，两枚镜像 T3 各 30/30。
所以 gate 现在是 `#if !defined(__i386__)`：M33 与 M0+ 都吃四字块，只有 i386 保留
简单循环。证据：`docs/acceptance/2026-12-02-rp2040-new-board-issue98-ef874d0.md` §4。

### 36.1 第一轮插桩（2026-12-01 晚，`fd51864`）

`sched_audit` 设施把“哪个不变量先破”写进 `.noinit`，下一次启动打印成 `[AUDIT]`。
五轮 / 330 次 `piperace 4 32`、四次复位，**四个不变量全绿**：

- `PICK`（任务被别人抢先认领）、`STATE`（迁移表拒绝）——零命中，调度器账本清白；
- `FRAME`/`STORE`（恢复前帧、存现场帧的 sp 越界）——零命中，槽在调度器可见的
  边界上都还是完整的。

但第五轮把故障指令逼出来了：`pc` 落在 `arm_resume` 的 `str r2,[r1,#0]`，
`r1 = frame->hw`，`cfsr=UNALIGNED`。前几轮同一位置的字分别是
`apply_protection+1`、`pipe_read+1`、`process_read+1`，这一轮直接是代码半字对
（`0xf24584b1`/`0x494011d0`）。**结论：帧内容与内核代码/内核调用栈混在一起，
而损坏不发生在任何调度器边界上。**

**第二轮（`cb96c4f`）把门挪到了 `arm_resume` 入口**（`arm_frame_priv()`），
覆盖 tick/SVC 直接返回的那两条不走 `sched_switch()` 的路径，两次命中：

- `arm_resume` 收到的帧指针是 **1**（`piperace 4 32` 第 77 轮，cpu 0，`current`
  是合法 RUNNING 任务）；
- `stub=3`（**故障处理路径**）交回的帧里，任务的用户 sp 是 `0x20079dc8`，在自己
  栈 `0x2007e000..0x2007f000` 下方 16 KiB，紧接着内核自己判定的也是
  `exception frame could not be stacked`。

同时修掉审计自身两个缺陷：Handler 模式帧不能拿 `hw` 当 PSP（一次启动误报 6207 次）；
`sa_record()` 必须先验指针再解引用（第 7 轮死在 `prev->proc`，`prev` 是 40 000 000，
正好是自旋上限常量）。**第三轮（第 12–14 轮）**：判据已按 `apply_protection()` 的 `own_stack` 口径重写
（`process_stack_grow()` 只翻倍 `stack_size`、不动 `stack_top`，所以“长过栈”不是
那个 16 KiB 的解释）；环形记录加了 `store` 事件。第 12 轮再命中：`ptr=0x02625a00`
（**又是 40 000 000 = 自旋上限**，来源 `stub=3` 故障路径），而命中前 7 条 `store`
的 usp 全在各自栈块内——**线程槽没被背着调度器写坏，坏的是“处理器返回 →
跳到 `arm_resume`”这一段**。第 13/14 轮同镜像 600 cycles 全过：审计足以改变时序，
**绿跑不能当作修好的证据**。

**第二条原因已闭合（2026-12-02，第 16–24 轮 + 默认镜像对照）**：第四轮 `tail` 探针
在 SVC 出口抓到 `r0=0`（`tail3 r0=0 msp=合法`），静态排查确认 `process_exit`/
`sched_switch`/`dispatch` 的所有 C 返回路径都不产生 0/1/40 000 000——坏值不是被
返回的，是异常尾链里 r0/MSP 被覆盖。重探针（每次 jump 写 3 字、每次 syscall 写环）
把窗口抹掉（320 轮全绿），改成**正常路径零内存写**的条件探针后第 8 轮即崩：
审计镜像是 **cpu0 内核栈溢出约 576 B**（`sp=2001bf40` < cpu0 下界 `2001c1d8`）→
`kstack_check` panic → 两核 MSP=`proc_lock`；**默认无审计镜像第 169 轮同样崩**，
两核 MSP 都被写成 `kernel/screen.c` 的 `lock`（`0x2001715c`），栈帧落在
`usb_cdc_putc`/`plat_console_primary_putc` 的 console 输出链上。结论：与展开拷贝
时序窗口独立，第二条是 **SMP 下 console 输出（USB CDC + screen 锁，关中断 spin）
与管道调度高频竞争时内核栈/MSP 被破坏**；调度器账本、拷贝语义、栈增长全排除。
坏的从来不是任务槽，是陷阱帧的 MSP——指向 `.bss` 锁地址后，异常把寄存器帧写进
变量区，转储里的 `pc/hw` 全是代码字和锁地址。

**字段订正 + 根治尝试（2026-12-02）**：`[PREV] sp0/sp1=` 实为 `g_spin_lock_addr`
（等待的锁地址），真 SP 看 fault dump 的 `sp=`/`[H]` 行；6.5 的方向不变。
修复了 `screen_mirror_putc()` 的同核自锁：它在 fault/panic 的 `kprintf` 路径上
`spin_lock(&screen.lock)`，而 HardFault 不受 PRIMASK 屏蔽、可打断本核持锁的
`screen_puts()` → 自锁 → 另一核跟着卡死。改成 `spin_trylock()`（次 sink，
丢字符可接受）。验证：默认 SMP 镜像崩溃现场从 `screen.lock` gate 变为
`proc_lock` gate（screen 自锁已消失），但第 56/163 轮仍崩，且首次拿到完整
dump：`sp=exc=lr=0x2001058c`（`proc_lock` 地址）、`cfsr=0x8200` MSTKERR、
`pc=0`、`pc1=0x20030c26` 落在 SRAM——**cpu1 的 SP 被写成 proc_lock 地址**，
异常压栈失败后跳到 0。这条 SP 破坏路径（持 `proc_lock` 时嵌套异常 + 镜像
try-gate，**第三条**）**仍未修复，保持 OPEN**。screen try-lock 修复本身有效
且保留（消除一条独立死锁、恢复 fault dump 可取证）。

**第三条已修（2026-12-02，验收卡 §6.7）**：根因是
`plat_prepare_user_frame()` 把 `frame->kern_sp = CPU_KSTACK_TOP(plat_cpu_id())`
——内核栈每核独立，栈顶却被固化在"**准备帧的那个核**"上。任务由 `sched_pick()`
选中时两核都能选它，`arm_resume` 的 `mov sp,r3` 于是把 MSP 设成**另一个核的
内核栈顶**：两核在同一 16 KiB 块里向下压栈、互相覆盖，输的一方穿过邻核块落进
`.bss`（`proc_lock` 正是池下第一个对象）→ 下一次异常入口压栈 MSTKERR →
`pc=0`。这解释了审计镜像 `sp=0x2001bf40` 落在 cpu1 栈块内却由 cpu0 判越界。
修复：`arm_frame_priv()`（`arm_resume` 第一条指令、运行在恢复核上）把**用户帧**的
`kern_sp` 重基线到当前核栈顶（Handler/内核线程帧不动，它们从 MSP 自身展开）。
验证：默认 SMP 镜像 `piperace 4 32` 连跑 400+300 cycles **全过，零 panic 零复位**
（修复前分别在第 56/163/169 轮崩）。

详见 [`acceptance/2026-12-01-sched-audit-m33-fd51864.md`](acceptance/2026-12-01-sched-audit-m33-fd51864.md) §5–§6.7。

**审计设施已删除（2026-12-02，`cb2fcb4`）**：三条原因都定位并修复后，
这套“把不变量写进 `.noinit`、下次启动打印 `[AUDIT]`”的脚手架完成了使命，
连同 `[features] sched_audit`、`configs/sched-audit.conf`、`plat_frame_get_kernel_sp()`
和 ARM `tail_resume` 里的探针一起删掉（`kernel/process.c` −592 行）。
历史证据保留在 `acceptance/2026-12-01-sched-audit-m33-fd51864.md` 与
`acceptance/2026-12-01-atk-unrolled-copy-crash.md`；若将来再遇到“故障转储指不到
现场”的 SMP 竞态，按同样的 `.noinit` 思路重开即可。

## 37. QEMU rv32 UP 的 smoke 偶发卡死（2026-12-05，`#107`）

`piperace` / `ls /bin | wc` 这类 fork+wait 命令之后，shell 偶尔不再回提示符；tty 仍
回显后续输入（串口和 line discipline 活着），shell 像是停在 `wait()`。CI 的 rv32
job 当天约 9 次里 5 次中招，本机顺序 5 次全过（更早的日志里偶尔有 `piperace`
warning），重跑 CI 有时过；板侧 RV32（Pico 2 / ATK）的 accept、`piperace 300`、
11894 轮 crash soak 全绿。

0.8.0 之前它以 smoke warning 的形式存在；`6692bc8` 给 rv32 加了
`-expect "store access fault"` 之后，卡住时 `prot stack` 没跑、标记缺失，job 才变红。
断言没有放松，是把既有 bug 暴露出来。

下次动 rv32 的调度/管道/退出路径时优先看：`process_exit()` 唤醒父进程、pipe 读端
EOF、UP 上的 `sched_switch`。跟踪在 `#107`；复现需要 CI 的负载（本机顺序跑不出来）。

## 38. ESP32-P4: exec ֮�������ʱ���ж�ֹͣ��2026-12-05��P5 �ڼ䷢�֣�

�� littlefs ����Ƕ ramdisk �Ƶ� SPI flash��`fs_backing = flash`��
`lfs_offset = 512k`�����ں˴� 377 KiB ���� 82 KiB���û����� 48 KiB �ǵ�
Լ 300 KiB���ⲿ�����ܼ��ز����У�`hello`��`cat /proc/uptime`��`help`
�������������**�κ�һ�� exec �������ӽ��̸տ�ʼ���У�������ʱ���жϾ�ͣ**��
��һ������ U ģʽ�� tick��`mcause = 0x88000007`�������ꡢ���������л�֮��
CLIC line 7 ����������һ�� tick��`tick_count` ����������`sleep`/`wait`
��Զ�Ѳ�����shell ͣ�� `wait`��

���ų���PMP������ȫ��ַ�ռ� RWX �Ը��֣�������ͬ����`Cache_WriteBack_Invalidate_All`
�Ǽ��غ�ȡָ��ȷ�����裬ȥ���� `illegal instruction`����CLIC ���ȼ�
��1 �� 0xFF һ������`mstatus.MPIE`��tick ������д `mtimecmp`/CLIC line��
ͨ�� ROM `esprv_intc_int_set_threshold` ���㣨�õ���ǩ��δȷ�ϣ����ã���
ͬ�������� QEMU rv32/rv32smp��C3��RP2350 �� T2 ȫ��������ֻ�� P4 �� CLIC��

��ǰ״̬��`board.conf` ���� `fs_backing = embedded`��shell ���ã���������
�������ⲿ������ 48 KiB �û����� window ���㣩��flash ���豸�����Ѱ�
`TOS_HAS_FLASH` д������ `board/esp32p4-generic/platform.c`���� board.conf
�����ã��������Ƚ����һ����

��һ�����飺�� tick �� MTIP/CLIC line 7 ���� SYSTIMER��UNIT0 �Ƚ�������
INTMTX ·�ɵ���ͨ CLIC line�����ҵ� P4 CLIC �� U ģʽ���巵�غ�λ
in-service ״̬�ļĴ���/˳��Ҳ�ɶԱ� ESP-IDF `esp_timer` �� P4 �ϵ�
CLIC ���á�����Ҫ�� Pico 2 ֮ǰ�� P4 ���� `sleep 2000`��`cat /proc/uptime`��
`help` ֮�� `uptime` ��������


**���޸���2026-12-05��**�������� USB-JTAG��`openocd -f board/esp32p4-builtin.cfg`��
halt �󿴵� shell �� `ecall` �� **ECALL from M-mode**�����û��������û�� U ģʽ��
P4 CLIC �� `mret` �� **`mcause.MPP`��bit 29:28��**ȡ������Ȩ��������
`mstatus.MPP`���� idle��M ģʽ�����ѵ��������һֱ���� M λ���޸���`.Lrestore`
�� `mret` ǰ�� frame �� `mstatus.MPP` ���� `mcause.MPP` ���� `MPIE`����ͨ
RISC-V ���� mcause��C3/qemu ����Ӱ�죩������ exec �����ˢ cache����
ROM cache ����֮��Ҫ��װ `mtimecmp` �� `mie.MTIE`������ tick ͣ�� exec ��һ��
��JTAG ���䣺tick_count ���ᡢmtimecmp �ѹ��ڡ�CLIC ip=0����

���գ�`sleep 2000` �� `cat /proc/uptime` ���� 2.414��`help`��`ls /bin` ������
��ʾ�����أ�T0/T2 3/3��P5 �� `fs_backing = flash` �����á�

## 39. ESP32-P4: �ܵ� / piperace ����2026-12-05��

`A | B` �� `piperace` �� P4 �Ϲ���shell ������ʾ����JTAG ���� `tick_count`
���ᡢ������ M ģʽ�ں����ת��Լ 0x4ff4d014���������� exec��`cat`��`help`��
`ls`��`sleep`����������һ����ץ�ڶ����ӽ��� exec/pipe ǰ���
`tick_count`��`mstatus`��`ra` ���������ڵķ�����������ɵڶ��� exec ��
cache ͬ���� pipe ��������·����

��չ��2026-12-05��JTAG����trap entry �� `.Lrestore` ��Ϊ��**���жϵ� sp**
�ж���Ȩ����sp >= `__app_base` ��Ϊ�û����񣩣��� idle ���Ѳ��ٰ��������
M ģʽ��`piperace 2 8` �����ܴ�ӡ `spawn p0`��`spawn p1` ��
`piperace: 2 pair(s), 8 KiB each`���Կ��ڹܵ�����/�ȴ���JTAG ���� M ģʽ
`mepc=0`��`ra=0` �� instruction access fault������ 0������� panic��
`echo hi | cat` ͬ������һ��ץ `ra=0` �ĵ���ջ���ص㿴 pipe д������/���ѡ�
`process_exit` ���Ѷ��˺������˳�֡��״̬ͬ����
`board/esp32p4-generic/P3-NOTES.md`��

���䣨ͬ�գ�JTAG ���䣩��`piperace 1 1` �� `echo hi | cat` ������������
��`spawn p0: w=3 r=4`��`piperace: 1 pair(s), 1 KiB each`��������ڹܵ�
����/�ȴ��׶� fault������ץ����`pid=1`��shell ����ʱ�� idle/���������ģ���
`mepc=0`��`ra=0`��`mstatus=0x1880`��M ģʽ����frame ��**�ں�ջ��**
��0x4ff67d60��frame->sp=0x4ff67df0����`a0=0xffffffff`��`a1=0x4ffbbd4c`
���û�ջ�������ں�������ִ����һ�� `ra=0` �ķ��أ����� 0��

���Թ��ڵ�ַ 0 �� OpenOCD Ӳ���ϵ㣬�� `bp 0 4 hw` �� resume/shutdown ʱ
�� "could not remove breakpoint #0"�������á���һ�����飺���ں����
`ra==0` �ķ��ص��¼���̶����䣨������ `sched_switch`/`sched_idle` ��
�߽�Ƚ� ra�����������ע�� pipe ������/����·�������֣��ص�����
�ں�ջ�� frame �� ra ��д 0 ����Դ��

## 40. ESP32-P4: �ܵ�����·����2026-12-05�������У�

��39 �ı����͹������һ�����򣬶����ޣ�

1. **������Ȩ���Ĵ���**��P4 �� CLIC �� `mstatus.MIE=0` ʱ����Ͷ���ж�
   ��JTAG ץ�� `mstatus=0x1880` �� idle ѭ���Ա� tick ��ϣ���`.Lrestore`
   ԭ����д `mcause.MPP=U`���ٻָ� 25 ���Ĵ�������� `mret`���������������
   �� tick �˳�ʱ��� `mcause.MPP` �Ļ� M����� `mret` �Ͱ��û������ͻ� M
   ģʽ��������Ȩ�ж������� CSR ��д�붼Ų���Ĵ����ָ�֮��`mret` ֮ǰ
   ������ 2 ��ָ������� `from_user()`��trap entry��`trap_handler` ��
   ecall ����ͳһ��**���жϵ� sp**�жϣ�`sp >= __app_base` ���û����񣩣�
   ©��ȥ��������һ�ľͻᱻ���� U ģʽ��
2. **tick �� ROM �ص�**��ROM �� SPI-flash ����ÿ�ζ��ļ����������� cache
   ���̻��� `mie` ���� CLINT �Ƚ������ߣ�ֻ�� exec �� `plat_cache_sync_user()`
   ����ʹ�ܹ������ǵ�һ�ζ�Ŀ¼֮�� `mie=0`��`mip=0`��JTAG ʵ�⣩��tick ��Ҳ
   ������`sleep` �������ء�shell �ղ�������Ļ��ѣ����ֳ�"����"��
   ���� `plat_block_read/write/erase` �����󶼵� `p4_timer_reready()`
   ������Ƚ��� + `mie.MTIE`��boot �׶� `tick_reload==0` ʱ��������

�����P4��COM9����

- `ls /bin`��`cat /proc/uptime`��`sleep 1500` + uptime��2.020��������
- `ls /bin | wc` �� `5 46 330`��`cat /proc/uptime | wc` �� `1 1 6`����ʾ�����ء�

��ʣһ����`piperace` ��ӡ�� `1 pair(s), 1 KiB each` ���� `wait()`��
JTAG ����д�˵�һ�� `write()` ���� `-1`��EPIPE���ܵ� `readers==0`����
`piperace` �� `dup2(fds[1],1)` + `exec(д��)`���� `dup2(fds[0],0)` +
`exec(����)`�����仰֮��������Ļᱻ tick ��ռ��д����������ʱ���˻������ڡ�
���ֲ��ٸĲ��Գ�����һ����ѡһ�������� exec ֮��Ĵ������ɲ�����ռ
��spawn �������ص��ȣ������� `piperace` �� fork+���ӽ����� dup2 ��д����

���䣨ͬ�գ��¼��� + JTAG����

- `piperace 1 1` ��**�ܵ������Ǻõ�**������������¼��д�� exit=1 KiB��
  ���� exit=1 KiB������ `REAP` �����ظ����� 2���ܵ����ù�����ͷš�
  ���������ڴ�ӡ `spawn p0` ֮ǰ�Ϳ�ס�ˣ���û�ߵ� `wait()`��
- ��ס�ĵط���**����̨д**��`console_write_some()` �� sink ��ʱ���ض̼�����
  ���û�̬ `write_all()` yield ���ԣ�����"�� 250 tick �Ͷ���"�õ���
  `plat_ticks()`�����Ե��� tick һͣ������Զ��������������ù���
  �� sink ֻ�� tick �� deferred pump ���ſգ����߻���ȡ�
- tick Ϊʲô��ͣ��ROM �� SPI-flash ������ʱ��� CLIC ��ʱ��������
  `ip=1` ����`0x1fc00100` �� `0x1fc00101`������ `mie` һֱ�� 0����CLIC
  �ǰ��� `ie` �ſصģ�`mie` ����������Ϊ���Ǹ����ء�`mtimecmp` ���費��
  ������������̬��ֱ����д���У��� ip���� exec ���������Ѽ��ش��
  �����ζ����� shell ��� 0x4ff6c000����
- ������һ�����Ǹ� `piperace`�����ǰ� ROM ���ú�� CLIC ��Ӧ�����ԣ�
  �ȰѱȽ����Ƶ�δ������ ip���� CLIC �� ack ���崦����������
  "tick �� `ls`/`exec` ֮����Ȼ 1 kHz" ��Ϊ��������������ʵ�� boot ��
  1008 tick/s����һ��Ŀ¼��Ͳ�����������

���ۣ�ͬ�գ����ܵ�����**û������**�������̵�������� USJ �ķ��� FIFO��

- `piperace 1 1` �˵���ͨ����P4 ʵ�⣩��`spawn p0` �� ���� 1 KiB �� У�� 1 KiB ��
  `piperace: 4 ms 250 KiB/s` �� `piperace: ok`��
- ֮ǰ"�ټ������/�����"��ԭ��`console_write_some()` ��Ϊ����д��
  ��`n == len`������ `usj_putc()` �� 64 �ֽ� IN FIFO ��ʱ���� 2M �κ�**��д**��
  �ֽڱ�Ӳ���������弶û�и��� `plat_console_can_take()`��ͨ��ʵ��ֻ��
  secondary sink��P4 û�У���������Զ����"����"������ P4 ���ǳ�
  `need <= plat_console_tx_room()`��д�᷵�ض̼�����`write_all()` yield ��
  ���ԣ�`console_write_some()` �� 250 tick ���ױ��ֲ��䡣

��δ�����`piperace 2 8` / `4 32`��4+ ���ӽ��̣�������;�� **tick ͣ��**
��`tick_count` ���� ~660��1.5 s �� +1��������̨��֮ͣ�ڰ��С�JTAG ֤�ݣ�
ROM �� flash ���� CLIC ��ʱ�������� `ip=1`��`0x1fc00100` �� `0x1fc00101`����
�� `mie` ��Ϊ 0����CLIC ���� `ie` �ſأ�`mie` ���ǿ��ء����� `mtimecmp`
�������ڿ���ռ����������д���л�� exec ��������ϣ��������� shell ���
`0x4ff6c000`������һ������ tick �����Դ��Ӧ�𡢱Ƚ������ƺ�����е�
`ip`�����߰� CLIC ��Ӧ��������������������"������ܶ�ʱ tick �� 1 kHz"��

���䣨ͬ�գ�CLIC �����˱�����

- �ж�ʵ������ `mcause=0xb8000007` ���line 7��MPP=M��MPIE����˵����ʱ��
  �жϱ������͵õ��ģ�`tick_count` ȴ�ڼ�ʮ��֮����������
- �ҵ�һ��ȷʵ��ȱ�ݣ�`mcause[23:16]` �� CLIC �� MPIL��`mret` �ᵯ������
  `.Lrestore` �ָ�����**��һ������**�� frame�����������Ǵ� trap �� MPIL��
  ���ڵ���һ���� trap ûѹ��ļ��𣻼���һ��ͣ�ڸ�λ����ʱ�������� 1����
  ��Ҳ��ռ���ˡ����� `.Lrestore` ֻ����**��ǰ trap** �� MPIL��Ӳ��ѹ���
  �Ǹ�����C3/qemu �ϸ��ֶκ�Ϊ 0���ȼ����ޱ仯��
- Ч����`piperace 1 1` �ȶ�ͨ����`piperace 2 8` �Բ��ȶ��������ͨ����һ�Σ���
  `4 32` �Ի�ͣ�ڰ��С�tick ͣ�ڵĸ���û�տڣ���һ�����飺���жϽ���ʱ
  �� CLIC ״̬�����֡�MIL���� tick ������������¼һ�Σ�ȷ����"����û��"
  ����"�б� ROM �ĳɱ�Ĵ�����ʽ"���پ�������д�л��ǻ� tick Դ��

�ٲ��䣨ͬ�գ�tick �ɷ����ʣ���

- �ص���"��д CLIC ���� ip"�����飨�� tick ����Ҳû�����ʻָ�����δ��֤��
  �ѻ��ˣ���ͬʱȷ�� foreign �жϼ���Ϊ 0����**û��**������ࡣ
- �ؼ�������`piperace 1 1` ֮���ͬһ�Ự�� `sleep 2000` �� `cat /proc/uptime`
  = **2.404**��˵�� mtime ����ʱ��׼�ģ�200 MHz �������������ͬһ״̬��
  `tick_count` �� 2 ����ֻ�� **251**����125 Hz�������Ƚ���ÿ 1 ms ���ڡ��ж�
  ȴֻ�͵� 1/8��
- ���ۣ����ⲻ��ʱ���׼������ **CLIC ���ж��ɷ�**������ƽ��Ӧ��󲻻ᰴ
  �Ƚ����������´�����ֻ�б�ı߽��¼�������������������Ч tick ����
  1/8��`piperace 1 1` �����¼����������ȶ̵ĳ�������Ӱ�죻`2 8` ��Ҫ
  ������ tick������̨ stall ��ֹ���������ӣ�������ͣ�ڰ��С�
- ��һ�����飺**�� tick Դ**����Ҫ�ٺ���� CLIC �ĵ�ƽ�������������
  ESP32-P4 �� SYSTIMER�����֮ǰ"������"�� TIMG0 �����������������
  ʱ���ſ�/Ԥ��Ƶû��ԣ������� Espressif �Լ���������MTIP �� CLIC �����
  оƬ����Ȼ���Ǹ�����ϵͳ�����õġ��������������⸺���� `tick_count`
  ���� 1 kHz��JTAG �����μ��ɣ���

### �ο���ֲ�鵽�� P4 ��ʱ����ʵ��Zephyr / ESP-IDF��

- **SYSTIMER ��ַ `0x500E2000`**��ʱ���� **XTAL 40 MHz ���̶� 2.5 ��Ƶ = 16 MHz**
  ��`esp_hw_support/port/esp32p4/systimer.c`��`systimer_ticks_to_us()` ���� `/16`����
  52 λ��2 �� unit��3 �� alarm��1 ms = 16000 ������
- �Ĵ���ƫ���� C3/C5/C6 һ�£�`CONF 0x00`��`UNIT0_OP 0x04`
  ��bit30 = ���¡�bit29 = ��Ч����`UNIT0_LOAD_HI/LO 0x0C/0x10`��
  `UNIT0_LOAD 0x5C`��`TARGET0_HI/LO 0x1C/0x20`��`TARGET0_CONF 0x34`
  ��bit30 = ����ģʽ��bit31 = ѡ unit����`COMP0_LOAD 0x50`��
  `UNIT0_VALUE_HI/LO 0x40/0x44`��`INT_ENA 0x64`��`INT_RAW 0x68`��
  `INT_CLR 0x6C`��`INT_ST 0x70`��
- �ж�Դ�ţ�**`ETS_SYSTIMER_TARGET0_INTR_SOURCE` = 53**��`soc/esp32p4/include/soc/interrupts.h`����
- �жϾ��� **`0x500D6000`**��CORE0 �� `SYSTIMER_TARGET0_INT_MAP` = **��ַ + 0xD4**��
  λ [5:0] = CPU �жϺţ��� CLIC �ߣ���P4 �� CLIC �� **48 �ߡ�8 �����ȼ�**
  ��esp-hal Ԫ���� `interrupts = 48`����
- TIMG0 ���� `0x500C2000`��Դ 46������ T0 ʵ�ⲻ������ά��ԭ���ۡ�

### ����Ӳ��ʵ��

- SYSTIMER ������**ȷʵ���� 16 MHz**��JTAG �������ε� 32 λ��
  1 ��� `0x2819914f` �� `0x29145d4c`����15.4 M ��������
- ����д����Ч��`0x500D60D4` �ض� `0x14`��= line 20����
- ������**û�д���**��`INT_ENA=1` ʱ `INT_ST` һֱΪ 0����
  "target=now+16000������ģʽ��COMP0_LOAD" д�ĳ����ʼ����
  `tick self-check: 0 tick(s)` ���� shell ����ʧ�ܣ��ѻ��ˣ�δ�ύ����
- ���㣺`UNIT0_OP`/`UNIT0_VALUE` ��������/��ͬ���Ĵ�����
  **�˱� halt ʱ�� JTAG ������**������ target/COMP_LOAD ��ʱ��ֻ�����ں���
  �Բ⣨д����Լ���ѯ `INT_ST` ����ӡ�����پݴ˵���д��˳����ֶΡ�

���ۣ��� tick Դ�ķ����ǶԵģ�16 MHz �ȶ�ʱ������֤����ʣ�µ���
SYSTIMER �� target װ��ʱ����Ҫһ���ں��ڵ��Լ�غϣ��������� JTAG poke��

### ������tick ���ʱ����Ǻõģ����������� CPU ��ʱ��

�� Zephyr �������˶���һ�飨`riscv,machine-timer` ����"д mtimecmp + `mie.MTIE`"��
������һ�������ֻ�� CLIC �ļ���������Ȼ�����һ��**�жϽ������**
`g_tick_in`��trap handler �`plat_timer_tick()` ֮ǰ�������� `tick_count` �Աȣ�

| ״̬ | g_tick_in | tick_count | 2 ������ |
|---|---|---|---|
| `piperace 1 1` ֮�������� | �� tick_count ��ȫ��� | 0x3c46 �� 0x441b | **2005 �� 1 kHz** |
| `piperace 2 8` ��סʱ | �� tick_count ��ȫ��� | 0x19d �� 0x298 | 251 �� 125 Hz |

������ۣ�

1. **û�ж��жϡ�û�б������**������������ͼ�����ȫһ�£�����֮ǰ��
   "1/8 �ɷ�"���� CLIC �Ĺ���
2. ��סʱ tick ����� 125 Hz���� SYSTIMER��XTAL 40 MHz / 2.5 = 16 MHz��
   �� CPU PLL �޹أ���ͬһ״̬�� 1 ������ **15.4 M**���������ƣ�tick ����
   �� 200000 �� mtime ������125 Hz ��Ӧ mtime ֻ��Լ **25 MHz**����Ҳ����
   **CPU ʱ�ӱ����� ~1/8��mtime ���ű���**����ͬʱ�����ˣ�
   - `usj_putc()` �� 2,000,000 �������� 25 MHz �±��ÿ�ֽ� ~80 ms��
     ����̨����ͣ��һ���м䣻
   - `piperace 2 8` ���ֳ����������� 8 ���������������

������һ�����ǻ� tick Դ������**����˭�� CPU/PMU ʱ�ӽ��� ~25 MHz ��û�ָ�**
��������� ROM �� SPI-flash �����е� XTAL ��û�а� PLL/��Ƶд��ȥ��������������
���� `piperace 2 8`��`g_tick_in` �� 2 ���������� ~2000���� `sleep 2000` ��ǽ��
ʱ��Լ 2 �롣SYSTIMER ����·�ȸ��ã��Ĵ���ʱ������֤��"������ 16 MHz ��ȷ"����

### �ٸ�����CPU û��Ƶ�����жϱ�"�ٵ�"�˼���

�������ں˼���������ÿ�� tick ֮��� `mcycle` �� `mtime` ������

| ״̬ | mcycle/tick | mtime/tick | tick ���� |
|---|---|---|---|
| `piperace 1 1` ֮�� | 0x30de0 = **200,160** | ֵͬ | 1005 Hz |
| `piperace 2 8` ��סʱ | 0x267b905a = **645,000,282**����3.2 s @200 MHz������� 0x32b9a8eb����4.2 s�� | **�� mcycle ��ȫ��ͬ** | 251 ��/2 s |

���ۣ�

1. **`mtime` �� `mcycle` ʼ�� 1:1**��������һ��"mtime ���� 25 MHz"Ҳ�����С���
   ʱ����û���⣬CPU Ҳû�н�Ƶ��
2. ������������ tick **����� 1 ms һ·������ 3~4 ��**��Ҳ���ǱȽ��� 1 ms �͵��ڣ�
   �ж�ȴ�����ű�ȡ��֮ǰ�� 125 Hz ֻ��"ƽ��"��ʵ����Խ��Խϡ�衣
3. ����ʣ�µ�����ȷʵ�� **CLIC ���ж�Ͷ��/�����˱�**��`mcause[23:16]` ��
   MPIL / `mintstatus`�������ڶ�ʱ����ʱ�ӻ�ܵ�����һ�ֵ� MPIL ��������ԣ�
   ������һ����

��һ�����ܾ��壩���� tick ��ں� `mret` ֮ǰ����¼һ�� `mcause[23:16]`��MPIL��
�� `mie`��������������һ�α���ס��`mintstatus`(0x346) ���оƬ��֧�ֶ�ȡ
���Թ���Ƿ�ָ�������ֻ�ܿ� `mcause` �ľ����ֶΡ���������
"`piperace 2 8` �ڼ� tick ����ȶ��� 200k ����"��

### MPIL ��¼������û����ס��������"pending �����´���"

��ÿ�� tick ��ڼ�¼ `mcause`��`mie`��`mstatus`��16 ������`piperace 2 8` ��ס�������

```
tick_count=406  n=406
slot  mcause    mpil mie      mstatus
 0   b8000007  00   00000000 00001880
 ...
 4   88000007  00   00000000 00000080     <- ��δ�ϵ����û�̬
 ...
```

- `mcause[23:16]`��MPIL��**ÿ�ζ��� 0**������֮ǰ�Ǵ� 0x1f��Ҳû��ͣ�ڵ�ƽ 1��
  ����"�����˱�����ס"Ҳ���ų���
- `mie` ��Ϊ 0��tick ��Ȼ������ٴ�ȷ�� CLIC �ǰ��е� `ie` �ſأ�`mie` ���ǿ��ء�
- `mstatus` ������0x1880 = �ں�̬���жϣ�0x0080 = �û�̬���жϣ���

�����һ�֣�ÿ tick �� mcycle/mtime ������ 3~4 �롢���� 1:1����
�Ƚ��� 1 ms �͵��ڣ�`mcause` ���û�и� MPIL��Ҳû�ж��������ж�ȴҪ����ű�ȡ��
ʣ�µĽ���ֻ���� **CLIC �� MTIP ������ƽ�ߵ� pending ״̬�����Ƚ����������´���**
��Ӧ��󲻻������ٴ� pending��ֱ����ı߽��¼�����"������"����

��һ�����飨���������Ƽ�˳�򣩣�

1. **���� MTIP ���Դ**���� SYSTIMER target0��Դ�� 53�����жϾ����CLIC �ߣ���
   ���ļ�������ʵ�� 16 MHz ��ȷ��ֻʣ target װ��ʱ��Ҫ��������������ȫ�ƿ�
   MTIP �� CLIC �ϵ���Ϊ��
2. **���߰�"��ֹʱ��"����**���� trap ��ڼ�� `mtime >= mtimecmp`�����ھ�
   ���� tick�������� `tick_count` ��ʱ�䱣��һ�¡�`piperace 2 8` ���ٿ���
   ����ռ�ӳ��������ڡ������ڻ��⣬�����޸���

### SYSTIMER ���ԣ��������������� target װ�ز���Ч

��"�ں��Լ��ӡ"�ķ�ʽ����һ�棨`plat_timer_init` �����������д target��
�ٵ� ~1 ms �� `INT_RAW`������ʼ����ӡ��

```
p4 systimer: period=16000 v0=360305 v1=376319 op=20000000/20000000 raw=0/0
p4 systimer: intmap=00000014 clic20=1fc00100
```

- `UNIT0_OP` �ض� `0x20000000`��VALID����`v0 -> v1` ���� 16014 �� 1 ms �� 16 MHz��
  **�������͸������ֶ��Ǻõ�**��
- target = v0+16000���� v1 �Ѿ�Խ������`INT_RAW` ���� 0��
- JTAG �� `SYSTIMER_REAL_TARGET0_LO/HI`��0x74/0x78��**��Ϊ 0**��˵��
  `COMP0_LOAD`��0x50���Ǵ�д�벢û�а� target װ���Ƚ�����
- ������ 0x50/0x54/0x58/0x5C/0x60/0x48/0x64 д 1 ��û���� REAL_TARGET �仯��
  ���� P4 ��װ�ش���������Щƫ���ϣ�����Ҫ��ͬ�����У�������д
  `UNIT0_LOAD` ��������������װ target����
- `intmap=0x14`��`clic20=0x1fc00100` ����Ԥ��д��ȥ�ˡ�

���� SYSTIMER ����·�ļ�ֵ��ȷ�ϵģ����� 16 MHz ��ȷ��·��д����Ч����
���ֻ�� **P4 �� target װ�ص�ȷ�мĴ���/ʱ��**����һ���� `systimer_struct.h`
��P4 �棩���һ�� `comp_load` / `unit_load` ��ʵ��ƫ���ٸ�һ�μ��ɣ�
�ڴ�֮ǰ���ӱ��� MTIP �汾��`piperace 1 1` ��������

### SYSTIMER �н�չ���ٵ��� CONF bit24

�� P4 �� `esp_hal_systimer/esp32p4/include/hal/systimer_ll.h` �ҵ��˹ؼ���

```c
systimer_ll_enable_counter: conf |= 1 << (30 - id)   /* bit30: ���� UNIT0 */
systimer_ll_enable_alarm:   conf |= 1 << (24 - id)   /* bit24: ʹ�� COMP0 ���� */
```

֮ǰ `CONF` �� `0x46000000`��bit30/29/26 ���У���**bit24 һֱ�� 0**�����ԱȽ���
����û��ʹ�ܡ��������� `REAL_TARGET` ��Ϊ 0��`INT_RAW` ����λ��ԭ�򡣲��Ϻ�

```
p4 systimer: period=16000 v0=360464 v1=384477 op=20000000/20000000 raw=1/1
p4 systimer: conf=47000000 intmap=00000014 clic20=1fc00100
tick self-check: 5 tick(s) after boot          <- tick �������
```

- `raw=1/1`�����Ӱ� 1 ms ���ڷ���������
- `tick self-check: 5`���жϾ��жϾ��� �� CLIC line 20 Ͷ�ݳɹ���
- ������֤������ģʽ��`TARGET0_CONF` bit30�������оƬ��**ֻ��һ��**
  ��`REAL_TARGET` �����ƽ���������"target ģʽ + handler ����ʽ��װ"��������

ʣ�࿨�㣺tick һ����֮�� shell ����ʧ�ܣ�`instruction access fault at
0x4ff6c000`���� `__app_base` ��ڣ����� `p4_timer_reready()` ��ļ�������ȥ��
�������� exec ���������� 100k �� UPDATE ���֣�֮���ٱ����� tick Ҳ������
��`tick self-check: 0`����������һ������ **exec �����ڼ䲻�����**�����������
����ʱ�� tick �� CLIC �йص����������ٿ��������Ǻ�֮ǰ CLINT �汾ͬһ��
"������ vs tick"�������⡣

�����ѻ��˵� MTIP �汾�����飨`piperace 1 1` ok��`ls /bin | wc` 5 46 330����

### SYSTIMER �ڶ��֣����Ӻ��ˣ�Ͷ�ݻ�����

- **`CONF` bit24��COMP0 ����ʹ�ܣ��ǹؼ�**�����Ϻ� `INT_RAW` �� 1 ms ������λ
  ���Լ��ӡ `raw=1/1`����˵���Ƚ����� target װ�ض�������
- ����ģʽ��`TARGET0_CONF` bit30�������оƬ��**ֻ��һ��**��`REAL_TARGET`
  �����ƽ������ĳ� "target ģʽ + handler �����¶�����װ" ������������
- **����ģʽ�ǰ�**�������Ͷ�ݹ���`tick self-check: 5 tick(s)`��˵��
  �жϾ���Դ 53���� CLIC line 20 ����·������ͨ�ġ�
- **target ģʽ�ǰ�**ȴһ�ζ�û����`tick self-check: 0`�������Ұ������ͣ��
  `mcause=0x08000001`��ָ����ʴ��󣩡�������/����״̬���ƻ��ˡ����ߵĲ��
  ֻ�� handler �����һ�� `systimer_value()`����� 10 ��� UPDATE ��ѯ����
- ��ѵ��**JTAG �ں˱� halt ʱ��д CLIC �鲻�ɿ�**���� 0x2080101C д
  `0x01C00100` �ٶ����� 0�����ں�������ʱ�������� `1fc00100`��������
  "line 20 ����д" ������۲������������� systimer �Լ��������ں���ض���

��һ������˳�򣩣�

1. ���ں���ض�����ӡ��attach ֮��� `CLIC_WORD(TICK_LINE)`����һ�� tick
   ֮���ͬһ���֡�`INT_RAW`����ȷ�� line 20 ������û�б�д��ȥ��`ip` ��û��
   ������
2. handler �ﲻҪ�� UPDATE ��ѯ���� 10 ���ѭ��ֱ�ӷ����ж���������̫�أ���
   ��װ target �� `tick_next += tick_reload` ���������ƣ�ֻ�ڳ�ʼ��/�쳣ʱ
   �Ŷ�һ�μ�������
3. exec �������ڼ���ʱ�� tick �� `ie` ������������ٴ򿪣����� CLINT ��
   SYSTIMER ���湲ͬ�������⣩��

### ������ʱ�����ԣ�ͨ����10 �� / 10 ms = 1 kHz��

��"�ȵ����ⶨʱ������Ҫֱ�ӽӵ� tick"��˼·����һ����ȫ�����̽�룺
ϵͳ tick ������ MTIP������� SYSTIMER COMP0 װ�� +1 ms ����·�ɵ� CLIC line 20��
trap ���һ��ֻ��**���� + Ӧ�� + ����������װ**��ͷ��صĲ��Թ��ӣ���������������
æ�� ~10 ms ���ӡ��

```
p4 ttest: n=10 raw=0 v0=404538 v1=565490 op=20000000 line=20 clic=1fc00100
```

- `v1-v0 = 160952` �� 10.06 ms��16 MHz���� **���� 10 ���жϣ�1 kHz**��
- `raw=0`��`clic=1fc00100`��ÿ�ζ���Ӧ��CLIC �����ں˶�������
  ��˳��ȷ��֮ǰ"line 20 ����д"�� halt ʱ JTAG �ļ��󣩣�
- ͬʱ `tick self-check: 19`��MTIP ϵͳ tick ����Ӱ�졣

���ۣ�**SYSTIMER ������ / target װ�� / �жϾ���Դ 53 / CLIC line 20 / Ӧ��
������·�ڸ��뻷������ȫ����**��`CONF` ��Ҫ bit30������������ bit24��COMP0 ���ӣ���

### �ӵ� tick �ϣ�ֻ��һ��

��ͬ�����߼��ӽ� `plat_timer_tick()`������������װ��ISR ��������������
`tick self-check: 1`����� `tick_count` ���� 1����Ĵ�����

```
T0_LO = REAL_TARGET0 = 391199 (= v0 + 2��period��˵�� handler ȷʵ��װ��)
INT_RAW = 0, INT_ENA = 1, CONF = 0x47000000
```

�� handler ����װ��Ч�ˣ���֮��Ƚ�����Ҳ������������**ͬ���������ڸ���̽����
�������� 10 ��**�����ֻʣ tick ·������� `process_tick(f)` / `process_resched(f)`��
��һ����������������ֻ�� `process_tick`���ټ� `process_resched`����
���߰�̽�����װ�߼�ԭ���ᵽ `plat_timer_tick` �ĵ�һ�����ǰ���𲽼ӻء�

�����ѻ��˵� MTIP �汾�����飨`piperace 1 1` ok��`ls /bin | wc` 5 46 330����

### ����������ģʽ�Ǻõģ�"ֻ��һ��"�����Լ�����

�����Ѱ�����ģʽ��������һ�飨ISR ��**ֻ���� + Ӧ�𣬾�����װ**����

```
p4 ttest: period-mode n=15 raw=0 v0=399957 v1=641281 real=655966 clic=1fc00100
```

- `v1-v0 = 241324` �� **15.08 ms** �� **15 ���ж� / 15 ms = 1 kHz**��
- `real=655966`������ʼ target �� `v0+16000 = 415957`���� 15 �� ��t ӦΪ
  `415957 + 15��16000 = 655957` ���� **REAL_TARGET ȷʵ�� ��t ���ƽ�**��
- ��˵�� `TARGET0_CONF` �� bit30 ��������ģʽ��`TARGET0_PERIOD`��[25:0]��
  д 16000 ��Ч��`COMP0_LOAD` ��Ч������Դ 53 �� CLIC line 20 ��Ч��

����֮ǰ����"��������ģʽֻ��һ�Ρ�����������װ"��**����**���Ǵ�����
handler ����д�� target + `COMP0_LOAD`����Ӳ���Լ����ƽ���ܡ���ȷ��������
����ģʽ + handler ֻ `INT_CLR`��

### ��Ȼ���ڣ��ӵ� tick ���һ���û�����ȡָʧ��

����ģʽ�ӽ� `plat_timer_tick()` ������ͣ�ڣ�

```
mepc = mtval = 0x4ff68000   (__app_base)
ra = process_init
mcause = 0x08000001         (instruction access fault)
```

�� `process_start_shell()` �� `apply_protection()` + `plat_enter_user()`
֮��һȡָ�ʹ������Ͷ�ʱ�������޹أ�����̽������ 15 �Σ�����һ��Ӧ�������
�������ӡ `pmpcfg0/pmpaddr0..3` �� `__app_base` ���������֣���μ��˴�ӡ
��������̨�̵��ˣ���Ҫ���� `kprintf` ֮��İ취��������д�ڴ����� JTAG �ض�����

### M ģʽ����̽�룺ȡָ�������ģ�������Ȩ�޲�

����������"�� M ģʽֱ������ `__app_base`"���о�ʵ�飬���������ɰ�ȫ�汾��
����ڵ�һ������ʱ���� `jr ra`��`0x00008067`������ `ra` Ϊ���ر�ǩ�� `jr entry`��
ִֻ��һ��ָ�����ջ�����ļĴ�����ȡָ����ʱ�� trap ���Ӽ�¼���ص����ر�ǩ��

����������MTIP���µĽ����

```
[p4] probe jmp=1 mc=0 mepc=0 mtval=0
```

`jmp=1` = �������ָ��**ִ�гɹ���û�� trap**�������ַ���

- **���ǵ�ַ/��������**�����ڿ�ִ�С���ַ���ڡ�L2MEM ����Ҳ�ԣ���
- **��Ȩ�޲�**��PMP �� SoC �� APM/PMA �� U ģʽ�¾ܾ�ȡָ���� M ģʽ����顣

����ȷ�ϵĵ�ַ������0x4ff68000 - 0x4ff00000 = 0x68000 �� 416 KiB������ HP L2MEM
��768 KiB��cache-able ����� 0x4FF0_0000��֮�ڣ���Ƭ�� SRAM������ PSRAM��

### �ڻ�ʧ�ܵ� systimer �����̽���Լ��������û����

��ͬһ̽��Ž� systimer �汾��`tick self-check: 0`��`starting /bin/sh ...`
֮��û���κ� `[p4] probe` �С���Ҫô���� `kprintf` �ֱ�����̨���ˣ�Ҫô��
`process_start_shell()` ֮ǰ��ͣס�ˡ�������һ���Ľ�������� `kprintf`��
��̽����д�� `g_probe[]` �ڴ����飬�� JTAG �ض���������ͨ·�����һ����
���ܿ���̨Ӱ�죩��

��һ���嵥����˳�򣩣�
1. systimer �����£��� JTAG �ض� `g_probe[]`��`jmp`��`mcause/mepc/mtval`��
   `pmpcfg0..3`��`pmpaddr0..3<<2` ���� �ж��� PMP ���䲻�Ի��� APM �ܾ���
2. ���˵Ķ��գ����û����ڻ��� L2MEM ����һ�� 64 KiB �����ַ���� non-cache
   ����������Ϊ�Ƿ�仯�������˾��Ǵ���/���ԣ���Ȩ�������޹ء�
3. ��ȷ���� PMP���˶� `plat_board_task_protect()` �����������Ƿ񸲸�
   `[__app_base, wx)`��ע�� RV32 �� `pmpaddr` ����� `addr[..:2]`���Լ�
   L λ��λ�󲻿��ٸġ�
4. ����������"��ʱ������"����Ϊ"������һ���������û�����tick ֻ�ǰ�ȡָ
   ���Ⱪ¶����"������ʱ���������ڸ������������ 15 ��/15 ms��

### ����ʵ��ķ������� + ���ս��

**�ȳ���һ����������**����һ�ֵ� M ģʽ����̽������**��������**�������������
U ģʽȡָ��������ͨ�ģ������Ǹ� `jmp=1` ���ų��κζ������о�������ʧ������������

**�������ų�"��ַ�ƶ�"**�������ϰ壩��

```
MTIP   : __app_base=0x4ff68000  __kernel_end=0x4ff67f80
SYSTIMER: __app_base=0x4ff68000  __kernel_end=0x4ff67fa0
```

�������� `__app_base` ��ͬ���ں�ֻ�� 0x20 �ֽڣ�û�� 0x4000 ����߽磩��
����"�� tick Դ �� ��ַ�ƶ� �� PMP ���Ƕ���"��������
`plat_board_task_protect()` ��ʵ��Ҳ���ˣ�`pmpaddr0=lo>>2`��`pmpaddr1=hi>>2`��
`pmpcfg0 = 0x0F00`��entry0=OFF �� TOR �½磬entry1=TOR|RWX������λ�� A �ֶζ��ԡ�

**�ڴ���գ�CPU �����JTAG ֻ���ڴ棩**���ڳ������ systimer �����

```
stage=4  value=0x5fca0  raw=0  ena=1  conf=0x47000000
clic20=0x1fc00100  intmap=0x14  handler_ran=1  tick_count=29
mcause=0x08000001  mepc=0x4ff6c000   (= __app_base + 0x4000, �������)
```

����������**systimer tick ������������ǹ�����**��handler ������29 �� tick��
CLIC �� CPU ������������`tick self-check: 0` ֻ���Ǵδ�����û����/���̡�
������ʧ������ `0x4ff6c000` ȡָ��

**PMP ����**�����������û���һ������ 4 GiB �� NAPOT RWX��L=0����**��Ȼʧ��**
�����Ҹ���ͣס���� `tick self-check` ��û������������Գ�����**���� PMP ����
�ܽ���**�ģ���Ҫ����������һ�β����ͬһ���ڴ���գ��������� kprintf ���ŵ�����
ͬʱȷ�����ڱ���û���������⡣

��һ����һ��������ȫ���ڴ���գ���
1. `stage` �������� `process_start_shell()` ȫ�̣������� / ������ / apply_protection /
   ���û�ǰ����
2. ������� `pmpcfg0..3`��`pmpaddr0..3<<2`��ʵ������������̽������
   `[__app_base, +16)`��`[0x4ff6c000, +16)`��
3. ��ԭʼ PMP���� 4 GiB NAPOT ���ڣ����˶Ա� `stage` �� `mcause/mepc/mtval`��
4. �����޷���PMP ��������ӷ��ţ�`_app_start/_app_end` һ�� `PROVIDE`���Ƶ���
   ��Ҫ�ٰѷ�Χд���� `plat_board_task_protect()` �

### �ش�������������û���أ�ȡָ������"���"����"ԭ��"

��"һ��������ȫ��֤��"��̽�루֤��ȫ�� `g_ev[]`��JTAG ֻ���ڴ棩��ʧ�ܹ������������ˣ�

**ԭʼ PMP**

```
stage=4  entry=4ff6c000  sp=4ffbbef0
mepc=4ff6c000 mcause=08000001 mtval=4ff6c000
cfg0=20800f00  pa0=4ff6c000  pa1=4ffbc000    <- [4ff6c000,4ffbc000) TOR|RWX
cfg1=00001d00  pa5=4ff4cb7c  pa4=0           <- ��һ�� [0,4ff4cb7c) RWX
mem = 004c4502 27a12f89 1101a001 cc22ce06
```

**4 GiB NAPOT RWX ���ڣ�PMP ȫ����**

```
cfg0=2080001f  pa0=fffffffc                 <- �������� 4 GiB��U ģʽ����
mepc=4ff6c000 mcause=08000001 mtval=4ff6c000   <- ����ʧ��
mem = 004c4502 27a12f89 1101a001 cc22ce06       <- һģһ��
```

�������ۣ�

1. **���� PMP**��PMP ȫ����Ȼ��ͬһ��ַʧ�ܡ�
2. **��ڴ������ݲ���ָ��**��opcode �ֱ��� `0x02 / 0x09 / 0x01 / 0x06`��
   �����ǺϷ� RISC-V ָ�Ҳ����˵**������û�аѾ���д�� 0x4ff6c000**��
   `instruction access fault` ֻ��"����δ�����ڴ�"�Ľ��������Ȩ�޲����⡣

������������Ҫ��д�ɣ�**systimer ������ exec/������ûд����**��MTIP ������ͬһ��
��ַ�����ܵģ�`piperace 1 1` ���������ַ���ܣ������Բ���һ���ڼ���·���� tick
�Ľ�������������� ROM flash ���ڼ����� tick��P4 �� flash ����Ҫ�� cache/���
��Ĭ�����������ľ������ݱ��ƻ���ɴ�ûд��

��һ������Ȼ���ڴ�����ŵ������� kprintf����
1. �� loader ��ǣ�Ŀ���ַ�������ֽ�����ʵ��д���ֽ�����д������̻ض���
   ��һ���֣�`g_ld[0..7]`����
2. ͬʱ�� ROM flash ���ķ������ tick ���������ǲ���"���ڼ� tick ����"��
3. �����ڼ�� tick �� CLIC �� `ie` ���㡢�������ٿ�����Ϊ������һ�Ρ�

�����޷������䣩��PMP ����� `_app_start/_app_end` ���ӷ����Ƶ�����
"���������ɱ� tick ���"Ӧ���ڶ˿ڲ���ʽ��������ǿ�������

### �о���(a) ����֤��"tick ����"��������� exec ·���ϵ� CLIC ��д

�������������ģ�ͬʱ����̽���ֶΣ�mtval / mstatus / launch traps / `pmp1>entry` /
gran / impl / last trap����֤����Ȼȫ���ڴ����顣

**�ȳ���һ���������**����һ��˵"��������ǷǷ�ָ�opcode 0x02/0x09/0x01/0x06��"
�Ǵ��ġ���`0x004c4502` ����λ�� `10`��`27a12f89` ����λ�� `01`���� ��Щ��**�Ϸ���
RVC ѹ��ָ��**������һֱ���ڣ�����"û����"��

**(a) ��ȫ�� arm��`P4_TICK_ARM=0`��**

```
Halt cause (8) - ECALL from U-mode
stage=4  trap count=0x128(296)  tick_count=0
entry=4ff6c000  mem0..3 = 004c4502 27a12f89 1101a001 cc22ce06
```

�� shell �� U ģʽ�������ˡ����� 296 ��ϵͳ���á�**����ʧ�ܱ����漰 tick��**

**(b) ���� exec ·����д CLIC Ҳ���ƻ�������**

��һ�ֵ� (a) �� `p4_timer_reready()` ���ڣ������ `p4_tick_attach()`��д CLIC �к�
`mclicbase`�������ͬһ����Ȼը���� `p4_timer_reready()` ��ɿպ�������δ arm��
�� shell ����������Ҳ����˵��

> `plat_cache_sync_user()` �� `p4_timer_reready()` �� `p4_tick_attach()`
> ��д `CLIC_WORD(20)` + `csrw 0x3a0`��**�ڼ�������ִ�л�ѵ�һ���û������**��

�������ǰ"�� block_read ����д CLIC �е��� shell ���ȡָʧ��"��ͬһ�����⣬
�������˸ɾ��� A/B��ͬ��δ arm��ֻ����һ��������/���գ���Ϊ��"296 ��ϵͳ����"
���"���ȡָʧ��"��

**(c) `mcause` bit27 �� OpenOCD �ı�ǩ**

OpenOCD ��� `mcause=0x08000001` ��ӡ�� "PMP Instruction access fault"����
��ֻ������ cause 1 ��ͨ�����ƣ�����"ȷ�� PMP �ܾ�"��֤�ݣ�PMP ������
`pmpaddr0<<2=4ff6c000`��`pmpaddr1<<2=4ffbc000`��`pmp1>entry=1`�������ǶԵġ�

**(b) ��ʵ�֣�launch �ڼ���� IE��** ��д��`plat_tick_mute(1)` ��
`plat_enter_user()` ǰ���ã���һ�δ� U ģʽ������ trap �� `plat_tick_unmute()`��
����һ�� `tick self-check` ���� 0��Ҳû�� shell ��ʾ����**systimer �� init �׶�
������û��ʼͶ��**��֮ǰ������ 29 �� tick �Ǹ��������ģ������� mute ��û������
���鵽����һ�����Ƚ��"init ֮��Ҫ���ٺ��������һ�� tick"��mute �������塣

`main.c` �� self-check �Ѹ�Ϊ"���ۼ�ֵ�仯"������"���������Ƿ�Ϊ 0"����������Ϊ
���ڴ������󱨣���һ�־��˷���һ�֣���

### �ھ����� + �Ƚ���д����־������"��װ��������Զ"

**�Ƚ����������ֵ���Դ��** `251 ticks / 2 s` ���"2 ��"��������
`openocd -c resume -c "sleep 2000" -c halt` ����ʵǽ�ӣ�`g_cyc_per_tick`
��**���һ�� tick �ĵ�����**���������Բ�ͬ�׶Σ��Ұ����ǲ���д�Ǵ��ġ�
��ͬʱ�������ߵ�ģ����"�ӳٱ���������"������ CLIC ���𡪡���һ�㰴���Ѹ�����

**�Ƚ���д����־����д�߰汾��429 ��д / 426 �� tick��**��

```
ahead = cmp - now = 199,961 �� 199,968      �� ÿ�ζ������� 1 ������
```

����**�Ƚ�������û�б���Զ**��`now + period` Ҳ�����Խ��� 3~4 ��ļ����
��Щ���ֻ����"�жϳٵ�"�����ٵ��ڼ� `mtime == mcycle`��CPU ���ܴ��룩��
��һ��**�����жϵĴ���**��

**ROM ������ԣ�236 �� `plat_block_read`��**��

```
ÿ�� dt �� 26,460 counts �� 1.3 ms
mstatus ��� = 0x00000080������ = 0x00000080   (MPIE=1, MIE=0)
tick �ڵ����ڼ� 419 -> 419��û�� tick ���ȥ��
```

Ҳ���� flash ��·��**ȫ�� MIE=0**�����ں˵� syscall/IO ·���ձ���ˣ���������
tick �ͻᱻ���ε�ס������"ֻ�ڳ����񻵡�ԽæԽϡ"��ȫ�Ǻϡ�

**��д���޸��Թ����������ˡ�** ʵ���� `tick_next` Ψһ owner +
`tick_next += period` + �н� catch-up��`p4_timer_reready()` ֻ����ʹ��Դ����д
�Ƚ����������tick ���ȶ� 1 kHz��1501 ticks / 1.5 s������ `piperace 1 1` ��
`ls /bin | wc` **��ȫû�����**����ʾ�����ڡ���������ڣ�����û�н���У�����
���ܻع飬���Ի��ˣ����� HEAD��

**��һ���������ȼ���**��

1. �� `mstatus.MIE` ��**� 0 ����**���俪�����õ㣨syscall ���/���ڡ�
   ROM ���/���ڡ�tick ��ڸ���һ�� + һ��"��ǰ�����"�ۺ������ֱ��ָ��
   ��˭���жϹص��ġ�
2. ˳���� console �� 250-tick ���׸ĳ�"tick �� mtime ��ʱȡ�ȵ�"���ù�����̬
   ��"���ͣ����"���"��һ�����"�����ٷŴ�ɸ��Ѷ���֢״��
3. �ض� `0x3a0`��mclicbase���� `CLIC_WORD()` �õĻ�ַ�Ƿ�ͬһ�ף�`init` ��
   `attach` ������д `0x20800000`���� CSR �ض���ͬ���� exec ·����д CLIC ��
   ���������˻��ơ�

### �����������ӳٸ��� SYS_WRITE�������� 2,000,000 ������

��"�ٵ�"���˹��򣨳ٵ��������һ�� syscall�����һ�� ROM ����ʱ����ʱ�� mstatus��
`0x3a0` �ض������� `piperace 2 8`��

```
late=20083 ms  nr=0  (SYS_EXIT)   mst=0x80
late= 3672 ms  nr=0
late=   40 ms  nr=1  (SYS_WRITE)
late=  6.8 ms  nr=13 (SYS_YIELD)
late= 3199 ms  nr=1
late= 4199 ms  nr=1     <- �������� tick ���� 4 ��
```

**�����뼶�ӳٶ������� `SYS_WRITE` ֮��** `usj_putc()` �� FIFO ��ʱ����
2,000,000 �Σ��� syscall �� `MIE=0`��һ������Լ 50 ms/�ֽڡ���һ�� 30 �ֽھ���
1.5 ������δ��ڡ������"�ӳٱ���������"����Ǹ��ӳ١�

˳��ȷ��������

- `0x3a0` �ض� `0x20800f00`���� `CLIC_BASE = 0x20800000` ͬҳ���� 12 λ�� WARL����
  ���� `mclicbase` �� `CLIC_WORD()` �õ���ͬһ��ַ��**exec ·����д CLIC ������
  ������"���׻�ַ"����**��
- `.Lrestore` �﷢�ֲ��޵�һ�������⣺�����û�̬ʱ���� `mstatus` �� frame �ָ���
  ���� frame ���� M ģʽ trap �ﱣ��ģ�`MPIE=0`����������� `MIE=0` ���û�̬��
  �˺���Ҳ������ tick�����ڷ��� U ǰǿ�� `MPIE=1`��ʵ����ٵ���
  **20,083 ms ���� 3,672 ms**���ٵ��Ӷ������󽵵� 360 ms����

**��δ�տ�**��`piperace 2 8` ��Ȼͣ�� `  s`��3 ���ַ�������ʹ������ѹ�� 2000 �Ρ�
�����ó�ʱ"��д"��`return` ���ö˵��һ����Զ�����İ���Ҳû�䡣���� tick �޹أ�
�ǿ���̨д/����·���ϵ���һ���ߡ�

**���ύ**��`arch/rv32/start.S` �� `MPIE=1`��ֻ��һ����T0 PASS��T2 3/3 PASS��
P4 `piperace 1 1` ok��`ls /bin | wc` 5 46 330��������ʵ������ѳ���

### "ͣ�� `  s`" ��λ��USJ ���Ͷ˵㿨�������ǹܵ�/���ȣ�

��סʱץ�����ֳ���

```
�߳�: slot0 = shell WAIT_CHILD(2)��slot1 = pid 2 RUNNING
PC   = 0x4ff6c45a  (= app_base+0x45a) �� ������� a7=1(SYS_WRITE) ecall ����� ret
USJ  = 0x500D2004 (EP1_CONF) = 0x00000000   �� IN_DATA_FREE = 0
       0x500D2010 (INT_ENA)  = 0x00000004   �� һ�� USJ �жϱ����´�
```

����piperace �ĸ�������**�������� `write(1, ��)`**����Ϊ
`plat_console_can_take()` ���� `IN_DATA_FREE=0` ��Զ�ش�"û�ռ�"��
`console_write_some()` ���� 0 �� `write_all()` һֱ yield ���ԣ������ͣ��
`"  s"` �� 3 ���ֽڡ�

���������ʵ��

1. `usj_putc()` �ľ�ʵ�������� 2,000,000 �κ�**��Ȼд��**������ FIFO д������
   �Ѷ˵���"��Զ�� free"�������ԭ�򣨱��ļ�����Ҳ��¼�� ROM ���µ�
   packet �ж�ûӦ���籩����
2. `INT_ENA` �� init �ﱻ���㣬��סʱȴ�� `0x04` �� **�ж�����ROM ��˵�������
   �������´���**�������ǵ� `plat_irq_service()` ֻ�� latch������ enable��
3. �������� tick �޹أ�`MPIE=1` + �������� tick ����ٵ��� 20 s ѹ�� 360 ms��
   �� `"  s"` ��ͣ����ȫ���䡣

��һ����һ���������ж�����

1. �� `plat_irq_service()` ��� `USJ_INT_ENA` ��д 0������ȫ����ѯ������Ҫ����
   �жϣ���ͬʱ**������ `IN_DATA_FREE=0` ʱд EP1**���������ֽڣ���
2. ���Կ������� `usj_putc` ��� `IN_DATA_FREE` ���� N ��Ϊ 0 ʱ���³�ʼ�� USJ
   �˵㣨д `EP1_CONF` �ĸ�λλ / ���� `plat_console_init()` ������+�� latch����
   ������ bring-up �ڵĶ��ף�
3. ���գ�`piperace 2 8` ���겢��ӡ `piperace: ok`���� `EP1_CONF` �ڿ���ض�
   ��Ϊ `IN_DATA_FREE=1`��

### ����о�ʵ�飺��������������"�ĸ���ַ�����ɴ���"

������������ `__app_base` ��� 64 �ֽڣ�

```
MTIP     app_base=4ff68000  004c4502 27a12f89 1101a001 cc22ce06 c84aca26 ��
SYSTIMER app_base=4ff68000  004c4502 27a12f89 1101a001 cc22ce06 c84aca26 ��   ��ȫһ��
```

- �������� `__app_base` ��ͬ���������**���ֽ���ͬ** �� **����������**��
  ֮ǰ"����û����"���ƶϳ������ϡ�
- MTIP ���û��������� `__app_base + 0x4000`��trap �� `mepc` ���� `0x4ff6c6xx`����
  systimer ��ȴ���� `mepc = __app_base`����������ȡָʧ�ܡ�
- ��������Ĳ���ǣ�**ĳ��"�����ַ"��ֵ�� `__app_base`**�������Ǿ������ݻ�
  ���ع��̡�

��һ��������֮�ı䣺ȥ��"˭�� `__app_base` �������/���ص�ַ����ȥ��"
��`PLAT_APP_BASE` �������ַ�õĵط����������Ǽ������������

### ��¼��������/���ݸ���

1. **PMP �����ֽ�**��RISC-V PMP �� A �ֶ��� `00=OFF / 01=TOR / 10=NA4 /
   11=NAPOT`�����Ը���ȫ�ռ����ȷ�ֽ��� **0x1F**��NAPOT|RWX������ 0x17 ��
   NA4��ֻ���� 4 �ֽڣ�����һ���õ� 0x1F �ǶԵģ�"PMP ���"���ɾ�̬����
   ��`pmpaddr0<<2=4ff6c000`��`pmpaddr1<<2=4ffbc000`���½纬��ڣ�֧�š�
2. **`mie` ��дӦ�����**����ź��� `mie` ���� 0��д����ȥ���������ſ���
   CLIC ����� `ie`����"���غ� 0"�� CSR �� `csrs` �����üپ�ֵ��д������Ч
   ���ڻ� tick Դʱ���������MTIP ������ `plat_timer_init()` ��
   `p4_timer_reready()` ��� `csrs mie, 1<<7` ��Ӧɾ����ֻ���� CLIC �� `ie`����

### ���ύ��53bcc8c��

- ���� U ʱ**��ʽ����** `mstatus`��MPP=U��MPIE=1���������㣩���������ݻָ�
  frame ���ֵ��frame �Ƿݵ�������
- Υ������ĳ� 4 �ֶΣ�`count / first_pc / first_frame_mstatus / path_id`��
  ֻ�ǵ�һ�Σ�����ָ��"�����ķ���·�����˹��� mstatus"��
- **�޵����Լ��� 7a6b750 ����Ĺ����ع�**��`kstack_check()` ��������ӡ
  `r->mstatus/mcause/mepc`���� arm/x86 �� `struct regs` û����Щ��Ա��
  `tos build -target arm` �� `-target x86` ����ʱ�����ʧ�ܵġ�����ʱ"T2 arm
  PASS"�Ľ��۲��ɿ���������Щ�ֶ�ֻ�� `__riscv` �³��֡�
- T0 PASS��T2 rv32/rv32smp/arm 3/3 PASS���޸������ܣ���ȫƽ̨����ͨ��
  ��arm��x86��rv32��rv32smp��rv32nc��rp2350��rp2350rv��esp32c3��esp32p4����

### �ֳ�������exec ·������������ȫ��ͬ������� `__app_base` �ľ��Ե�ַ

��"�ĸ� u32"���������� exec ·����¼ `window base / window size / ���������ص�
entry / д�� frame �� PC`��

```
MTIP     : base=4ff68000  win=0x4000  entry=4ff68000  pc=4ff68000   ����
SYSTIMER : base=4ff6c000  win=0x4000  entry=4ff6c000  pc=4ff6c000   ȡָʧ��
```

- **exec ·��û���˻�**��`entry == base` �������Ĳ��֣�16 KiB ���ڡ������
  ���ڻ�ַ��ʼ��������������ͬ��
- Ψһ�Ĳ���� `__app_base` ��**����ֵ**���ں˳��� 0x4000��`__app_base` ��
  `4ff68000` �Ƶ� `4ff6c000`��
- ����"ĳ�������ַ��ֵ�� `__app_base`"���� bug����"**�״��ڻ�ַ����**"����
  ��������ϴ�ǰ��������PMP ���� `0x1F`��NAPOT|RWX�����ڹ�����Ȼʧ�ܣ�
  ԭʼ������ `pmpaddr0<<2 = base`��`pmpaddr1<<2 = 4ffbc000`���½纬��ڡ�

���ۣ�**ȡָʧ���봰�ڻ�ַ�ľ��Ե�ַ���**������������ڼ��㡢�������ݻ� PMP
������ء���һ�����ɶ�����"�� 16 KiB ����Ϊ�״���ʱ�� I-cache/PMA ����"��
�Լ�"�ں˿�� 0x4ff6_0000 �߽�"����±�����0x4ff68000 ���� 0x4ff6c000 ��
�Ż�������һ��������״�����ΪŲ�� `0x4ff70000`��64 KiB ���롢���� L2MEM �ڣ�
����һ�Σ���ַ������ΪҲ�� �� ���ǵ�ַ/���Բ㡣

### �������죨����δ��������������ȼ���

1. **ȫ target build-only բ**������Ǳ���ʧ�ܣ�build matrix �� test matrix
   ���硢�����˵�ץס����ȷ�ϸ��� arm��x86��rv32��rv32smp��rv32nc��rp2350��
   rp2350rv��esp32c3��esp32p4��
2. **ƽ̨�޹ط�����** `regs_pc()/regs_sp()/regs_irq()`���� arch ����ʵ�֣�
   ��ϴ��벻ֱ�����ֶΡ�����"���ֶ�ĳƽ̨ûʵ��"��ɱ����ڴ���
3. **`g_mst_viol` �ķǿ��Է���**����ʱ��ĳ������·���Ļ�"���ݻָ� frame"��
   ȷ�ϼ�������㣻����ʵ�ж��õ��� **frame ԭֵ�������ڹ���֮ǰ**
   ��`first_frame_mstatus` ��ľ���ԭֵ����˳��Ҫ��һ��ȷ�ϣ���
4. pipe ������֧"����/�˳�����" + �ϳɹ��ж�������ͬһ�ֲ�׮��

### �û������� PIE��Ų�� `__app_base` ��ʵ����

**�ȷ��"������"�������**��`user/user.ld` ��ȷд��"Position independent:
link near 0, the kernel relocates to APP_BASE"��`. = 0`���ض�λ���ں���
`ifmt->load()` �ﰴ `bias = load_base - 0` ��ɡ����Ծ��񲻶��� 0x4ff68000��
"������ת��� base ֮��"�������Ͳ�������

**Ų�� `__app_base` ��ʵ��**�������ӽű���ʱ�ĳ� 64 KiB ���� ��
`__app_base = 0x4ff70000`��MTIP ��������

```
tick self-check: 6 tick(s) after boot
starting /bin/sh ...
TinyOS shell (pid 1). Type 'help' for commands.
tos>
```

- shell **������**��˵�� 0x4ff70000 ��������"����ȡָ"����
- ����� `piperace 1 1` **û���κ����**��ͬһ�������� 0x4ff68000 ����
  `piperace: ok`����

���ԣ�**�û�̬�ܷ��������� `__app_base` �ľ����ַ**������������������
"ĳ����ַһ�ɻ�"��ô�򵥡��������ַ���ں����һ��䡣������ӡ֤��
"������� �� �������"������������**�����ɺ�**�����ǲ�������

### ��˵���β���飨���ɱ���

1. **�� app ���ڶ���**��`kernel.ld` ���һ���̶��� `__app_base` + ASSERT
   `__kernel_end <= that`�������ں��������Ӱ���û�̬���������ʵ��˵��
   "��㶤һ�����ߵ�ַ"Ҳ����ȫ��0x4ff70000 �� piperace �ͻ��������Զ�֮ǰ
   Ҫ�Ȳ���"��Щ��ַ����"�����������������ף����ܿ��ԡ�
2. **����ʱ��һ�� U ģʽȡָ̽��**���� U ģʽǰ����С frame ָ�򴰿ڻ�ַ��
   ʧ������ trap ���Ӽ�¼���ָ���Ȼ����ȷ��
   `app base ���ڲ���ִ����/�����ӵ�ַ����`�����ڴ�����д��
   "��ǰ����״̬�����ں����С��ĳ��ֵ"������"����"ʱ��ͳɱ���ֹ��
3. **����բ**���뱾�����޹أ���Ȼ��Ч����
   - ȫ target build-only������Ǳ���ʧ�ܣ�build matrix ��������ˣ���
   - `regs_pc()/regs_sp()/regs_irq()` ƽ̨�޹ط���������ϲ������ֶΣ�
   - `g_mst_viol` �ķǿ��Է��� + �ж�˳���ʵ���� frame ԭֵ������֮ǰ����
   - pipe ����"����/�˳�"���� + �ϳɹ��ж�������

### ͨ�ý�ѵ��д�������ֹ�ٷ���

"�� X �ͻ�"ʱ������**�� X ��˳���ı���ʲô��**����������롢���֡���ʼ��
˳�򣩡�������ǰ�εĽ��ۼ�����Ѻ��"tick Դ"��������ϣ�����ֻ�����ں˳���
16 KiB���� `__app_base` ������һ���硪�������ĸ�����"app ��ַ���ǲ�����"��

### ���"��ַ��˵"�����һ�Ŷ��ӣ�0x4ff6c000 �ǿ�ִ�е�

��"scan alignment, judge with prompt + help"��˼·������������˵Ķ��գ�**�� MTIP
��������ȫ���� systimer**��ֻ�� `__app_base` ��ʱŲ�� 16 KiB ����
��`ALIGN(__kernel_end,0x4000) + 0x4000` �� `0x4ff6c000`����

```
__app_base = 0x4ff6c000
Halt cause (8) - ECALL from U-mode
mepc = 0x4ff6c698          �� base + 0x698��shell �����ܲ��� write
```

- **ȡָ�ɹ���shell ������**���� `base+0x698` ������ syscall ��װ����
  ���� `0x4ff6c000` ����"����ִ����"��**���������˵��֤α**��
- ����֢״��"û�����"��Ҳ�����Ѿ���λ�� **USJ �˵㿨��**��һ�ء�

���������ʽ�ֿ����ҵ�һ�ز�����"��ַ"���⣺

| �� | �о� | ��״ |
|---|---|---|
| ȡָ/���� | ��ʾ�� / U ģʽ syscall | `0x4ff68000`��`0x4ff6c000`��`0x4ff70000` **����������** |
| ��� | �� U ģʽ syscall �������ղ����ֽ� | **USJ IN �˵� `IN_DATA_FREE=0` ���ٻָ�** |

�ڶ��ص���ѽ��ͣ������й۲�һ�£���**�豸��������û��/û�ڶ���ʱ��д**��
FIFO ���� �� `usj_putc` ���� 2,000,000 �κ���д�� �� �˵���� `IN_DATA_FREE=0` ��
��״̬ �� �˺����������ʧ���������Ϊʲô"�ܲ��ܿ������"���沼��/ʱ��Ư��
����ͬ����������ʱ��ͬ����Ҳ������ `piperace 2 8` ǡ��ͣ�� 3 ���ַ���

**��β���������������Ҳ£�**��
1. `usj_putc`��`IN_DATA_FREE=0` ʱ**����д**�����ֽڣ��������� N ����������
   ��ʼ���˵㣨�� `INT_ENA`/latch����д `EP1_CONF`��������Ψһ�ܰѶ˵��
   ��״̬�Ȼ����Ķ�����Ҳ��"������ʱ����"ʱΨһ��ȷ����Ϊ��
2. ��һ����פ������`usj_full`��������ʱ�������� `usj_reset`�����³�ʼ����������
   JTAG ��ʱ�������оݲ��ٿ�����̨��
3. �о���"��ʾ�� + help ����"��**���� piperace / pipe**��

> ������¼����ǰ"��ַ�����û�̬�ܷ���"�� headline ���ϡ�������ַ����������
> ���ֻ�����ͨ�����Լ� `piperace`/pipe ��������������

### �ǵ���������һ����"δ�᰸����֪ȱ��"������"��ַ����������"

��һ��"������ַ������ �� ��ַ����᰸"��д��Ҫ�ġ�����������һ����ʵ��
**ͬ��ַ��ͬ����ֻ���**�ĶԱȣ�

```
MTIP    @0x4ff6c000 : ȡָ�ɹ���ECALL from U-mode��mepc=base+0x698��
SYSTIMER@0x4ff6c000 : ȡָʧ�ܣ�mcause=1, mepc=mtval=0x4ff6c000������ MPIE �޸�Ҳ����
```

������ȷ�ھ��ǣ�**��ַ���ǳ������**�������ص��Ǵι��������������ÿպ��� A/B
�ѷ�Χ���� `p4_timer_reready()`/`attach` �� exec ·���ϵ�������д��

��¼�ĳɣ�

> **δ�᰸����֪ȱ�ݣ�P4��**��systimer �����£�exec ·������
> `p4_tick_attach()`��`CLIC_WORD(20)` + `csrw mclicbase`�����õ�һ���û�����
> �����ȡָʧ�ܡ�**�����������ַ�ѱ��ų�**�����������ֽ���ͬ��MTIP ��ͬ��ַ
> ����������Ҫ��ȥ�����Ӳ��֡�

˳���˹�һ���£�systimer ����·����**û��** `mie` �Ķ���д������"��� mie
˳�ֽ᰸ systimer"��������`mie` ������Ȼ���ˣ�MTIP ·������ `32a5867`����

### USJ ��һ�أ��ȷ���"��������û��"��"��ѹ"

�ǰ���жϲ���"����д"������**������е�����û�������ڶ�**������̨��
OpenOCD �� JTAG��CDC �˿���û�˴�/û�˶���`IN_DATA_FREE` ������Զ����λ��
��ôд���ٶ��Ƕ��������ܰ�"�ܲ��ܿ�������湹��Ư��"���½��ͳ�**����̨����**��
�оݺܱ��ˣ���һ��"���������ֽ���/IN token ����"����������Ϊ 0 �� �ں����

�����ĵ㣨����Ҫ�ȣ���

1. **��Ҫ�ɼ�**����дҪ����ʵ��д���ֽ������� `write_all` ���ԣ������Ǿ�Ĭ
   �ضϣ����� `usj_bytes_dropped` ��פ������
2. **�������ֿ���**��`usj_backpressure`���������������˱����ԣ���
   `usj_no_host`��û�˶��������Զ�����**�������ö˵�**����
3. **�˵����õĴ����������������¼�**�������µ� IN ���� / `IN_DATA_FREE`
   �ָ���������"���� N ����"����äĿ��д `EP1_CONF` �����������ڶ�����һ����
4. **�оݲ��ܺͱ�����ͬһ���**��`��ʾ�� + help` ���� USJ ������USJ ���˻�
   �����ԡ������������̨�޹ص� `g_alive_mtime`��tick ���¡�JTAG �ɶ���ʵ��
   1.2 s �ڴ� 0xd2b574df �ߵ� 0xe161c117��������о�������

����һ�����˷�֤������������"64 �ֽ� FIFO д��"���ضϵ�Ӧ��д�����ƶ���
�����һ��һ�����и���һ�Ρ����ضϵ���ű� �� ���������ʼ��ͣ��ͬһλ�� ��
"�˵��һ��ʼ��û�� free"��������"û�˶�"������

### ���̼��ɣ��⼸���Ѹ�������ѧ�ѣ�

1. **֤αʵ�������ʧ����������**����M ̽�롢���ֵĵ�ַʵ�鶼���ڽ������������ġ�
2. **����/̽������"ȷʵ��Ч"�Ķ���֤��**����PMP ����ֻ���� `cfg0`��û��
   `pmpaddr0`��NAPOT �����Ϳ� A �ֶΣ�`11`=NAPOT����`0x1F` �Ŷԡ�
3. �ǵ�д"�۲� + δ�ų���"����д"�ѽ᰸"��������һ���˻����Ŵ��Ľ��۲顣

### ��40 �����������������Ŀӣ�2026-12-06��

��һ����֤α������"����"�������������Լ����������Ĳ����˵��������
��һ�������Ų飺

1. **`p4-run.py` ÿ�δ� COM9 ���ḴλоƬ**��`rst:0x17 CHIP_USB_UART_RESET`����
   ���� `cat /proc/uptime` ��ÿ�������ﶼ��ʾ ~0.4 s ��**��ȷ**�ġ������Ӹ�
   ���� 0.4 s������ʱ��ͣ�ˡ���ǰ"tick ���� 0.40 s"�������������ϡ�
2. **JTAG �ں˱� halt �� `reg pc` / `minstret` ���ܵ�"CPU �Ƿ�����"���о�**��
   ��סʱ���� resume/halt ����ͬһ�� pc��`minstret` 2 s ֻ�� 13800����
   `mcycle` �� 4 �ڣ�mcycle �� halt ʱҲ���ߣ�����������̬ͬ���ھ�����
   2 s �� 468 ������Ҫ��"��û������"��ֻ�����ں�д�Ŀ��գ������� halt ������
3. **�� `usj_flush()` �� tick ���õ�����ֵ� "15.3 s" �� "0.4 s" �ĶԱ�
   ���ܵ�֤��**���������ж����ܲ���"�˿ڴ�ʱ��û�и�λ"������"USJ д
   �������ʱ��"Ŀǰֻ��**�۲쵽һ����أ�δ֤ʵ**����������Ȼ���� tick
   �����裬�����Ƕ�ʱ���ж����� USB I/O �����Ͳ���������������Ϊ��֤ʵ��

### ��Ȼ��������ʵ

- `mintstatus`��CSR 0x346��**���ɶ�**��������Ƿ�ָ�����루ʵ�⣩��
- ��סʱ���ں˿��գ�`process_snapshot`���� syscall ˢ�£�tick ����Ҳ�ܶ�����

  ```
  tick 409  ps_tick 409   wait_block 2  wait_wake 1  lag_push 0
  pid 1 WAIT_CHILD(wait 3)  pid 3 running  pid 4 ready  pid 5 ready
  ```

  ����shell �ڵ� piperace��piperace �ڵ� pid 3��pid 3 ռ�� CPU ���ٽ�ϵͳ
  ���ã������������� ready ���ò������ȡ�**���Ƕ�����**��lag/wake ������
  �Ե��ϣ�����"ռ�� CPU ���������ó�"��
- ͬ��״̬�� `mcause = 0x081f0008`��MPIL=0x1f���� `0x08000008`��MPIL=0��
  �����ֹ����û�̬��������**�̶� pop �� 0**��`.Lrestore`������Ϊ�û�����
  ��Զ���� 0 ������������ϵ�ṹ����ȷ��д�������� 0x1f �Ǵ��ǲ���Ԫ�ס�
- ������һ�����У�ͬһ�����ڣ���`cat /proc/uptime` 0.404 �� `sleep 1000`
  �� 1.405��+1.001 s��ʱ����������`ls /bin | wc` = `5 46 330`��
  `piperace 1 1` = ok��`piperace 2 8` / `2 1` / `1 8` �Թ���

### ����̨

- һ�ΰ������ֽڻᶪ��429 �ֽڽ� 13 ����������ֻ�յ������ַ���������
  **һ��һ�ֽ�**���˵�æʱ**�н�ȴ�**��20000 �Σ������������������޽�
  ������ץԭʼ�ֽڿɼ����������������ʾ����
- `console_putc()` ĩβ�ָ� `plat_console_flush()`��tick ������ USJ��

### ��һ������˳��

1. ץ pid 3 �ڿ�סʱ��**�ں�ջ**������"running"�Ҳ��ٽ� syscall�����ж�
   �������û�̬��ѭ����������ĳ�� syscall ��תȦ���о��� `saved`/`kframe`
   ��� mepc/ra�������� halt ʱ�� pc��
2. �����û�̬��ѭ������ piperace �� `write_all`/`read` �ڶ�д/�̶����
   �����������Լ� `-w`/`-r` �ӽ��̵��˳�·����
3. �����ں���� `pipe_write` ������� `block_on_pipe_locked` �Ƿ����
   ���ߵ��������� `g_wait_block`/`g_wait_wake` �� `wpipe/wdir` ���գ���
4. �������ٶ� tick Դ��`sleep 1000` ������ͬһ�����ڸ��� +1.001 s��

### ��40 ������tick ��"ϵͳ���÷籩"�������������ȼ��ͣ�2026-12-06��

��һ��"pid 3 ��ô�Ῠ tick"�������������ˣ�

- **MPP ֱ��ͼ**��trap ring �� `mcause`��CLIC �� `mcause[29:28]=MPP`����
  `g_tr_mpp_m=408`��`g_tr_mpp_u=367`��`g_tr_m_userpc=1`��
  ��"�û� pc ȴ�� M ģʽ����"�� **1 ��**����һ�������������**Ȩ��й©���ڣ�
  �����Ǳ��ο���������**��
- ��סʱ��ȥ�� WFI �Ķ��չ�����CPU ȷ�����ܣ���2 s �� `minstret` �� **2500 ��**��
  `ring_n` �� **27441**����13.5k ��ϵͳ����/�룩���� `tick_count` ֻ��
  **2**��`mcause=0x08000008`��MPIL=0����`mstatus=0x80`��CLIC line7 `ie=1 ip=1`��
  ���� **CPU ���š�ʱ��Դ pending�������˱�=0��tick ȴ������Ͷ��**��
- ���pid 1��shell���ڵ� pid 2��**pid 2 �� ready��ȴ��Զ�ò�������**��
  pid 3 һֱ running��ÿ�� 1.3 ��� write/read��

���������㣬���������

1. **tick ��������**��Լ 1�C11 ��/�룬���� 1000������ tick handler ���
   line 7 ��һ�� `ie` 0��1 ��ǿ�Ʊ��غ�ͬһ������ 1�C2 tick/2 s ���
   253 tick/2 s ���� **���������˵�� CLIC �� MTIP �� pending ���ǿ�
   �Ƚ����Լ����´���**������ķ�����ʵ���Եģ����ܴ�����ڷ�����жϣ���
   δ���롣
2. **���ȼ���**��`tick` ���� M ģʽ��ϵͳ������ʱ��`process_resched()` �����
   �ܾ��л���һ���� 13.5k syscall/s ѭ������������� ready ������Զ�����С�
   ���� tick �����޹ء�����ʹ 1 kHz��ֻҪ syscall �ܶȸߣ�����Զ�Ϊ M ģʽ��

��һ�������ɶ�����֤���޷���

- **A��ʱ�䲻����**��`syscall_dispatch()` ��ڼ�� `mtime >= mtimecmp`��
  ���ھͲ���һ�� `plat_timer_tick()`����װ+�����������գ�syscall �籩��
  `/proc/uptime` ����ǽ��һ�¡�
- **B�����Ȳ�����**��syscall �����û�̬ǰ�����и������ȼ� ready �����
  �ó���`preempt_if_higher` �ĵȼ۵㣩��������ֻ�� tick ���С�
  ���գ�`piperace 2 8` �� ready �ĸ��������õ� CPU��

���鶼�������е� `g_ps_snap` / `g_tr_*` / `tick_count` �У�����������̨��

### ��40 ���������ȼ����Ļ�����ȷ�ϣ������޷�����ع� `ls | wc`

���ƣ����ü�����ȷ�ϣ�2026-12-06����

```
g_tick_user = 4      g_tick_kern = 395     (399 �� tick ����)
g_rs_req = 399  g_rs_take = 5  g_rs_skip = 395
```

- `process_tick()` �� quantum ֻ�� **tick ����û�̬** ʱ�ŵݼ���tick ֻ��
  4/399 �����û�̬�����඼���ں��� �� quantum �������� �� `need_resched`
  ��������λ �� ready �ĸ�������Զ����ѡ��**"�������û����"**�����Ƕ����ѡ�
- ͬһ������`piperace 2 8` �ڼ� 2 s �� `ring_n +1849`������ȫ�� tick����
  ϵͳ����ֻ�� +16�����ӽ������û�̬��ת��

�����޷����Թ���**���ܾȻ���̣��������� `ls /bin | wc` �ع�**��

1. �� quantum �ݼ��Ƶ� `plat_fault_is_user()` �ж�֮ǰ��tick �����ں�Ҳ������
   ֻ�� `process_resched()` ����ʱ��Ҫ���û�֡����
2. �� syscall ���ص�����ʱ���� `need_resched`��`out == r` �ŵ���
   `process_resched`����

�����`piperace 2 8` �ĸ��������õ� CPU������**����**��`g_ps_n` �ص� 1����
�� `ls /bin | wc` ֮�� shell ���� `write()`��`g_last_nr=1`��`g_ps_n=1`��
`g_sc_n` ���������������ٴ�ӡ�κζ��������ζ����ˣ�main ���� `c2fdc82`
��`ls /bin | wc` = `5 46 330`��`piperace 1 1` = ok��`sleep` ��������

����һ����¼��ͬ�����ˣ�δ������֤����`console_echo_tick()` ÿ tick ���
drain 1 �ֽڣ����� tx_room=63 ʱ tick �� echo ��ÿ�ֽ����� ~0.1 ms���Լ�
`plat_console_tx_room()` ʵ����ֻ�� 1 �ֽ�/����

��һ��Ӧ�Ȳ�"Ƶ����ռΪʲô���� `ls | wc` �� shell ���� write"��������
����������һ�޷����о��� `g_ps_n`/`g_last_nr`/`g_sc_n`����������̨�����

### ��40 �տڣ�MIL ���� 31 �ĸ������޷���2026-12-06����ʵ�⣩

ǰһ�ڰѹ���� tick Ͷ�ݣ���������ֱ��֤�ݺ��޷���

**ֱ�Ӳ���**���� `piperace 2 8` ��סʱ�����ں���� CSR��P4 eco7 ��
`mintstatus` �� **0xFB1**������ 0x346���� 0x346 ��Ƿ�ָ���

```
mintstatus = 0x1f000000   -> MIL = 31
mintthresh = 0x0f
clicint7   = 0x1fc00100   ip=0 ie=1���Ƚ����Ѱ� +1 ms װ�ã�
mcause     = 0x081f0008   MPIL = 0x1f
```

����**��ʱ���߱����� 31 ������ MIL Ҳ������ 31**��CLIC �Ĺ�����"���� > MIL
��Ͷ��"��31 > 31 ��������������Զ��������`mstatus.MIE` �ǿ�д��
��ʵ�� 0x1 -> 0x9 -> 0x1�����������Ĺ���

**MIL Ϊʲô��ס**����ź˵� `mret` ֻ�� **`mcause[31]`���ж�λ��Ϊ 1** ʱ
���� `mcause[23:16]` ��д `mintstatus.mil`���쳣���ز���������𡣶�������
�ָ�����**��һ�����񱣴��֡**����֡ͨ������һ�� `ecall`��bit31=0��������
tick �������� 31 ����δ�� pop��������� MIL=31 �����ܣ�֮���� tick �Լ���
����������ͬʱ������Ϊʲôֻ�ж����/��ʱ������ʱ�ŷ�����

**�޷�**��`arch/rv32/start.S`��`.Lrestore`����д�� `mcause` ʱ��bit31 ȡ
**��ǰ���ڷ��ص��Ǵ�����**�����ԣ�`csrr mcause` �� bit31����������֡��
�������һ�ݣ��û�֡�� `MPIL` �Թ̶�Ϊ 0���û�̬��Զ�� 0 �������ں�֡��
live MPIL���������жϷ��� pop һ�����쳣���ز� pop������һ�Ρ�

**ʵ����**��ͬһ������P4 COM9����

| ���� | ��� |
|---|---|
| tick ���� | 423 -> 3478 / 3 s����1.02 kHz����`g_tick_dt = 200190..200258` |
| `piperace 2 8` | ���꣨`g_ps_n` �ص� 1�������ٹ� |
| ���� | �������ʾ������ |

T0��19 �� target ȫ����ͨ����`go test ./...` ȫ�̡�

### ��40 ������MIL=31 ���ǳ������������̨�˵������"�� free"

**����ǰһ����** ֮���ֲ⵽ `mintstatus = 0x1f000000`��MIL=31��**ͬʱ tick �ȶ�
1 kHz**��423��3478/3 s��`g_tick_dt`��200k��������"MIL �� 31 ����ͣ��"������Ϊ
���������`.Lrestore` ��"����ǰ����� bit31 ���� pop"�԰���ϵ�ṹ��������
**���ܼ�Ϊ�޸�**��`piperace 2 8` ֮���ԻḴ�֡�

**��һ���Ƕȣ���"�ȿ���Ĳ�����"��������̨�˵��Լ��Ῠ����** ֱ�Ӷ�
`USJ EP1_CONF`��

```
g_room_ep1_conf = 0x00000000   ��1973 ������������IN_DATA_FREE �� 0��
g_usj_wr = 304  g_usj_flush = 304  g_usj_dropped = 0
```

����������� 304 �ֽڷ��ꡢ����Ҳ������֮��**�˵���Ҳ������ free**��
֮ǰ�� `plat_console_can_take()` �� free Ϊ׼������ shell �� `write()` ��
������`help` �ڼ� `g_last_nr=13`��yield��ˢ 2000 ��Ρ�д�� 0 �ֽڡ�tick ����
�ܡ��ⲻ�ǵ��ȡ����� tick����**д·����"�˵�æ"����"��Զ����д"**��

���� `plat_console_can_take()` �㷵�� 1���ֽڽ��� `usj_putc()`�����н�ȴ�
������������Ч���� shell ���ٻ�����`help` ��ص� `read`��`g_ps_n=1`����
���˵㲻 free �ڼ������Ȼ��ʧ�����ⱻ `g_usj_dropped` ��ʵ��¼��

**��δ����**��ͬһ������ `help` ֻ�� `g_usj_wr` ���� 4��= ���ԣ���2 KB ��
�����ı�����û����������Ҫ�� shell ��� `console_write_some` �Ķ�д����
·�������顣�оݼ����� `g_usj_wr/flush/dropped` �� `g_ps_n/last_nr`��
��������̨�Ƿ����֡�

### ��40 ���ģ��ϲ� IDF/Zephyr �� USJ ���� + ���ڵĿɹ۲����ϰ�

��"�ο�����ϵͳ"�˶��� USB-Serial/JTAG ��д����

- **ESP-IDF GH #19509**����λ�� CDC IN �˵����� `EP1_CONF = 0x0` ����״̬��
  `serial_in_ep_data_free` �� 0������ IN token ȫ�� NAK��**дһ�� `WR_DONE`
  �����ύ**���ɻָ���Լ 20 ms������״̬���� `INT_RAW = 0xb103`��
- **Zephyr** `drivers/serial/serial_esp32_usb.c`��ͬ���ڲ���дʱ��
  `txfifo_flush()`��ע��д�� WR_DONE �������ύ"�� USB bus reset ������
  �ύ"��
- **C6/P4 TRM**��`SERIAL_IN_EP_DATA_FREE` ��д WR_DONE ��Ϊ 0��ֱ������ȡ��
  ���ݣ�"FIFO ��"��"û����"�ڼĴ������޷����֡�

�ݴ˼��� `usj_unwedge()`��`INT_CLR` ȫ�� + `WR_DONE`��������ʱ����һ�Ρ�
`usj_putc` �н�ȴ���ʱ������һ�Σ����� `g_usj_recover` / `g_usj_recover_ok`��

**ʵ���Բ���**��`help` �ڼ����� 60 s ֻ�յ� 6 �ֽڣ����ԣ�+ 5 �ֽڣ���ʾ����
Լ 20 s ��ŵ����������ı�һ���ֶ�û�С����"ÿ�ֽ��н�ȴ� 20000 ��"��
���������� 2 KB �� ~10 ms/�ֽڡ�ȫ��������`g_usj_recover_ok` ��Ϊ 0��˵��
��� `WR_DONE` û�ܰѶ˵����״̬��Ȼ�����������Ҫ `in_ep1_st==idle &&
wr_addr==0` ����������оƬ��λ������״̬λ����

### ��� tick һֱ�Ǻõ�

���Ӵ���ʱ�������ζ���

```
48216 -> 51220 (+3004 / 3 s)
17815 -> 20818 (+3003 / 3 s)
```

**1 kHz��** ��ǰ `tick �� 400` �Ķ�������"�ո�λ"�������� open/close �ᴥ��
`CHIP_USB_UART_RESET`��JTAG �����Ŷ������� 0.4 s ��״̬��

### ���ڵĿɹ۲����ϰ�����Ҫ��

**���ڱ��ִ�ʱ��JTAG attach ���оƬ��λ**��ʵ����� `tick=78`��������
ȫ�����㣩������"����ִ���ڼ�ļ�����"��"�����յ����ֽ�"�޷�ͬʱ�⡣
���е�������Ѽ���д�� **RTC/retention RAM**�����ĸ�λ�����㣩��������
������������ں˰� `g_usj_*` / `g_wr_*` ֱ�ӻ��Ե�����̨��

��һ����ѡһ��

1. �ȰѼ����Ž� RTC RAM���ٸ��� `help`����λ���� JTAG ��"��һ��"������
2. ֱ�Ӳ� `EP1_CONF` ��״̬������������`in_ep1_st`/`wr_addr` ����Щλ����
   �� IDF ��������ȷ���� un-wedge��

### ��40 ���壺����"����"���ԵĽ����2026-12-06��

**1. `.noinit` ���䣨DRAM�������á�** �ش��ڴ�������оƬ��λ��ROM �����¼���
���񲢰Ѽ��ضε� memsz ���㣬`.noinit` Ҳ�����棻�粻��ȥ��ʵ�⸴λ����
`best`/`prev` ֻ���� 9 tick �Ķ������������� `help` ���ǴΣ�~20 s����������
Ҫ��������·������ RTC/LP RAM��P4 �ĵ�ַδȷ�ϣ���� `.noinit` �ŵ����ض�
֮�⡣

**2. `/proc/console` ���ã���ֻ�ڱ���������Ч**�������ڵ㣬���
`tick/last_nr/ps_n`��`wr/flush/drop/busy/recover`��`wr_in/len/room_n/ep1_conf`��
`int_raw/int_st`���������Ǹ��� `help` ֮��**����һ������Ļ��Զ�û��**��
˵���� 30+ ���� tick ����û���ܣ�RX ��ѯ�� tick ������� `cat` Ҳû����
ִ�С����"����̨��"�����أ�**�������ڼ���������ס**��

����ʵ�飨`USJ_WAIT_SPINS`����20000 �� ������������� `help` �� 30 s+��
200 �� �������ֱ�����루����·��Ҳ���ֽڣ���2000 �� ����������`help` ��
��Ȼ��ס������"ÿ�ֽڵȴ�"����Ψһ�ɱ���д����ı��ڼ仹�б�Ķ�����
CPU ��ס��tick ���� �� RX ������ �� ���ǿ������κκ���֤�ݣ���

**��һ��������������̨�븴λ��**���� tick ��������һ�� GPIO�������� LED����
���߰� tick ����д�� RTC ��Ȼ����ʾ����/��λ���ȡ�ж�"д�������ڼ�
tick �Ƿ�����"�����õ�����ж�֮ǰ�����ٸ� USJ ��ʱ�������

### ��40 ������USJ �ж�Դ���ҵ���22�����ý�ͨ��������ͣ�ڵ� 1 �ֽ�

**��Դ**��GitHub ��������Gitee �� esp-idf ������ԣ�ֱ���õ�
`components/soc/esp32p4/include/soc/interrupts.h`��

```
22  ETS_USB_SERIAL_JTAG_INTR_SOURCE      <- P4 ���� 22������ C3 �� 26
53  ETS_SYSTIMER_TARGET0_INTR_SOURCE     <- ��֮ǰ�ļ�¼һ��
```

**�� C3 ���������Ϻ�**��`drivers/serial/esp32c3/usj_console.c` �ǳ���ʵ�֣�
4 KiB �� + һ��һ�� + `SERIAL_IN_EMPTY`����

- Դ 22 ӳ�䵽 CLIC line 21���� line 21��`usj_irq_init()` ֻ�� RECV_PKT��
- **�ж�ȷʵ����**��`g_diag_n = 78`��line 21 ��ȡ�� 78 �Σ���
- ����һ�����г��� **4 KiB �� 0x00**��`g_usj_flush=4400` �� `g_usj_wr=364`��
  ԭ������ C3 ע��������ľ�������**�ж���� drain ��д�ߵ� drain ͬʱ�ƽ�
  `tail`**��C3 �� `plat_irq_save()` ��ס���� drain������©�ˣ����Ϻ� 0x00
  ��ʧ��

**��δ���**�����Ͼ��������������ɾ�����ʾ���������� `help` ֻ����
**��һ���ַ�**��ͣ����֪�ĳ���������

1. `usj_in_timer` ֻ���� `plat_timer_tick()`���� echo ��������
   `process_tick()` ��д�ġ�������û��ס"��ʱ��������д EP1"��
2. �ĳ�"д�������ſա�ֻ�� syscall ��ں��ж����ſ�"����Ȼ���ʼͣס��

**�ѻ���**�� `fc2ea3a`��19 target ȫ������`go test` ȫ�̣���������Щ�Ķ�û��
���� main����һ��Ӧ���� `process_tick()` �� echo ·�����֣���ȷʵ����
`trap_handler` �� tick ��֧����õģ��κ������﷢���� EP1 д����ͣ�ӣ���
echo �ĳ�"ֻ��� + �� line 21 �ж��ſ�"�������ж��Ѿ����ã���ʣ�µ����
һ����

### ��40 ���ߣ��о�ʵ����"�˵㿨��"���������縴λ�ļ���������

**�о����ؼ���**���� `plat_board_early` ������ԭʼ��"��ѯ FREE + дһ�ֽ� +
WR_DONE"���� 4 KB �ַ��������յ� `4710` �ֽڣ����ַ���β�� + ������������
**4 KB ���ܳ�ȥ**������ USB �˵㡢�������߶�û���⣬���������ǵĻ�/�ж�������

�ݴ������ų����� 64 �ֽڰ��� ZLP���� 63 �ֽڶ̰����� 1 �ֽ�/����ISR ����
�� drain��USB APB/48M ʱ���� PHY��IDF Ĭ�����ǿ�/`0x4200`�����Լ� syscall /
idle / �ж������ſյ㡪��**��û���� `help` ���������**��

��һ����������ʾ���� shell �� `write()`��syscall �����ģ�д�ģ�**��������**��
֮����ʧ���� **echo���� tick �������**��������������� TX �˵����ʣ�µ�
������"tick �յ� RX �� �� echo ���� �� �ſ�"��������

**��instrument��flash ����**��`0x60000`���� `lfs_offset` ֮ǰ�Ŀ���������
�ش���/attach ���ḴλоƬ��RAM �� LP SRAM ������ס��flash ���ԡ�����ʱ
`plat_timer_init` ֮��`kprintf` �ѿ��ã���������ӡ����һ���յ������
ϵͳ�������һ�Ρ�����֤�縴λ�ɶ���

```
p4 last: tick=0 nr=0 ps=0 rx=0 wr=162 flush=161 drop=1 free=161
p4 last: ep1=00000000 raw=00000000 st=00000000 dt=0 arm=200000 busy=1 rec=1
```

ע�� `kprintf` �� `plat_board_early` �׶β������ʵ�⣩��������� timer ��ʼ��
֮��

T0��19 �� target ������`go test` ȫ�̡�

### ��40 ���䣺P4 ����� shell ͣס�������� 1ca66de �� mret �ȼ��޸ģ�2026-12-06��

**����** ������������л��Զ���������һ�����루����һ�� Enter Ҳ�㣩֮��
shell �������У�û������ʾ�������ִ�У�`echo zzz > /zzz` �����̣��º�
�� flash �ļ�ϵͳҲû�� `zzz`�����ں�����Ҳͣ���� tick ���ڼ�����JTAG ʵ��
315 -> 1925 / 2 s����`cat /proc/uptime`��`help`��`piperace` ȫ���������

**���֡�** �� `561bfed`��P3��U-mode + flash �ļ�ϵͳ��Ϊ good��`main` Ϊ bad��
ÿ��ֻ����/��¼ `esp32p4-generic` ������ͬһ�� `echo hi`��

- `561bfed`��`de43387`��`32a5867`��`5fe8f2b` ͨ����
- `1ca66de`��`mret` ����ǰ����� `mcause[31]` �� CLIC �ȼ���ʧ�ܡ�

`1ca66de` �ĸ��ύ��`5fe8f2b`��ͨ�������Իع�ֻ����������һ������֢״��
`sleep 500` ֮����ʾ�����ٳ��֣�`sleep` �� shell ���ã��� SYS_SLEEP �� tick
���ѣ���`1ca66de^` û��������⡣

**���Թ����޷�����ʵ���������������**

- A���ں�֡�� live `mcause`���û�֡�����쳣ʽ���ء�����̨�ָ���`piperace 2 8`
  ͨ������ `sleep 500` ֮���ٻ��ѡ�
- B��ֻ�����������巵��ʱ�� live `mcause`��`rv32_enter_user` �ϳ���ڲ��㣩��
  `echo hi` ��Ȼʧ�ܣ�˵�� tick �����û�֡ʱ���ȼ����ǻ�ͣס shell��
- C��ֻ�� ecall �����û�֡ʱ�� `mcause[31]` �� 1������ 0����`echo`/`sleep`/
  `cat`/`help` ȫ��ͨ������ `piperace` ��ͣ�� `spawn p0` ֮��

**���õĴ������������ `1ca66de` �� `start.S` �Ķ�**
��`git checkout 1ca66de^ -- arch/rv32/start.S`����P4 ��ʵ�⣺

```
echo hi            -> hi + tos>
sleep 500          -> tos>����ʱ���ѣ�
echo after         -> after + tos>
cat /proc/uptime   -> 4.388
echo zzz > /zzz    -> tos>
cat /zzz           -> zzz
help               -> ���� 2 KiB �ı� + tos>
```

**���ۡ�** `1ca66de` ���޵� MIL=31 ��ռ����ص�δ�������Ĳ�����Ȼ������
������ tick ���غ����ͣ�� level 31��`piperace 2 8` ����֮ǰҲͣ�������
�����á������ shell �������С�ȥ����ռ���� ��39/��40 �� pipe/���������ж���
֤��ʱһ���ޡ�`piperace 1 1` / `piperace 2 8` �ڱ��λ��˺���ͣ��
`spawn p0` ֮�����Ǽ���δ������ǻ�������ģ���39/��40����


**˳���¼������ʧ�ܣ����Ǳ������룩**��	ostest smoke ��� selftest �� QEMU rv32/rv32smp �ϡ��ڱ��θĶ�ǰ�� 4868021���� 1ca66de����ͬ����� selftest: FAIL��emote_selftest() ���ط� 0�������λ��˲��ı��������� B-6/�� lower һ������



### ��40 ���䣺P4 ����̨���֣�2000 �εȴ�̫�̣��Ѹ� 8000��2026-12-06��

**����** `ls /` �ȶ������ż�������ֽڣ�`dev/` ��ʾ�� `de/`��`bin/` ��
`in/`����ÿ����� 0~1 �ֽڣ�λ�ò��̶���

**���˷�����** `/proc/console` ������ǰ�����һ�Σ�offered = `wr` ������ȥ
��ȡ�����Ѿ������������ֽڣ�received = ����ʵ���յ����ֽڡ�

**���������� `USJ_WAIT_SPINS=2000`����** 3 �� `ls /` �� 1 �� lost=1��
`drop`/`busy` �� +1��offered=109��received=108��`help` �� 1962 �ֽ���ͬ����
������պ�ȫ���ʹ˵���ǡ�����ż����һ���� USB ֡�������ǹ̶�����

**�޸ġ�** `USJ_WAIT_SPINS` 2000 -> 8000��Լ 8 �� 1 ms ȫ��֡����ʵ�� 10 ��
`ls /` + 5 �� `help`��offered �� received ȫ����ȣ�`drop` ȫ�� 0���ڼ� tick
�� 75 �� 73662������̨û����סʱ�ӡ�

**�����������** �˵���Ŀ���ʱÿ�ֽ����� 8 ms �� `usj_unwedge`/drop��
2 KB д�Ի�����������������������ڷ������� C3 �� TX ring +
`SERIAL_IN_EMPTY` �жϣ�IDF Ҳ������·����������������ȫ���� FIFO����������
�н�ȴ�����ʵ������ʧ������


### ��40 ���䣺P4 10 �����ȶ��� + tick Ƶ��ʵ�⣨2026-12-06��

**�ȶ��ԣ�`66ecc4e` ����**��2888 �֣�0 ʧ�ܣ�`drop` ��ֵ 0������ 144 ��
`dd` 32 KiB ��У�顢288 �� `help`��ÿ�� 1962 �ֽڣ����ˡ�ÿ�� `ls /`��
ÿ 25 �� `sleep 500`���Լ�ÿ 5 �ֵ� `cat /proc/uptime`��

**���� 1��tick Ƶ�ʳ������ˡ�** `P4_TIMER_HZ=200000000` ʱʵ�����
801 Hz��200e6 * 801/1000 = 160.2 MHz�������� `help` ʱ 508 Hz����Ϊ
`160000000` �󣺿��� 1001 Hz��`sleep 1000` ǽ�� 1.057 s��`/proc/uptime`
��ǽ��һ�¡�`plat_cpu_hz()` ͬ����Ϊ 160 MHz��mtime �� mcycle 1:1����
����Ժ� bootloader ���˺���ʱ�ӣ�����������Ҫ���Ÿġ�

**���� 2���������ʱ tick �Ի����** ���� 1001 Hz -> ���� `help` 585 Hz��
Լ 41% �� tick ���û�����æʱ�����ơ���� ��40 �� MIL=31 ��ռ��ͬһ��
���⣨`1ca66de` ����ͼ�ޣ��������̨�ع鱻���ˣ����� C3 ʽ TX ring ��ء�
���������Ĳ��ٳ�ʱ��ռ�� console д·�����ټ�������ռ����ʱӦ����
busy Ҳ�ص�Լ 1000 Hz��


### ��40 ���䣺P4 CPU 160 -> 320 MHz�����ַ�Ƶ��2026-12-06��

**�����ĳ�ʼ״̬**��`hp_clk_ctrl=0x1ffffffd`��CPU Դ = CPLL����
`root_clk_ctrl0=0x20`��CPU ��Ƶ 2����`root_clk_ctrl1=0`��MEM ��Ƶ 1����
`root_clk_ctrl2=0x10000`��APB ��Ƶ 2���� CPLL 320 MHz��CPU 160 MHz��

**320 MHz ����Ҫģ��У׼**��CPLL �������� 320 MHz��ֻҪ�� MEM ��Ƶ�� 2��
APB ��Ƶ���� 2��CPU ��Ƶ�� 1������ `root_clk_ctrl0` bit4
��`reg_soc_clk_div_update`��Ӧ�á��Ĵ���˳���������µ���MEM=160��
APB=80������ MEM<=200/APB<=100������̧ CPU��

**ʵ��**��`P4_TIMER_HZ=320000000`��reload 320000����
- ���� tick 1007 Hz��`sleep 1000` ǽ�� 1.058 s��
- 5 �� `ls /`��118/118��lost 0��drop 0��
- `help` 1962 �ֽ�������
- `USJ_WAIT_SPINS` ͬ�� 8000 -> 16000���ȴ��� CPU �������ƣ�320 MHz ��
  16000 ��Լ 8 ms ǽ�ӣ�
- ���� `help` ʱ tick ��Լ 591 Hz��MIL=31 �ļ������ƣ���Ƶ���޹أ���

**360/400 ����Ҫģ�ⲽ��**��CPLL Ҫ�� 320 �ĵ� 360/400����
`clk_ll_cpll_set_config` + `regi2c_ctrl_ll_cpll_calibration_start/done/stop`
��regi2c ģ��Ĵ���д�룩��ʧ�ܻ��������Ҫ������� USB����һ����������
�ȱ��� 320 MHz ����ɻ��˵İ汾��


### ��40 ���䣺P4 ����̨��Ϊ C3 ʽ TX ring + SERIAL_IN_EMPTY �жϣ�2026-12-06��

**�Ķ���**
- 1 KiB TX ring��`usj_putc` ֻ��ӣ����������ֽڲ������������������Ĳ��ٵ� FIFO��
- `usj_tx_drain` ÿ�δ� ring ȡ��� **63** �ֽ�д�� FIFO + һ�� `WR_DONE`��
  63 ������ 64��64 �ֽڰ��ᱻ��������δ��� USB ���䣬Ҫ�ȶ̰�/ZLP ���ͷţ�
  ʵ�� 2 KB `help` ��;ͣ 8 s��2026-12-06�����ĳɶ̰�����ʧ��
- `SERIAL_IN_EMPTY` �ж����������ſգ�INTMTX source 22 -> CLIC line 21��
  RX Ҳ��ͬһ�ж��ߣ�trap ·���� `tty_poll()`���� `plat_irq_service()`����
- `can_take` ���� ring ������ring ��ʱ��д��`write_all` yield���ж��ſգ�
- 1 �뿴�Ź�ֻ�� `g_usj_flush` ��ȫû�ƽ�ʱ���ύ����ֻ�� IN_EMPTY������ RX ���档

**ʵ�⡣**
- `help` ���� 1926 �Σ�0 ʧ�ܣ����� 0.09 s����ǰ 481 ���� 1 ��ֻ�յ� 42 �ֽ�
  ������������ 8 s ��ŵ�����
- 5 �� `ls /`��offered/received 118/118��drop 0��
- `echo`/`cat`/`sleep 1000`��1.054 s��/littlefs д��/`dd` 128 KiB У��ȫ����
- 10 ���� soak��3080 �� 0 ʧ�ܡ�drop 0��154 �� dd У�顢308 �� help ���ˣ�
- ���� `help` ʱ tick �� 591 Hz �ᵽԼ 877 Hz�����������Ĳ��ٳ�ʱ��ռ�� console����

**���ۡ�** ring ��ʱ�������ֽڣ��м��������� UART ������������Ϊһ�£�
`USJ_WAIT_SPINS` ����ʹ�ã��ɵ����ֽڵȴ�/FIFO æ���ֽ�·��ɾ����

**��δ����** soak �� `uptime` ֻ�ߵ�ǽ�ӵ�Լ 73%��419/573 s���������û�������
tick �Ա����ƣ��� ��40 �� MIL=31 ��ռ���⣻��һ���� `mcause[23:16]` ֱ��ͼ��λ��


### ��40 ���䣺tick ��ʧ���� MIL=31������ exec �ĳ����жϣ�2026-12-06��

�� `/proc/console` ���� tick ���ʱ�� `mcause[23:16]`�����ж������ĵ� MIL��
ֱ��ͼ������ `help` 8 s��

```
mpil0 = 7044    mpil31 = 0    mpilmid = 0
```

�û�����һֱ�� level 0������ **MIL=31 ����** 879 Hz ��ԭ�򡣶Աȣ�

- `echo x`��shell �ڽ����� exec����1002 Hz
- `help`��ÿ�� exec `/bin/tools`���� SPI flash ������882 Hz
- `tick_dt_max` = 13,575,421��Լ 42 ms��

�� exec �� flash ��·����һ��Լ 42 ms �Ĺ��жϣ�ԭ���� tick ���ӳٺ�
�� `now` ���¼�ʱ��ÿ��ͣ�ٶ����ö���ʱ�䡣

**�޸�**��`plat_timer_tick` �� `mtime` ʵ�ʾ������������ۼ� `tick_count`
������ 64��������ÿ��ֻ +1��sleep �� deadline��`wake_tick =
plat_ticks() + n`�������Բ������ǰ�ȫ�ġ�ʵ�⣺

- `help` 8 s ѭ����882 -> **1000 Hz**
- `sleep 1000`��**1.001 s**��ǽ�ӣ�
- `echo x`��1007 Hz������ 1008 Hz

`/proc/console` ����Ҳ��� `tick_dt` / `tick_dt_max`�������´ο���ʱ�����⡣

**��δ��**���� exec �� flash ���ٽ�����С������ֻ�ǰѶ���ʱ�䲹������
���ж��ڼ��������Ȼ�޷���ռ������Ӳ��/�ٽ������������ƣ���


### ��40 ���䣺P4 HIMEM ���֣������� 448 -> 576 KiB��2026-12-06��

**��̬��������**��dump ROM + ���Ĵ�������
- L2MEM �ײ� 128 KiB �� **L2 cache**��`CACHE_L2_CACHE_CACHESIZE_CONF`
  `0x3FF10278` �� `0x200`��one-hot bit9 = 128k�������� SRAM��
- ROM �� data/bss ������ `0x4FFBF000-0x4FFC0000`��ջ��
  `0x4FFBCFC0`��core0��/ `0x4FFBEFC0`��core1����
- `ROM_Boot_Cache_Init` �������� L2 ��� 128k�������ں˾�����������
  `0x4FF00000`��ROM ����ʱ�ǿ黹�� cache �洢����

**HIMEM ����**��
- �ں����ӵ� `0x4FF90000`��cache ֮�ϡ�ROM ֮�£���ROM ֱ�Ӽ��أ�
- `__app_base = 0x4FF00000`��`PLAT_APP_MAX = __kernel_base`��
- `plat_board_early` д 0 �� `0x3FF10278` �� L2���ײ� 128 KiB ��� SRAM��
- �û��� `[0x4FF00000, 0x4FF90000)` = **576 KiB ����**��
- �û�/�ں�ջ�ж��� `sp >= __app_base` ��Ϊ
  `__app_base <= sp < __kernel_base`��`start.S` �� trap entry / `.Lrestore`
  �� `from_user()`����

**ʵ��**��`/proc/mem` SRAM 752 KiB��kernel 166 KiB��tasks **576 KiB**��
`echo`/`sleep 500`(0.50 s)/`help`/`ls`/`mem`/`wheap`/`stk`/`deep 3`/`dd`
128 KiB У��/�ļ�ϵͳд��ȫ��ͨ����

**���������**��
- L2 �رպ� flash ��������`help` 0.06 -> 0.09 s�����ɽ��ܣ�
- ��һ���� **config ����** ѡ�� HIMEM / XIP��XIP ��Ҫ��ֲ P4 ��
  cache-MMU��ROM ���� `Cache_FLASH_MMU_Init/Set`�����ں��� RAM ��������
  flash ��дʱ����ҪΪ��ȡָ������ flash�������жϡ�


### ��40 ���䣺P4 SRAM �� L2 cache �Ĺ�ϵ��2026-12-06��

�� cache ֮�ϣ�`0x4FF20000`���� 384 KiB �� 4 ����ѭ����

- L2 ����128 KiB��`0x3FF10278=0x200`����**276 MB/s**
- L2 �أ�д 0����**276 MB/s**

˵�� P4 �� L2 **���� SRAM ·����**��HIMEM �� cache �� 128 KiB ����������
SRAM ����û�д��ۡ�

**PSRAM �����ܲ�**������û�� IDF bootloader��AP Hex PSRAM��MSPI3��
`0x48000000`��δ��ʼ����ֱ�Ӷ����ס MSPI��ʵ�⣩����Ҫ��ֲ
`esp_psram_impl_ap_hex.c` �� MPLL/MSPI3/DLL/ʱ�� tuning/MMU ��ʼ��
��ǧ�м�����������һ�

��ǰͣ�� **HIMEM**���ں����� `0x4FF90000`��������
`0x4FF00000-0x4FF90000` = 576 KiB ������L2 cache �رա�


### SMP ��� P4��core 1��ÿ hart tick��ִ�д����� `smp -s` �ļ���ͣ�٣�2026-12-07��

˫ HP �������������ȣ�`0a94c0a`�����µõ�����ʵ��

- `0x50110164` �� core1 global reset λ�� always-on ��**оƬ��λ������**��
  ��һ�� SMP ������Ѻ� 1 ָ��ɾ��񣬶��¾����ڱ� ROM ���أ�
  ���� `_start` �Ȱ������� reset����������ַ��`plat_start_cpu` �ٷš�
- ���� core1 ��Ҫ�Ĳ���IDF `start_other_core`����PMU stall code 0xFF��
  `HP_SYS_CLKRST_SOC_CLK_CTRL0` bit4��CPU ʱ�ӣ���`HP_RST_EN0` bit8��global reset����
  д `0x50110164`��ֻд������ַ�����������cpu_count һֱ�� 1����
- **CLIC ������ `mtimecmp` �Ǻ��ھֲ���**������ hart ��ͬһ����ַ
  ��`0x2080101c` / `0x20004000`�������Լ��ĸ�����hart1 д `+8` �Ƚ�����
  `+0x11000` CLIC ��ʱ�����Լ����õ���hart0 ���� 0 �Ҳ��� fire��
- `tick_count` ֻ�� hart0 �ۼӣ�ǽ�ӣ���hart1 �� tick ֻ��װ�Լ��ıȽ�����
  `process_tick`/`process_resched` ���� hart1 ��ִ�У�1 kHz ��ռ����
- exec ԭ����д�û����ڣ������˵� L1 I-cache �ֿ���`plat_cache_sync_user`
  ���� ROM �� `Cache_WriteBack_Addr`/`Cache_Invalidate_Addr`��map = ICACHE0|ICACHE1 / DCACHE��
  ʵ�� 6.9 us����**������ `Cache_*_All`**���ڶ��� hart ����ʱ���ǲ�����
  ��exec �Ῠ���������̨ͬʱʧ���
- ����̨��ֻ�� CPU0 ���� USB IN FIFO��hart1 ֻ�� TX ring + kick��

**`smp -s` ��ż��ͣ�ٲ��� SMP �����**��
˫���� 10 ���� `smp -s 2 120` ѭ�� 136 �֣�3 ��û�н���У���һ�ָֻ�����
�� baseline `3bcca83` ��**����**������ͬ����ѭ����**�� 1 ��**��ͣ��
worker 0 ֮������������ ��39/��40 �Ǹ� exec+wait/����δ���
halt ʱ�����˶������С�`tick_count` 2 s +2110��ʱ�����ߣ���shell ��
`ST_WAIT_CHILD`������������
���� `ls /bin` �ᶪ 1.37 s �� tick��`tick_dt_max=438106540`/320 MHz�������˾���
��ȫһ�����Ǽ��� flash ��·�������⡣

**����**������ε� halt ֤�ݲ��� ��39/��40 �ĸ��������exec+wait ��
������Ϊ�β��ٱ����ȣ���PSRAM/XIP ��δ����

### 2026-12-07��`piperace` / `smp -s` ͣס�Ķ�λ�����ں˻��ţ����ڴ���/U�����ͨ��

ͬһ������ baseline `3bcca83` ��**����**������Ҳ�ܸ��֣�`smp -s 2 100`
�� 1 �־�ͣ�������Բ��� SMP ����ġ��� OpenOCD halt ����ں˼�������

- `g_ps_seq`��ÿ�� syscall +2����ͣס�ڼ�**��������**��
- `tick_count` �� ~1 kHz �������ӣ�`g_ps_n` �� 3 ���� 1��`g_last_nr=2`��SYS_READ��
  ���� shell �ѻص���ʾ���ڵ����룬**�ں�û����**��
- `g_usj_wr` / `g_usj_flush` �����ֽ���ȫ������ USB IN �˵㣺TX ring �ա�
  `EP1_CONF` IN_DATA_FREE=1��`drop=0`��`recover=0`��
- �������� 1 ���ֽں󣬹���������һ����֣��µĶ̰��� USB
  ���䲹�꣩��

������ȡ��ʽ�ܹؼ���pyserial �� `read(512)`���̶���� + ��ʱ��ʱ������ͣ��
�ĳ� `in_waiting` + `read(n)`���������ֽ���������`smp -s 2 1` **10/10**��
`piperace 1 8` **3/3** ͨ����37 ms��216 KiB/s��������ʱ���Ƶѭ����3 ����
`smp -s 2 100`���Ի���ĳһ�ֺ��������д��ʱ��OUT �˵㲻�ٱ����񣩣�
����**�����ܸ��Ƶ���������**��

���Թ�����û�н����
- �� IDF ������ IN_EMPTY �в��� zero-length packet��`wr_done` ��дһ�Σ���
  ���� flush �󱣳� IN_EMPTY ʹ�ܣ�`g_usj_zlp` ȷʵ�����ӣ���ͣס��Ȼ������
- ÿ 64 ms �� tick ��һ�� USJ INT ���棻
- ���� 1 / 63 / 64 �ֽڸ���һ�顣

**���ۣ�** ֮ǰ�ѡ����ڲ������֡������ں�/���� hang ���ж���Ҫ������
P4 �� `piperace`/`smp -s` ���ں˲������ꣻ������ USB-Serial/JTAG �� IN/OUT
����������������������Ľ������оݲ�Ҫ�ÿ���̨�Լ���
�� `g_ps_seq`/`g_ps_n`/`g_last_nr`/���� hart �� tick������ `in_waiting` ������
������ѡ���� Linux ��������ͬ CDC �����������գ���� USJ �շ���ȫ�ĳ�
IDF ���ж� + 64 �ֽ� ring ģ�ͣ����� ISR ��� ZLP ʱ�򣩡�

### 2026-12-07���������� IDF ģ�͸�д USJ ֮��Ľ��������ͣ���ѻ���

�� `esp_driver_usb_serial_jtag.c` ��д�� P4 �Ŀ���̨����������������ֻ�� ring��
���� IN_EMPTY���ж���һ��ȡ��� 64 �ֽ�д fifo + `WR_DONE`��ring ��ʱ��
`WR_DONE` �� zero-length packet��OUT ������ͬһ�ж��������� RX ring��
`plat_console_getchar()` �� ring ȡ�����롢���������ԡ�`help`��1962 �ֽڣ���������

�� `smp -s 2 1`�������ӽ��̣�**��Ȼ�ڵ�һ�� worker ������м�ͣס**��״̬�;�����һģһ����
TX ring �ա�`EP1_CONF` IN_DATA_FREE=1�������ֽ��� commit��Ȼ������дҲ��ʱ��OUT Ҳ������
�� **PowerShell SerialPort**����ȫ��ͬ������������Ҳ����ͬһλ�ã�95 �ֽڣ���
����**����** pyserial �Ķ������⡣

��һ����С��Χ����������ͬһ�� `read(512)` ��������

```text
help              1962 B    ok
ls /bin            349 B    ok
cat /proc/mem      294 B    ok
smp -w 0 1          63 B    ok
smp -s 1 1         122 B    ok   �����ζ� ok��
smp -s 2 1          ͣ�� "worker 0: cpu 0"
```

������������������Ǵ���������**���������ӽ���**�����ȶ����֡�
ͣסʱ�ں������ߣ�1 s �� `g_ps_seq` +54��~27 �� syscall����`tick_count`
~1 kHz��shell �ص� SYS_READ��`out_lock`/`out_lock_cpu` ��Ϊ���У�`g_last_nr` ���ٱ仯��
�ֻ�䡣���ԼȲ��ǿ���̨����Ҳ���ǵ�������

**��������**��IDF ģ�Ͷ����ͣסû�и��ƣ����� `in_waiting` �����·��������׸��֣���
�������ṹ���򵥡�`help` �ȳ����Ҳ����������δ��������һ����Ҫ�ܿ���
USB ���ߵ��ֶΣ������ǻ� Linux ���������ж�ͣסʱ IN ��������û���뿪�豸��

### 2026-12-07����������ETW + JTAG ��λ����**OUT ͨ��IN ��ͨ**���س������豸���ظ����� IN ·��

�ù���ԱȨ�޿��� Windows �Դ��� ETW��`Microsoft-Windows-USB-USBXHCI`
level 5��`logman` + `tracerpt`����ͬʱ JTAG ���豸���������������У�
`help`���������� `smp -s 2 1`��ͣ�� worker 0���� ��һ�� CR �� �� `echo back\r`��

ETW��xHCI �ύ�� OUT ���䣩��

```text
07:56:15.524  bytes 5   -> help\r
07:56:18.558  bytes 11  -> smp -s 2 1\r
07:56:22.575  bytes 1   -> CR
07:56:24.618  bytes 10  -> echo back\r
```

�豸�ࣨJTAG����

```text
g_usj_rx (�յ��������ֽ�)   11 -> 12 (CR) -> 22 (echo)
g_usj_wr (�ں˲��������)   768 -> 926 (+158) -> 948 (+22)
```

����**CR ȷʵ�����豸**���ں˻������������Ұѹ����
worker �� + result + `tos> ` �ƽ��� TX��+158 �ֽڣ���������һ����Ҳû�յ���
TX ring �ա�`EP1_CONF` IN_DATA_FREE=1��INT_RAW ���� IN_TOKEN���������� poll IN����

**����**��ͣס���� **IN ����**���豸����������OUT���������豸��һֱ������
���Իس�**���� shell �ص���ʾ��**�����Ǹ���ʾ����Զ������������
��Ҳ������Ϊʲô���� `write()` �ᳬʱ�������Ѿ����豸���� host ���ڵ�
һ���� IN ��ص���ɡ�

�豸����û�п��������£��Ѿ��������ֽڽ��� IN �˵㣬�� EP1_CONF û��
�жϵ� reset λ������һ��ֻ�ܿ����ߣ�USBPcap������������ Linux ������
�ص㿴 IN ���� DATA0/DATA1 toggle �� host �Ƿ� ACK��ETW ԭʼ�ļ���
`%TEMP%\p4-usb.etl` / `p4-usb.xml`��

### 2026-12-07��USBPcap�������� URB ֤�ݡ����ڶ��� exec ֮�� IN �˵㡰������

װ�� **USBPcap 1.5.4.0**���ٷ�ǩ������ GitHub ����ȡ�ã�������
`pnputil /restart-device` �������������ù����������ϣ�����������������
P4 �� `\\.\USBPcap3`��bus 3, dev 1, VID 303A / PID 1001����

�������У�`help`���������� `smp -s 2 1`��ͣ�� worker 0���� CR �� `echo back\r`��
pcap ���ʱ���ߣ�ep 0x81 = IN��ep 0x01 = OUT����

```text
10.058  OUT  submit  'smp -s 2 1\r'      -> complete
10.095  IN   complete 45 B 'orker 0: cpu 0, ...'
10.095  IN   submit    <-- �Ӵ˲������
14.101  OUT  submit  '\r'                -> complete   (�س������豸)
16.148  OUT  submit  'echo back\r'       -> 18.148 complete, status=0xC0010000 (cancelled)
20.210  IN   complete 0 B, status=0xC0010000 (cancelled)
```

�豸��ͬһʱ��Σ�`g_usj_rx` 11��12��22���յ� CR �� echo����
`g_usj_wr` 768��926��948���ں˻��� + ������� + `tos> `����TX ring �ա�
`drop=0`��USJ �Ĵ������ڡ��������͡�ͣס��ʱ**������ͬ**��EP1_CONF=2��
INT_RAW=0x10b��ENA=4����ֻ�� 0x500D2024 ������������ˡ�

**���ۣ�** OUT һֱͨ��IN �˵��ڵڶ��� exec ֮��ʼ��ÿ�� IN token
�� NAK������ URB һֱ pending������������� fifo �Ա�����д����û���κ�
����λ�����Թ�����Ч��IDF �� ISR+ZLP ģ�͡�ÿ���ȴ� WR_DONE ���
��free��0��1�����ա�ÿ 64 ms �����桢���� 1/63/64������ baseline `3bcca83`
�ϸ��֣�������޹أ���

Ψһʣ�µ������ֶ���**��⵽��״̬������ö��**������/���� D+ pull-up�������������󽻸� Espressif��pcap ��
`%TEMP%\p4cap.pcap`��bus 3 dev 1���������ű� `%TEMP%\usbpcap_parse.py`��

### 2026-12-07�������������򿪴��ھ͸�λ���Ǵ��ġ����� DTR/RTS ���壬���� open

�� uptime ��������һ�£�ͬһ�� P4��ͬһ���̼�����

```text
A������ open������ DTR/RTS������ u1=26.4 s
   �ر��ٴ� -> u2=2.0 s            �� ��λ���ڹر�ʱ������
B���ر�ǰ�� RTS=False���� DTR=False���ɾ��رգ�
   u1=6.19 s���رա��� 3 s���ؿ� -> u2=10.87 s   �� û��λ
C������ DTR/RTS ��Ϊ�ߵ�ƽֱ�� close��PuTTY ����Ϊ��
   u3=2.54 s���رա��� 3 s���ؿ� -> u4=4.54 s     �� ��λ��
```

�����Ǿ���� ESP �Զ���λ��·��**DTR �͡�RTS ��** ��˲̬���� EN��
���ԣ�

- **���ӣ�open�����Ḵλ**���û��ľ����ǶԵģ�PuTTY Դ��Ҳֻ��
  `fDtrControl/fRtsControl = ENABLE`��û���κ����Ͷ�������
- **�رգ�close���Ḵλ**�������˳�ʱ�� DTR/RTS ���ͣ��γ��������壻
- ����֮ǰÿ���ű�����һ����������������Ϊ�ű��� open ����ʽд��
  `s.dtr=False; s.rts=False`����DTR ���½��� RTS ���ߣ������Ǹ�λ���塣
  Ҫ�ɾ��رվ��� `rts=False` �� `dtr=False`����ɴ಻�������� close ʱ�ĸ�λ����

**�ԡ������ܷ�ָ�����Ӱ��**��PuTTY �Ͽ�ʱ�Ḵλ������������������
�������� shell���Ự��ʧ����������λ���ؿ��������� RTS �� DTR��������ָ�
IN �˵�ļ�������Ϊû�и�λҲû�� USB ����ö�١�֮ǰ�ĵ���д��
��Opening or closing COM9 resets the chip�� Ӧ������closing with DTR/RTS asserted resets����
