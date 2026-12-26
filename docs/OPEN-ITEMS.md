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

  **2026-12-16 修复（`5c17467`）**：该决定已改。Pico 2 `rpi-pico2-smp` 的
  UART0 全量 accept 中 `D prot heap/stack/null/dev` 四项同时丢首行（shell
  提示符与延迟 fault 报告在双核争 `out_lock`，try-lock 整行丢弃），已不再是
  8e-5 级别。新增 `kprintf_wait()`：沿用 `out_lock_take()` 的规则，另一核
  持锁时等待、只有同核重入才丢弃；ARM/RV32 用户 fault 报告与 stack overflow
  通知改用它，标题/寄存器字也合成单次整行输出；panic 与致命内核 trap 仍保持
  try-lock。Pico 2 四镜像 UART0 accept 与两个 SMP 镜像的
  heartbeat/dd_stress/reboot_soak 全过，卡片
  `docs/acceptance/2026-12-16-pico2-0.9-gate-5c17467.md`。

**2026-12-16 后续功能（`7f8df0c`）**：新增内核 binfmt 解释器分发：
`#!` 脚本按首行解释器（可选单个参数）启动，`RIR8` magic 登记为 `/bin/rvm`；
`/proc/execfmt` 增加 `binfmt` 段，嵌套最多 4 层，sh 不再有 RIR 特判。
同步 tinyos-script main `b7cc843` 的 RIR8 工具链（含 `rvm image [args...]`）。
QEMU rv32-rir `rvm-cover`、C3 `accept.py` 43/43 和直接执行带参验证通过；
详见 `docs/acceptance/2026-12-16-rir8-binfmt-7f8df0c.md`。T0 全绿（pinned
测试 PASS）；QEMU arm 还验证了 Thumb-2 `rcc` 原生 argv 参数；Thumb-1
（RP2040 板）运行未复测。

**2026-12-16 后续同步（`e4aae4b`）**：再同步 `tinyos-script` main
`7b782c1` 的 csc/rcc 优化（csc 符号表 128、while 循环整数上界外提；rcc
板级指令/标签上限、标签/函数表压缩、RV32 立即数/div/mod/调用/返回精简、
只保存用到的 callee-saved 寄存器）。T0/T1/T2 全过，QEMU rv32/arm
`rvm-cover` 与 Thumb-2 原生 argv、C3 UART0 43/43 及直接 RIR/`#!` 带参复验
通过。卡：`docs/acceptance/2026-12-16-rir8-sync-e4aae4b.md`。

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

**2026-12-18 再次同步：** `03f4880` 把板端 RIR8/板级窗口更新同步进 TinyOS `user/{csc,rvm,rcc}` 后没有同步回兄弟仓库，导致本地 `TestPinnedToolchainSources` 长期报 6 个文件漂移。已把 TinyOS 侧较新的 `rir8.h` 与 `csc.c` / `rvm.c` / `rcc.c` / 三个 `.inc` 模板同步回 `tinyos-script/src/`（提交 `2893575`），并在那里跑通 `python tools/test.py`（`ALL TESTS PASS`）；TinyOS `go test ./... -count=1` 现已全绿。

**2026-12-21 第三次漂移（未解决，仅登记）：** 在 `2849683`/`ed5280e` 上 `go test ./... -count=1` 报
`pinned_test.go:44: user/rvm/rvm.c differs from tinyos-script/src/rvm.c`。两棵树里这两个文件都没有
未提交改动（`git status --short` / `git diff` 干净），所以是上游某次只改了一侧的 `rvm.c`（多半是板端
RIR8/窗口那类改动），与本轮 toscc 后端工作无关——已在本轮 T0 报告里显式写成"除这条既有失败外全绿"，
没有为了变绿去删或放宽测试。修法同上：把较新的一侧同步到另一侧，两边各提交一次。T1/T2 不受影响
（该测试只在 `../tinyos-script` 同时检出时生效）。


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

## 38. ESP32-P4: exec 之后机器定时器中断停止（2026-12-05，P5 期间发现）

把 littlefs 从内嵌 ramdisk 移到 SPI flash（`fs_backing = flash`，
`lfs_offset = 512k`）后，内核从 377 KiB 缩到 82 KiB，用户区从 48 KiB 涨到
约 300 KiB，外部程序能加载并运行（`hello`、`cat /proc/uptime`、`help`
都有输出）。但**任何一个 exec 出来的子进程刚开始运行，机器定时器中断就停**：
第一个来自 U 模式的 tick（`mcause = 0x88000007`）处理完、发生任务切换之后，
CLIC line 7 不再送入下一次 tick；`tick_count` 不再增长，`sleep`/`wait`
永远醒不来，shell 停在 `wait`。

已排除：PMP（换成全地址空间 RWX 仍复现）、缓存同步（`Cache_WriteBack_Invalidate_All`
是加载后取指正确所必需，去掉就 `illegal instruction`）、CLIC 优先级
（1 和 0xFF 一样）、`mstatus.MPIE`、tick 内重新写 `mtimecmp`/CLIC line、
通过 ROM `esprv_intc_int_set_threshold` 归零（该调用签名未确认，勿用）。
同样代码在 QEMU rv32/rv32smp、C3、RP2350 上 T2 全过，问题只在 P4 的 CLIC。

当前状态：`board.conf` 仍是 `fs_backing = embedded`（shell 可用，内置命令
正常；外部程序因 48 KiB 用户区报 window 不足）。flash 块设备代码已按
`TOS_HAS_FLASH` 写好留在 `board/esp32p4-generic/platform.c`，改 board.conf
即启用，但必须先解决这一条。

下一步建议：把 tick 从 MTIP/CLIC line 7 换成 SYSTIMER（UNIT0 比较器）经
INTMTX 路由到普通 CLIC line，或找到 P4 CLIC 在 U 模式陷阱返回后复位
in-service 状态的寄存器/顺序；也可对比 ESP-IDF `esp_timer` 在 P4 上的
CLIC 配置。验收要在 Pico 2 之前的 P4 上跑 `sleep 2000`、`cat /proc/uptime`、
`help` 之后 `uptime` 仍增长。


**已修复（2026-12-05）**：用内置 USB-JTAG（`openocd -f board/esp32p4-builtin.cfg`）
halt 后看到 shell 的 `ecall` 是 **ECALL from M-mode**——用户任务根本没在 U 模式。
P4 CLIC 的 `mret` 从 **`mcause.MPP`（bit 29:28）**取返回特权级，不看
`mstatus.MPP`；从 idle（M 模式）唤醒的任务因此一直带着 M 位。修复：`.Lrestore`
在 `mret` 前把 frame 的 `mstatus.MPP` 拷进 `mcause.MPP` 并置 `MPIE`（普通
RISC-V 忽略 mcause，C3/qemu 不受影响）。另外 exec 后必须刷 cache，且
ROM cache 调用之后要重装 `mtimecmp` 和 `mie.MTIE`，否则 tick 停在 exec 那一刻
（JTAG 邮箱：tick_count 冻结、mtimecmp 已过期、CLIC ip=0）。

验收：`sleep 2000` 后 `cat /proc/uptime` 返回 2.414，`help`、`ls /bin` 正常，
提示符返回；T0/T2 3/3。P5 的 `fs_backing = flash` 已启用。

## 39. ESP32-P4: 管道 / piperace 挂起（2026-12-05）

`A | B` 和 `piperace` 在 P4 上挂起：shell 不回提示符，JTAG 看到 `tick_count`
冻结、核心在 M 模式内核里空转（约 0x4ff4d014）。单进程 exec（`cat`、`help`、
`ls`、`sleep`）正常。下一步：抓第二个子进程 exec/pipe 前后的
`tick_count`、`mstatus`、`ra` 和两个窗口的分配情况；怀疑第二次 exec 的
cache 同步或 pipe 读端阻塞路径。

进展（2026-12-05，JTAG）：trap entry 和 `.Lrestore` 改为按**被中断的 sp**
判断特权级（sp >= `__app_base` 视为用户任务），从 idle 唤醒不再把任务带回
M 模式；`piperace 2 8` 现在能打印 `spawn p0`、`spawn p1` 和
`piperace: 2 pair(s), 8 KiB each`。仍卡在管道数据/等待：JTAG 看到 M 模式
`mepc=0`、`ra=0` 的 instruction access fault（跳到 0），随后 panic。
`echo hi | cat` 同样。下一步抓 `ra=0` 的调用栈，重点看 pipe 写满阻塞/唤醒、
`process_exit` 唤醒读端和任务退出帧；状态同步在
`board/esp32p4-generic/P3-NOTES.md`。

补充（同日，JTAG 邮箱）：`piperace 1 1` 和 `echo hi | cat` 都会拉起两端
（`spawn p0: w=3 r=4`、`piperace: 1 pair(s), 1 KiB each`），随后在管道
数据/等待阶段 fault。邮箱抓到：`pid=1`（shell 阻塞时的 idle/调度上下文）、
`mepc=0`、`ra=0`、`mstatus=0x1880`（M 模式）、frame 在**内核栈顶**
（0x4ff67d60，frame->sp=0x4ff67df0）、`a0=0xffffffff`、`a1=0x4ffbbd4c`
（用户栈）。即内核上下文执行了一次 `ra=0` 的返回，跳到 0。

尝试过在地址 0 下 OpenOCD 硬件断点，但 `bp 0 4 hw` 在 resume/shutdown 时
报 "could not remove breakpoint #0"，不可用。下一步建议：在内核里把
`ra==0` 的返回点记录到固定邮箱（例如在 `sched_switch`/`sched_idle` 的
边界比较 ra），或者逐段注释 pipe 的阻塞/唤醒路径做二分；重点仍是
内核栈顶 frame 的 ra 被写 0 的来源。

## 40. ESP32-P4: 管道数据路径（2026-12-05，进行中）

§39 的崩溃和挂起各有一个根因，都已修：

1. **返回特权级的窗口**。P4 的 CLIC 在 `mstatus.MIE=0` 时照样投递中断
   （JTAG 抓到 `mstatus=0x1880` 的 idle 循环仍被 tick 打断）。`.Lrestore`
   原来先写 `mcause.MPP=U`、再恢复 25 个寄存器、最后 `mret`：落在这个窗口里
   的 tick 退出时会把 `mcause.MPP` 改回 M，外层 `mret` 就把用户任务送回 M
   模式。现在特权判定和两个 CSR 的写入都挪到寄存器恢复之后、`mret` 之前
   （窗口 2 条指令），并且 `from_user()`、trap entry、`trap_handler` 的
   ecall 分派统一按**被中断的 sp**判断（`sp >= __app_base` 即用户任务），
   漏过去的任务下一拍就会被拉回 U 模式。
2. **tick 被 ROM 关掉**。ROM 的 SPI-flash 读（每次读文件都走它）和 cache
   例程会清 `mie` 并把 CLINT 比较器推走；只有 exec 的 `plat_cache_sync_user()`
   重新使能过。于是第一次读目录之后 `mie=0`、`mip=0`（JTAG 实测），tick 再也
   不来：`sleep` 立即返回、shell 收不到输入的唤醒，表现成"挂起"。
   现在 `plat_block_read/write/erase` 结束后都调 `p4_timer_reready()`
   （重设比较器 + `mie.MTIE`，boot 阶段 `tick_reload==0` 时跳过）。

结果（P4，COM9）：

- `ls /bin`、`cat /proc/uptime`、`sleep 1500` + uptime（2.020）正常；
- `ls /bin | wc` → `5 46 330`；`cat /proc/uptime | wc` → `1 1 6`，提示符返回。

仍剩一个：`piperace` 打印完 `1 pair(s), 1 KiB each` 后卡在 `wait()`。
JTAG 环里写端第一次 `write()` 返回 `-1`（EPIPE，管道 `readers==0`）：
`piperace` 先 `dup2(fds[1],1)` + `exec(写端)`，再 `dup2(fds[0],0)` +
`exec(读端)`，两句话之间现在真的会被 tick 抢占，写端先跑起来时读端还不存在。
本轮不再改测试程序，下一步二选一：把两个 exec 之间的窗口做成不可抢占
（spawn 后不立即重调度），或让 `piperace` 用 fork+在子进程里 dup2 的写法。

补充（同日，事件环 + JTAG）：

- `piperace 1 1` 的**管道本身是好的**。环里完整记录：写端 exit=1 KiB、
  读端 exit=1 KiB、两次 `REAP` 都交回父进程 2、管道引用归零后被释放。
  但父进程在打印 `spawn p0` 之前就卡住了，从没走到 `wait()`。
- 卡住的地方是**控制台写**：`console_write_some()` 在 sink 满时返回短计数，
  由用户态 `write_all()` yield 重试；它的"等 250 tick 就丢弃"用的是
  `plat_ticks()`，所以调度 tick 一停它就永远不放弃，输出永久挂起。
  而 sink 只在 tick 的 deferred pump 里排空，两者互相等。
- tick 为什么会停：ROM 的 SPI-flash 读结束时会把 CLIC 定时器行留成
  `ip=1` 挂起（`0x1fc00100` → `0x1fc00101`），而 `mie` 一直读 0——CLIC
  是按行 `ie` 门控的，`mie` 不是我们以为的那个开关。`mtimecmp` 重设不足
  以清掉这个挂起态；直接重写整行（清 ip）在 exec 加载器里会把加载打断
  （两次都死在 shell 入口 0x4ff6c000）。
- 所以下一步不是改 `piperace`，而是把 ROM 调用后的 CLIC 行应答做对：
  先把比较器推到未来再清 ip（或按 CLIC 的 ack 语义处理），并以
  "tick 在 `ls`/`exec` 之后仍然 1 kHz" 作为验收条件（本次实测 boot 后
  1008 tick/s，读一次目录后就不再增长）。

结论（同日）：管道本身**没有问题**，真正吞掉输出的是 USJ 的发送 FIFO。

- `piperace 1 1` 端到端通过（P4 实测）：`spawn p0` → 传输 1 KiB → 校验 1 KiB →
  `piperace: 4 ms 250 KiB/s` → `piperace: ok`。
- 之前"少几行输出/像挂起"的原因：`console_write_some()` 认为整块写完
  （`n == len`），但 `usj_putc()` 在 64 字节 IN FIFO 满时自旋 2M 次后**照写**，
  字节被硬件丢掉。板级没有覆盖 `plat_console_can_take()`，通用实现只看
  secondary sink（P4 没有），于是永远返回"能收"。已在 P4 覆盖成
  `need <= plat_console_tx_room()`：写会返回短计数，`write_all()` yield 后
  重试，`console_write_some()` 的 250 tick 兜底保持不变。

仍未解决：`piperace 2 8` / `4 32`（4+ 个子进程）会在中途让 **tick 停摆**
（`tick_count` 冻在 ~660，1.5 s 内 +1），控制台随之停在半行。JTAG 证据：
ROM 的 flash 读把 CLIC 定时器行留成 `ip=1`（`0x1fc00100` → `0x1fc00101`），
而 `mie` 恒为 0——CLIC 按行 `ie` 门控，`mie` 不是开关。重设 `mtimecmp`
不够；在可抢占上下文里重写整行会把 exec 加载器打断（两次死在 shell 入口
`0x4ff6c000`）。下一步：在 tick 处理里（源已应答、比较器已推后）清掉行的
`ip`，或者按 CLIC 的应答语义做，验收条件是"多进程跑动时 tick 仍 1 kHz"。

补充（同日，CLIC 级别账本）：

- 中断实测仍以 `mcause=0xb8000007` 到达（line 7、MPP=M、MPIE），说明定时器
  中断本身是送得到的；`tick_count` 却在几十次之后不再增长。
- 找到一处确实的缺陷：`mcause[23:16]` 是 CLIC 的 MPIL，`mret` 会弹到它。
  `.Lrestore` 恢复的是**另一个任务**的 frame，里面存的是那次 trap 的 MPIL，
  等于弹了一个本 trap 没压入的级别；级别一旦停在高位，定时器（级别 1）就
  再也抢占不了。现在 `.Lrestore` 只保留**当前 trap** 的 MPIL（硬件压入的
  那个），C3/qemu 上该字段恒为 0，等价于无变化。
- 效果：`piperace 1 1` 稳定通过；`piperace 2 8` 仍不稳定（多次里通过过一次），
  `4 32` 仍会停在半行。tick 停摆的根因还没收口，下一步建议：把中断进入时
  的 CLIC 状态（行字、MIL）在 tick 处理里完整记录一次，确认是"级别没弹"
  还是"行被 ROM 改成别的触发方式"，再决定是重写行还是换 tick 源。

再补充（同日，tick 派发速率）：

- 关掉了"重写 CLIC 行清 ip"的试验（在 tick 里做也没让速率恢复，且未验证，
  已回退），同时确认 foreign 中断计数为 0——**没有**被误分类。
- 关键测量：`piperace 1 1` 之后的同一会话里 `sleep 2000` → `cat /proc/uptime`
  = **2.404**，说明 mtime 的走时是准的（200 MHz 假设成立）。但同一状态下
  `tick_count` 在 2 秒内只涨 **251**（≈125 Hz），即比较器每 1 ms 到期、中断
  却只送到 1/8。
- 结论：问题不在时间基准，而在 **CLIC 的中断派发**——电平被应答后不会按
  比较器周期重新触发，只有别的边界事件把它带出来，于是有效 tick 掉到
  1/8。`piperace 1 1` 这类事件驱动、长度短的场景不受影响；`2 8` 需要
  持续的 tick（控制台 stall 截止、调度量子），于是停在半行。
- 下一步建议：**换 tick 源**，不要再和这个 CLIC 的电平语义纠缠——用
  ESP32-P4 的 SYSTIMER（或把之前"不计数"的 TIMG0 重新配起来，多半是
  时钟门控/预分频没配对）。这是 Espressif 自己的做法，MTIP 走 CLIC 在这颗
  芯片上显然不是给操作系统节拍用的。验收条件：任意负载下 `tick_count`
  都是 1 kHz（JTAG 读两次即可）。

### 参考移植查到的 P4 定时器事实（Zephyr / ESP-IDF）

- **SYSTIMER 基址 `0x500E2000`**，时钟是 **XTAL 40 MHz 经固定 2.5 分频 = 16 MHz**
  （`esp_hw_support/port/esp32p4/systimer.c`：`systimer_ticks_to_us()` 就是 `/16`），
  52 位、2 个 unit、3 个 alarm。1 ms = 16000 计数。
- 寄存器偏移与 C3/C5/C6 一致：`CONF 0x00`、`UNIT0_OP 0x04`
  （bit30 = 更新、bit29 = 有效）、`UNIT0_LOAD_HI/LO 0x0C/0x10`、
  `UNIT0_LOAD 0x5C`、`TARGET0_HI/LO 0x1C/0x20`、`TARGET0_CONF 0x34`
  （bit30 = 周期模式、bit31 = 选 unit）、`COMP0_LOAD 0x50`、
  `UNIT0_VALUE_HI/LO 0x40/0x44`、`INT_ENA 0x64`、`INT_RAW 0x68`、
  `INT_CLR 0x6C`、`INT_ST 0x70`。
- 中断源号：**`ETS_SYSTIMER_TARGET0_INTR_SOURCE` = 53**（`soc/esp32p4/include/soc/interrupts.h`）。
- 中断矩阵 **`0x500D6000`**，CORE0 的 `SYSTIMER_TARGET0_INT_MAP` = **基址 + 0xD4**，
  位 [5:0] = CPU 中断号（即 CLIC 线）。P4 的 CLIC 是 **48 线、8 级优先级**
  （esp-hal 元数据 `interrupts = 48`）。
- TIMG0 仍是 `0x500C2000`（源 46），但 T0 实测不计数，维持原结论。

### 本轮硬件实测

- SYSTIMER 计数器**确实在跑 16 MHz**：JTAG 连读两次低 32 位，
  1 秒从 `0x2819914f` 到 `0x29145d4c`（≈15.4 M 计数）。
- 矩阵写入生效：`0x500D60D4` 回读 `0x14`（= line 20）。
- 但闹钟**没有触发**：`INT_ENA=1` 时 `INT_ST` 一直为 0；按
  "target=now+16000、周期模式、COMP0_LOAD" 写的初版初始化让
  `tick self-check: 0 tick(s)` 并让 shell 启动失败（已回退，未提交）。
- 卡点：`UNIT0_OP`/`UNIT0_VALUE` 是自清零/自同步寄存器，
  **核被 halt 时经 JTAG 读不到**，所以 target/COMP_LOAD 的时序只能在内核里
  自测（写完后自己轮询 `INT_ST` 并打印），再据此调整写入顺序或字段。

结论：换 tick 源的方向是对的（16 MHz 稳定时钟已验证），剩下的是
SYSTIMER 的 target 装载时序，需要一个内核内的自检回合，不宜再用 JTAG poke。

### 更正：tick 速率本身是好的，慢的是整颗 CPU 的时钟

按 Zephyr 的做法核对了一遍（`riscv,machine-timer` 就是"写 mtimecmp + `mie.MTIE`"，
和我们一样；差别只在 CLIC 的级别处理），然后加了一个**中断进入计数**
`g_tick_in`（trap handler 里、`plat_timer_tick()` 之前自增）和 `tick_count` 对比：

| 状态 | g_tick_in | tick_count | 2 秒增量 |
|---|---|---|---|
| `piperace 1 1` 之后（正常） | 与 tick_count 完全相等 | 0x3c46 → 0x441b | **2005 ≈ 1 kHz** |
| `piperace 2 8` 卡住时 | 与 tick_count 完全相等 | 0x19d → 0x298 | 251 ≈ 125 Hz |

两点结论：

1. **没有丢中断、没有被误分类**——进入次数和计数完全一致，所以之前的
   "1/8 派发"不是 CLIC 的锅。
2. 卡住时 tick 真的是 125 Hz，而 SYSTIMER（XTAL 40 MHz / 2.5 = 16 MHz，
   与 CPU PLL 无关）在同一状态下 1 秒走了 **15.4 M**。反过来推：tick 周期
   是 200000 个 mtime 计数，125 Hz 对应 mtime 只有约 **25 MHz**——也就是
   **CPU 时钟被降到 ~1/8，mtime 跟着变慢**。这同时解释了：
   - `usj_putc()` 的 2,000,000 次自旋在 25 MHz 下变成每字节 ~80 ms，
     控制台于是停在一行中间；
   - `piperace 2 8` 这种长任务整体慢 8 倍，看起来像挂起。

所以下一步不是换 tick 源，而是**查清谁把 CPU/PMU 时钟降到 ~25 MHz 后没恢复**
（大概率是 ROM 的 SPI-flash 访问切到 XTAL 后没有把 PLL/分频写回去）。验收条件：
重跑 `piperace 2 8`，`g_tick_in` 的 2 秒增量仍是 ~2000，且 `sleep 2000` 的墙钟
时间约 2 秒。SYSTIMER 那条路先搁置（寄存器时序已验证到"计数器 16 MHz 正确"）。

### 再更正：CPU 没降频，是中断被"迟到"了几秒

用两个内核计数器量了每个 tick 之间的 `mcycle` 和 `mtime` 增量：

| 状态 | mcycle/tick | mtime/tick | tick 速率 |
|---|---|---|---|
| `piperace 1 1` 之后 | 0x30de0 = **200,160** | 同值 | 1005 Hz |
| `piperace 2 8` 卡住时 | 0x267b905a = **645,000,282**（≈3.2 s @200 MHz），随后 0x32b9a8eb（≈4.2 s） | **与 mcycle 完全相同** | 251 次/2 s |

结论：

1. **`mtime` 与 `mcycle` 始终 1:1**，所以上一轮"mtime 掉到 25 MHz"也是误判——
   时钟域没问题，CPU 也没有降频。
2. 真正发生的是 tick **间隔从 1 ms 一路拉长到 3~4 秒**，也就是比较器 1 ms 就到期，
   中断却几秒后才被取。之前的 125 Hz 只是"平均"，实际是越来越稀疏。
3. 所以剩下的问题确实在 **CLIC 的中断投递/级别账本**（`mcause[23:16]` 的
   MPIL / `mintstatus`），不在定时器、时钟或管道。上一轮的 MPIL 修正方向对，
   但还差一步。

下一步（很具体）：在 tick 入口和 `mret` 之前各记录一次 `mcause[23:16]`（MPIL）
和 `mie`，看级别是在哪一段被顶住；`mintstatus`(0x346) 这颗芯片不支持读取
（试过会非法指令），所以只能靠 `mcause` 的镜像字段。验收仍是
"`piperace 2 8` 期间 tick 间隔稳定在 200k 周期"。

### MPIL 记录：级别没被顶住，问题在"pending 不重新触发"

在每个 tick 入口记录 `mcause`、`mie`、`mstatus`（16 条环，`piperace 2 8` 卡住后读）：

```
tick_count=406  n=406
slot  mcause    mpil mie      mstatus
 0   b8000007  00   00000000 00001880
 ...
 4   88000007  00   00000000 00000080     <- 这次打断的是用户态
 ...
```

- `mcause[23:16]`（MPIL）**每次都是 0**，不是之前那次 0x1f，也没有停在电平 1。
  所以"级别账本被顶住"也被排除。
- `mie` 恒为 0，tick 仍然到达——再次确认 CLIC 是按行的 `ie` 门控，`mie` 不是开关。
- `mstatus` 正常（0x1880 = 内核态被中断，0x0080 = 用户态被中断）。

结合上一轮（每 tick 的 mcycle/mtime 增量到 3~4 秒、两者 1:1）：
比较器 1 ms 就到期，`mcause` 里既没有高 MPIL、也没有丢计数，中断却要几秒才被取。
剩下的解释只能是 **CLIC 对 MTIP 这条电平线的 pending 状态不按比较器周期重新触发**
（应答后不会立刻再次 pending，直到别的边界事件把它"带出来"）。

下一步建议（两条，按推荐顺序）：

1. **换掉 MTIP 这个源**：用 SYSTIMER target0（源号 53，走中断矩阵→CLIC 线）。
   它的计数器已实测 16 MHz 正确，只剩 target 装载时序要调——这样就完全绕开
   MTIP 在 CLIC 上的行为。
2. **或者按"截止时间"补偿**：在 trap 入口检查 `mtime >= mtimecmp`，过期就
   补跑 tick。这能让 `tick_count` 和时间保持一致、`piperace 2 8` 不再卡，
   但抢占延迟问题仍在——属于缓解，不是修复。

### SYSTIMER 尝试：计数器正常，但 target 装载不生效

按"内核自检打印"的方式做了一版（`plat_timer_init` 里读计数器、写 target、
再等 ~1 ms 读 `INT_RAW`），初始化打印：

```
p4 systimer: period=16000 v0=360305 v1=376319 op=20000000/20000000 raw=0/0
p4 systimer: intmap=00000014 clic20=1fc00100
```

- `UNIT0_OP` 回读 `0x20000000`（VALID），`v0 -> v1` 增加 16014 ≈ 1 ms × 16 MHz：
  **计数器和更新握手都是好的**。
- target = v0+16000，而 v1 已经越过它，`INT_RAW` 仍是 0。
- JTAG 读 `SYSTIMER_REAL_TARGET0_LO/HI`（0x74/0x78）**恒为 0**，说明
  `COMP0_LOAD`（0x50）那次写入并没有把 target 装进比较器。
- 依次往 0x50/0x54/0x58/0x5C/0x60/0x48/0x64 写 1 都没有让 REAL_TARGET 变化，
  所以 P4 的装载触发不在这些偏移上（或需要不同的序列，例如先写
  `UNIT0_LOAD` 启动计数器，再装 target）。
- `intmap=0x14`、`clic20=0x1fc00100` 都按预期写进去了。

所以 SYSTIMER 这条路的价值是确认的（计数 16 MHz 正确、路由写入生效），
差的只是 **P4 上 target 装载的确切寄存器/时序**。下一步在 `systimer_struct.h`
（P4 版）里对一下 `comp_load` / `unit_load` 的实际偏移再改一次即可；
在此之前板子保持 MTIP 版本（`piperace 1 1` 正常）。

### SYSTIMER 有进展：少的是 CONF bit24

翻 P4 的 `esp_hal_systimer/esp32p4/include/hal/systimer_ll.h` 找到了关键：

```c
systimer_ll_enable_counter: conf |= 1 << (30 - id)   /* bit30: 启动 UNIT0 */
systimer_ll_enable_alarm:   conf |= 1 << (24 - id)   /* bit24: 使能 COMP0 闹钟 */
```

之前 `CONF` 是 `0x46000000`（bit30/29/26 已有），**bit24 一直是 0**，所以比较器
根本没被使能——这正是 `REAL_TARGET` 恒为 0、`INT_RAW` 不置位的原因。补上后：

```
p4 systimer: period=16000 v0=360464 v1=384477 op=20000000/20000000 raw=1/1
p4 systimer: conf=47000000 intmap=00000014 clic20=1fc00100
tick self-check: 5 tick(s) after boot          <- tick 真的来了
```

- `raw=1/1`：闹钟按 1 ms 周期反复触发；
- `tick self-check: 5`：中断经中断矩阵 → CLIC line 20 投递成功；
- 另外验证了周期模式（`TARGET0_CONF` bit30）在这颗芯片上**只响一次**
  （`REAL_TARGET` 不再推进），改用"target 模式 + handler 里显式重装"才连续。

剩余卡点：tick 一起来之后 shell 加载失败（`instruction access fault at
0x4ff6c000`，即 `__app_base` 入口）。把 `p4_timer_reready()` 里的计数器读去掉
（避免在 exec 加载器里做 100k 次 UPDATE 握手）之后不再崩，但 tick 也不再来
（`tick self-check: 0`）。所以下一步是让 **exec 加载期间不被打断**（例如加载器
里临时把 tick 的 CLIC 行关掉，加载完再开），这是和之前 CLINT 版本同一个
"加载器 vs tick"的老问题。

板子已回退到 MTIP 版本并复验（`piperace 1 1` ok、`ls /bin | wc` 5 46 330）。

### SYSTIMER 第二轮：闹钟好了，投递还不稳

- **`CONF` bit24（COMP0 闹钟使能）是关键**：补上后 `INT_RAW` 按 1 ms 反复置位
  （自检打印 `raw=1/1`），说明比较器和 target 装载都正常。
- 周期模式（`TARGET0_CONF` bit30）在这颗芯片上**只响一次**（`REAL_TARGET`
  不再推进）；改成 "target 模式 + handler 里用新读数重装" 后闹钟连续。
- **周期模式那版**曾经真的投递过：`tick self-check: 5 tick(s)`，说明
  中断矩阵（源 53）→ CLIC line 20 这条路由是能通的。
- **target 模式那版**却一次都没进（`tick self-check: 0`），并且板子最后停在
  `mcause=0x08000001`（指令访问错误）——加载/运行状态被破坏了。两者的差别
  只有 handler 里多了一次 `systimer_value()`（最多 10 万次 UPDATE 轮询）。
- 教训：**JTAG 在核被 halt 时读写 CLIC 块不可靠**（往 0x2080101C 写
  `0x01C00100` 再读回是 0，而内核在启动时读到的是 `1fc00100`），所以
  "line 20 不可写" 这个结论不成立，必须像 systimer 自检那样在内核里回读。

下一步（按顺序）：

1. 在内核里回读并打印：attach 之后的 `CLIC_WORD(TICK_LINE)`、第一次 tick
   之后的同一个字、`INT_RAW`——确认 line 20 到底有没有被写进去、`ip` 有没有
   起来。
2. handler 里不要做 UPDATE 轮询（那 10 万次循环直接放在中断上下文里太重）；
   重装 target 用 `tick_next += tick_reload` 的软件递推，只在初始化/异常时
   才读一次计数器。
3. exec 加载器期间临时把 tick 行 `ie` 清掉、加载完再打开（这是 CLINT 和
   SYSTIMER 两版共同的老问题）。

### 独立定时器测试：通过（10 次 / 10 ms = 1 kHz）

按"先单独测定时器、不要直接接到 tick"的思路做了一个完全隔离的探针：
系统 tick 继续用 MTIP，另外把 SYSTIMER COMP0 装在 +1 ms 处、路由到 CLIC line 20，
trap 里加一个只在**计数 + 应答 + 软件递推重装**后就返回的测试钩子（不进调度器）。
忙等 ~10 ms 后打印：

```
p4 ttest: n=10 raw=0 v0=404538 v1=565490 op=20000000 line=20 clic=1fc00100
```

- `v1-v0 = 160952` ≈ 10.06 ms（16 MHz）→ **正好 10 次中断，1 kHz**；
- `raw=0`、`clic=1fc00100`：每次都被应答，CLIC 行由内核读回正常
  （顺带确认之前"line 20 不可写"是 halt 时 JTAG 的假象）；
- 同时 `tick self-check: 19`，MTIP 系统 tick 不受影响。

结论：**SYSTIMER 计数器 / target 装载 / 中断矩阵源 53 / CLIC line 20 / 应答，
整条链路在隔离环境下完全正常**。`CONF` 需要 bit30（计数器）和 bit24（COMP0 闹钟）。

### 接到 tick 上：只响一次

把同样的逻辑接进 `plat_timer_tick()`（软件递推重装、ISR 不读计数器）后：
`tick self-check: 1`，随后 `tick_count` 冻在 1。查寄存器：

```
T0_LO = REAL_TARGET0 = 391199 (= v0 + 2×period，说明 handler 确实重装过)
INT_RAW = 0, INT_ENA = 1, CONF = 0x47000000
```

即 handler 的重装生效了，但之后比较器再也不报警——而**同样的序列在隔离探针里
能连续响 10 次**。差别只剩 tick 路径多出的 `process_tick(f)` / `process_resched(f)`。
下一步二分这两步（先只调 `process_tick`，再加 `process_resched`），
或者把探针的重装逻辑原样搬到 `plat_timer_tick` 的第一条语句前，逐步加回。

板子已回退到 MTIP 版本并复验（`piperace 1 1` ok、`ls /bin | wc` 5 46 330）。

### 更正：周期模式是好的，"只响一次"是我自己搅的

按提醒把周期模式单独测了一遍（ISR 里**只计数 + 应答，绝不重装**）：

```
p4 ttest: period-mode n=15 raw=0 v0=399957 v1=641281 real=655966 clic=1fc00100
```

- `v1-v0 = 241324` ≈ **15.08 ms** → **15 次中断 / 15 ms = 1 kHz**；
- `real=655966`，而初始 target 是 `v0+16000 = 415957`，加 15 个 δt 应为
  `415957 + 15×16000 = 655957` —— **REAL_TARGET 确实按 δt 在推进**；
- 这说明 `TARGET0_CONF` 的 bit30 就是周期模式、`TARGET0_PERIOD`（[25:0]）
  写 16000 生效、`COMP0_LOAD` 生效、矩阵源 53 → CLIC line 20 生效。

所以之前那条"卡上周期模式只响一次、必须软件重装"是**错的**：那次是在
handler 里又写了 target + `COMP0_LOAD`，和硬件自己的推进打架。正确做法就是
周期模式 + handler 只 `INT_CLR`。

### 仍然存在：接到 tick 后第一个用户程序取指失败

周期模式接进 `plat_timer_tick()` 后，启动停在：

```
mepc = mtval = 0x4ff68000   (__app_base)
ra = process_init
mcause = 0x08000001         (instruction access fault)
```

即 `process_start_shell()` 里 `apply_protection()` + `plat_enter_user()`
之后一取指就错——和定时器本身无关（隔离探针能跑 15 次）。下一步应该在这个
窗口里打印 `pmpcfg0/pmpaddr0..3` 和 `__app_base` 处的两个字（这次加了打印
但被控制台吞掉了，需要再用 `kprintf` 之外的办法，比如先写内存再用 JTAG 回读）。

### M 模式跳入探针：取指是允许的，问题在权限层

按建议做了"从 M 模式直接跳进 `__app_base`"的判决实验，并把它做成安全版本：
把入口第一个字临时换成 `jr ra`（`0x00008067`），设 `ra` 为返回标签后 `jr entry`。
只执行一条指令、不碰栈、不改寄存器，取指被拒时由 trap 钩子记录并回到返回标签。

健康构建（MTIP）下的结果：

```
[p4] probe jmp=1 mc=0 mepc=0 mtval=0
```

`jmp=1` = 入口那条指令**执行成功、没有 trap**。按二分法：

- **不是地址/属性问题**（窗口可执行、地址存在、L2MEM 归属也对）；
- **是权限层**：PMP 或 SoC 级 APM/PMA 在 U 模式下拒绝取指，而 M 模式不检查。

补充确认的地址归属：0x4ff68000 - 0x4ff00000 = 0x68000 ≈ 416 KiB，落在 HP L2MEM
（768 KiB，cache-able 侧起点 0x4FF0_0000）之内，是片上 SRAM，不是 PSRAM。

### 在会失败的 systimer 配置里，探针自己的输出都没出来

把同一探针放进 systimer 版本后：`tick self-check: 0`、`starting /bin/sh ...`
之后没有任何 `[p4] probe` 行——要么这条 `kprintf` 又被控制台吞了，要么在
`process_start_shell()` 之前就停住了。所以下一步的结果不能走 `kprintf`：
把探针结果写进 `g_probe[]` 内存数组，用 JTAG 回读（和数据通路读入口一样，
不受控制台影响）。

下一步清单（按顺序）：
1. systimer 配置下，用 JTAG 回读 `g_probe[]`：`jmp`、`mcause/mepc/mtval`、
   `pmpcfg0..3`、`pmpaddr0..3<<2` —— 判断是 PMP 区间不对还是 APM 拒绝。
2. 便宜的对照：把用户窗口换到 L2MEM 内另一个 64 KiB 对齐地址（或 non-cache
   别名）看行为是否变化——变了就是窗口/属性，与权限区间无关。
3. 若确认是 PMP：核对 `plat_board_task_protect()` 给出的区间是否覆盖
   `[__app_base, wx)`，注意 RV32 的 `pmpaddr` 存的是 `addr[..:2]`、以及
   L 位置位后不可再改。
4. 这条线索把"定时器不行"降级为"调度器一起来就切用户程序，tick 只是把取指
   问题暴露出来"——定时器本身已在隔离测试里跑了 15 次/15 ms。

### 对照实验的方法修正 + 快照结果

**先承认一条方法错误**：上一轮的 M 模式跳入探针跑在**健康构建**里，而健康构建下
U 模式取指本来就是通的，所以那个 `jmp=1` 不排除任何东西。判决必须在失败配置里做。

**离线先排除"基址移动"**（不用上板）：

```
MTIP   : __app_base=0x4ff68000  __kernel_end=0x4ff67f80
SYSTIMER: __app_base=0x4ff68000  __kernel_end=0x4ff67fa0
```

两个构建 `__app_base` 相同（内核只长 0x20 字节，没跨 0x4000 对齐边界），
所以"换 tick 源 → 基址移动 → PMP 覆盖丢了"不成立。
`plat_board_task_protect()` 的实现也核了：`pmpaddr0=lo>>2`、`pmpaddr1=hi>>2`、
`pmpcfg0 = 0x0F00`（entry0=OFF 作 TOR 下界，entry1=TOR|RWX），移位和 A 字段都对。

**内存快照（CPU 侧读、JTAG 只读内存）**，在出问题的 systimer 构建里：

```
stage=4  value=0x5fca0  raw=0  ena=1  conf=0x47000000
clic20=0x1fc00100  intmap=0x14  handler_ran=1  tick_count=29
mcause=0x08000001  mepc=0x4ff6c000   (= __app_base + 0x4000, 镜像入口)
```

结论修正：**systimer tick 在这个构建里是工作的**（handler 进过、29 个 tick、
CLIC 行 CPU 读回正常），`tick self-check: 0` 只是那次窗口里没赶上/被吞。
真正的失败仍是 `0x4ff6c000` 取指。

**PMP 消融**：把整个配置换成一条覆盖 4 GiB 的 NAPOT RWX（L=0）后，**仍然失败**
（而且更早停住，连 `tick self-check` 都没打出来）。所以初步看**不是 PMP 单独
能解释**的，需要把消融重做一次并配合同一套内存快照（不能再用 kprintf 当信道），
同时确认消融本身没引入新问题。

下一步（一次启动、全走内存快照）：
1. `stage` 计数覆盖 `process_start_shell()` 全程（进函数 / 加载完 / apply_protection /
   进用户前）；
2. 快照里放 `pmpcfg0..3`、`pmpaddr0..3<<2`、实现条数与粒度探测结果、
   `[__app_base, +16)`、`[0x4ff6c000, +16)`；
3. 先原始 PMP、再 4 GiB NAPOT 消融，两趟对比 `stage` 与 `mcause/mepc/mtval`；
4. 长期修法：PMP 区间从链接符号（`_app_start/_app_end` 一类 `PROVIDE`）推导，
   不要再把范围写死在 `plat_board_task_protect()` 里。

### 重大更正：镜像根本没加载，取指错误是"结果"不是"原因"

用"一次启动出全部证据"的探针（证据全在 `g_ev[]`，JTAG 只读内存）在失败构建里跑了两趟：

**原始 PMP**

```
stage=4  entry=4ff6c000  sp=4ffbbef0
mepc=4ff6c000 mcause=08000001 mtval=4ff6c000
cfg0=20800f00  pa0=4ff6c000  pa1=4ffbc000    <- [4ff6c000,4ffbc000) TOR|RWX
cfg1=00001d00  pa5=4ff4cb7c  pa4=0           <- 另一条 [0,4ff4cb7c) RWX
mem = 004c4502 27a12f89 1101a001 cc22ce06
```

**4 GiB NAPOT RWX 消融（PMP 全开）**

```
cfg0=2080001f  pa0=fffffffc                 <- 覆盖整个 4 GiB，U 模式可用
mepc=4ff6c000 mcause=08000001 mtval=4ff6c000   <- 照样失败
mem = 004c4502 27a12f89 1101a001 cc22ce06       <- 一模一样
```

两个结论：

1. **不是 PMP**：PMP 全开仍然在同一地址失败。
2. **入口处的内容不是指令**：opcode 分别是 `0x02 / 0x09 / 0x01 / 0x06`，
   都不是合法 RISC-V 指令。也就是说**加载器没有把镜像写到 0x4ff6c000**，
   `instruction access fault` 只是"跳进未加载内存"的结果，不是权限层问题。

所以整条线索要改写成：**systimer 构建里 exec/加载器没写镜像**。MTIP 构建里同一个
地址是能跑的（`piperace 1 1` 就在这个地址上跑），所以差异一定在加载路径与 tick
的交互——最可能是 ROM flash 读期间来了 tick（P4 的 flash 访问要求 cache/多核
静默），读回来的镜像数据被破坏或干脆没写。

下一步（仍然是内存快照信道，不用 kprintf）：
1. 在 loader 里记：目标地址、请求字节数、实际写的字节数、写完后立刻回读的
   第一个字（`g_ld[0..7]`）；
2. 同时记 ROM flash 读的返回码和 tick 计数，看是不是"读期间 tick 进来"；
3. 加载期间把 tick 的 CLIC 行 `ie` 清零、加载完再开，作为对照跑一次。

长期修法（不变）：PMP 区间从 `_app_start/_app_end` 链接符号推导；且
"加载器不可被 tick 打断"应该在端口层显式表达，而不是靠运气。

### 判决：(a) 对照证明"tick 参与"，且罪魁是 exec 路径上的 CLIC 重写

按三档对照做的，同时补了探针字段（mtval / mstatus / launch traps / `pmp1>entry` /
gran / impl / last trap）。证据仍然全走内存数组。

**先撤回一条错误结论**：上一轮说"入口内容是非法指令（opcode 0x02/0x09/0x01/0x06）"
是错的——`0x004c4502` 低两位是 `10`、`27a12f89` 低两位是 `01`…… 这些是**合法的
RVC 压缩指令**。镜像一直都在，不是"没加载"。

**(a) 完全不 arm（`P4_TICK_ARM=0`）**

```
Halt cause (8) - ECALL from U-mode
stage=4  trap count=0x128(296)  tick_count=0
entry=4ff6c000  mem0..3 = 004c4502 27a12f89 1101a001 cc22ce06
```

→ shell 在 U 模式跑起来了、发出 296 次系统调用。**所以失败必须涉及 tick。**

**(b) 但从 exec 路径重写 CLIC 也会破坏加载器**

上一轮的 (a) 里 `p4_timer_reready()` 还在（它会调 `p4_tick_attach()`，写 CLIC 行和
`mclicbase`），结果同一处仍然炸。把 `p4_timer_reready()` 变成空函数后（仍未 arm）
→ shell 立刻正常。也就是说：

> `plat_cache_sync_user()` → `p4_timer_reready()` → `p4_tick_attach()`
> （写 `CLIC_WORD(20)` + `csrw 0x3a0`）**在加载器里执行会把第一个用户程序打坏**。

这和两轮前"在 block_read 里重写 CLIC 行导致 shell 入口取指失败"是同一类问题，
现在有了干净的 A/B：同样未 arm，只是这一个函数空/不空，行为从"296 次系统调用"
变成"入口取指失败"。

**(c) `mcause` bit27 与 OpenOCD 的标签**

OpenOCD 会把 `mcause=0x08000001` 打印成 "PMP Instruction access fault"，但
那只是它对 cause 1 的通用名称，不是"确认 PMP 拒绝"的证据；PMP 快照里
`pmpaddr0<<2=4ff6c000`、`pmpaddr1<<2=4ffbc000`、`pmp1>entry=1`，覆盖是对的。

**(b) 档实现（launch 期间关线 IE）** 已写：`plat_tick_mute(1)` 在
`plat_enter_user()` 前调用，第一次从 U 模式进来的 trap 里 `plat_tick_unmute()`。
但那一版 `tick self-check` 仍是 0、也没有 shell 提示——**systimer 在 init 阶段
根本还没开始投递**（之前看到的 29 个 tick 是更晚才来的），所以 mute 还没被真正
检验到。下一步是先解决"init 之后要几百毫秒才来第一个 tick"，mute 才有意义。

`main.c` 的 self-check 已改为"等累计值变化"而不是"读窗口内是否为 0"（避免再因为
窗口错过而误报，上一轮就浪费了一轮）。

### 口径更正 + 比较器写入日志：不是"重装把周期推远"

**先交代两个数字的来源。** `251 ticks / 2 s` 里的"2 秒"是主机侧
`openocd -c resume -c "sleep 2000" -c halt` 的真实墙钟；`g_cyc_per_tick`
是**最后一次 tick 的单点间隔**。两者来自不同阶段，我把它们并排写是错的。
能同时解释两者的模型是"延迟被永久吸收"，不是 CLIC 挂起——这一点按提醒更正。

**比较器写入日志（单写者版本，429 次写 / 426 次 tick）**：

```
ahead = cmp - now = 199,961 … 199,968      ← 每次都是正好 1 个周期
```

所以**比较器从来没有被推远**，`now + period` 也不足以解释 3~4 秒的间隔：
那些间隔只能是"中断迟到"，而迟到期间 `mtime == mcycle`（CPU 在跑代码），
即一段**屏蔽中断的窗口**。

**ROM 调用配对（236 次 `plat_block_read`）**：

```
每次 dt ≈ 26,460 counts ≈ 1.3 ms
mstatus 入口 = 0x00000080，出口 = 0x00000080   (MPIE=1, MIE=0)
tick 在调用期间 419 -> 419（没有 tick 落进去）
```

也就是 flash 读路径**全程 MIE=0**。若内核的 syscall/IO 路径普遍如此，长任务里
tick 就会被整段挡住——与"只在长任务坏、越忙越稀"完全吻合。

**单写者修复试过、但回退了。** 实现是 `tick_next` 唯一 owner +
`tick_next += period` + 有界 catch-up，`p4_timer_reready()` 只重新使能源、不写
比较器。结果：tick 仍稳定 1 kHz（1501 ticks / 1.5 s），但 `piperace 1 1` 和
`ls /bin | wc` **完全没有输出**（提示符还在、命令回显在，就是没有结果行）——
功能回归，所以回退，保留 HEAD。

**下一步（按优先级）**：

1. 采 `mstatus.MIE` 的**最长 0 窗口**及其开窗调用点（syscall 入口/出口、
   ROM 入口/出口、tick 入口各记一次 + 一个"当前最长窗口"聚合项）——直接指认
   是谁把中断关掉的。
2. 顺带把 console 的 250-tick 兜底改成"tick 或 mtime 超时取先到"，让故障形态
   从"输出停半行"变成"丢一点输出"，不再放大成更难读的症状。
3. 回读 `0x3a0`（mclicbase）与 `CLIC_WORD()` 用的基址是否同一套；`init` 与
   `attach` 两处都写 `0x20800000`，若 CSR 回读不同，那 exec 路径重写 CLIC 的
   悬案就有了机制。

### 归因结果：长延迟跟着 SYS_WRITE，主因是 2,000,000 次自旋

给"迟到"加了归因（迟到量、最后一条 syscall、最后一次 ROM 读耗时、当时的 mstatus、
`0x3a0` 回读），跑 `piperace 2 8`：

```
late=20083 ms  nr=0  (SYS_EXIT)   mst=0x80
late= 3672 ms  nr=0
late=   40 ms  nr=1  (SYS_WRITE)
late=  6.8 ms  nr=13 (SYS_YIELD)
late= 3199 ms  nr=1
late= 4199 ms  nr=1     <- 连续两个 tick 各迟 4 秒
```

**所有秒级延迟都紧跟在 `SYS_WRITE` 之后。** `usj_putc()` 在 FIFO 满时自旋
2,000,000 次，而 syscall 里 `MIE=0`，一次自旋约 50 ms/字节——一行 30 字节就是
1.5 秒的屏蔽窗口。这就是"延迟被永久吸收"里的那个延迟。

顺带确认两条：

- `0x3a0` 回读 `0x20800f00`，与 `CLIC_BASE = 0x20800000` 同页（低 12 位是 WARL），
  所以 `mclicbase` 与 `CLIC_WORD()` 用的是同一基址，**exec 路径重写 CLIC 的悬案
  不能用"两套基址"解释**。
- `.Lrestore` 里发现并修掉一个真问题：返回用户态时整份 `mstatus` 从 frame 恢复，
  若该 frame 是在 M 模式 trap 里保存的（`MPIE=0`），任务会以 `MIE=0` 跑用户态，
  此后再也不会有 tick。现在返回 U 前强制 `MPIE=1`。实测最长迟到从
  **20,083 ms 降到 3,672 ms**（再叠加短自旋后降到 360 ms）。

**尚未收口**：`piperace 2 8` 仍然停在 `  s`（3 个字符），即使把自旋压到 2000 次、
并且让超时"照写"（`return` 会让端点等一个永远不来的包）也没变。它和 tick 无关，
是控制台写/加载路径上的另一条线。

**已提交**：`arch/rv32/start.S` 的 `MPIE=1`（只此一处；T0 PASS、T2 3/3 PASS、
P4 `piperace 1 1` ok、`ls /bin | wc` 5 46 330）。其余实验代码已撤。

### "停在 `  s`" 定位：USJ 发送端点卡死（不是管道/调度）

卡住时抓到的现场：

```
线程: slot0 = shell WAIT_CHILD(2)；slot1 = pid 2 RUNNING
PC   = 0x4ff6c45a  (= app_base+0x45a) → 反汇编是 a7=1(SYS_WRITE) ecall 后面的 ret
USJ  = 0x500D2004 (EP1_CONF) = 0x00000000   → IN_DATA_FREE = 0
       0x500D2010 (INT_ENA)  = 0x00000004   → 一个 USJ 中断被重新打开
```

即：piperace 的父进程在**反复重试 `write(1, …)`**，因为
`plat_console_can_take()` 依据 `IN_DATA_FREE=0` 永远回答"没空间"，
`console_write_some()` 返回 0 → `write_all()` 一直 yield 重试；输出就停在
`"  s"` 这 3 个字节。

三条相关事实：

1. `usj_putc()` 的旧实现在自旋 2,000,000 次后**仍然写入**；向满 FIFO 写入正是
   把端点搞成"永远不 free"的最可能原因（本文件早先也记录过 ROM 留下的
   packet 中断没应答会风暴）。
2. `INT_ENA` 在 init 里被清零，卡住时却是 `0x04` → **有东西（ROM 或端点自身）
   把它重新打开了**，而我们的 `plat_irq_service()` 只清 latch、不清 enable。
3. 这条线与 tick 无关：`MPIE=1` + 短自旋把 tick 的最长迟到从 20 s 压到 360 ms，
   但 `"  s"` 的停点完全不变。

下一步（一次启动可判定）：

1. 在 `plat_irq_service()` 里把 `USJ_INT_ENA` 再写 0（我们全程轮询，不需要它的
   中断），同时**永不在 `IN_DATA_FREE=0` 时写 EP1**（丢弃该字节）；
2. 若仍卡，就在 `usj_putc` 检测 `IN_DATA_FREE` 连续 N 次为 0 时重新初始化 USJ
   端点（写 `EP1_CONF` 的复位位 / 重跑 `plat_console_init()` 的掩码+清 latch），
   这属于 bring-up 期的兜底；
3. 验收：`piperace 2 8` 跑完并打印 `piperace: ok`，且 `EP1_CONF` 在卡点回读
   仍为 `IN_DATA_FREE=1`。

### 免费判决实验：加载器无罪，差的是"哪个地址被当成代码"

两个构建各读 `__app_base` 起的 64 字节：

```
MTIP     app_base=4ff68000  004c4502 27a12f89 1101a001 cc22ce06 c84aca26 …
SYSTIMER app_base=4ff68000  004c4502 27a12f89 1101a001 cc22ce06 c84aca26 …   完全一致
```

- 两个构建 `__app_base` 相同、入口内容**逐字节相同** → **加载器无罪**，
  之前"镜像没加载"的推断彻底作废。
- MTIP 版用户代码跑在 `__app_base + 0x4000`（trap 里 `mepc` 都是 `0x4ff6c6xx`），
  systimer 版却是在 `mepc = __app_base`（数据区）取指失败。
- 所以两版的差别是：**某个"代码地址"等值于 `__app_base`**，而不是镜像内容或
  加载过程。

下一步方向随之改变：去查"谁把 `__app_base` 当作入口/返回地址发出去的"
（`PLAT_APP_BASE` 被当真地址用的地方），而不是继续查加载器。

### 记录两处方法/数据更正

1. **PMP 消融字节**：RISC-V PMP 的 A 字段是 `00=OFF / 01=TOR / 10=NA4 /
   11=NAPOT`，所以覆盖全空间的正确字节是 **0x1F**（NAPOT|RWX），而 0x17 是
   NA4（只覆盖 4 字节）。上一轮用的 0x1F 是对的；"PMP 清白"仍由静态解码
   （`pmpaddr0<<2=4ff6c000`、`pmpaddr1<<2=4ffbc000`、下界含入口）支撑。
2. **`mie` 的写应当清掉**：这颗核上 `mie` 读恒 0、写不进去，真正的门控是
   CLIC 行里的 `ie`。对"读回恒 0"的 CSR 做 `csrs` 等于拿假旧值回写，既无效
   又在换 tick 源时变成噪音。MTIP 构建里 `plat_timer_init()` 和
   `p4_timer_reready()` 里的 `csrs mie, 1<<7` 都应删除（只保留 CLIC 行 `ie`）。

### 已提交（53bcc8c）

- 返回 U 时**显式构造** `mstatus`（MPP=U、MPIE=1、其余清零），不再整份恢复
  frame 里的值；frame 那份当垃圾。
- 违规计数改成 4 字段：`count / first_pc / first_frame_mstatus / path_id`，
  只记第一次，用来指认"新增的返回路径忘了构造 mstatus"。
- **修掉我自己在 7a6b750 引入的构建回归**：`kstack_check()` 无条件打印
  `r->mstatus/mcause/mepc`，而 arm/x86 的 `struct regs` 没有这些成员，
  `tos build -target arm` 与 `-target x86` 从那时起就是失败的——当时"T2 arm
  PASS"的结论不可靠。现在这些字段只在 `__riscv` 下出现。
- T0 PASS；T2 rv32/rv32smp/arm 3/3 PASS（修复后重跑）；全平台构建通过
  （arm、x86、rv32、rv32smp、rv32nc、rp2350、rp2350rv、esp32c3、esp32p4）。

### 现场钉死：exec 路径两个构建完全相同，差的是 `__app_base` 的绝对地址

按"四个 u32"的做法，在 exec 路径记录 `window base / window size / 载入器返回的
entry / 写进 frame 的 PC`：

```
MTIP     : base=4ff68000  win=0x4000  entry=4ff68000  pc=4ff68000   正常
SYSTIMER : base=4ff6c000  win=0x4000  entry=4ff6c000  pc=4ff6c000   取指失败
```

- **exec 路径没有退化**：`entry == base` 就是这板的布局（16 KiB 窗口、镜像从
  窗口基址开始），两版逐项相同；
- 唯一的差别是 `__app_base` 的**绝对值**：内核长大 0x4000，`__app_base` 从
  `4ff68000` 移到 `4ff6c000`；
- 所以"某个代码地址等值于 `__app_base`"不是 bug，而"**首窗口基址在哪**"才是
  变量。配合此前的两条：PMP 已用 `0x1F`（NAPOT|RWX）消融过且仍然失败，
  原始配置下 `pmpaddr0<<2 = base`、`pmpaddr1<<2 = 4ffbc000`、下界含入口。

结论：**取指失败与窗口基址的绝对地址相关**，而不是与入口计算、镜像内容或 PMP
区间相关。下一批可疑对象是"该 16 KiB 块作为首窗口时的 I-cache/PMA 属性"，
以及"内核跨过 0x4ff6_0000 边界"这件事本身（0x4ff68000 换成 0x4ff6c000 后
才坏）。下一步建议把首窗口人为挪到 `0x4ff70000`（64 KiB 对齐、仍在 L2MEM 内）
再跑一次：地址变了行为也变 → 就是地址/属性层。

### 三条待办（本轮未做，按你给的优先级）

1. **全 target build-only 闸**：这次是编译失败，build matrix 比 test matrix
   更早、更便宜地抓住它；确认覆盖 arm、x86、rv32、rv32smp、rv32nc、rp2350、
   rp2350rv、esp32c3、esp32p4。
2. **平台无关访问器** `regs_pc()/regs_sp()/regs_irq()`，各 arch 各自实现，
   诊断代码不直接摸字段——把"新字段某平台没实现"变成编译期错误。
3. **`g_mst_viol` 的非空性反例**：临时把某条返回路径改回"整份恢复 frame"，
   确认计数变非零；并核实判定用的是 **frame 原值、发生在构造之前**
   （`first_frame_mstatus` 存的就是原值，但顺序要读一遍确认）。
4. pipe 阻塞分支"进入/退出计数" + 合成关中断用例，同一轮插桩。

### 用户程序是 PIE；挪动 `__app_base` 的实验结果

**先否掉"镜像钉死"这个解释**：`user/user.ld` 明确写着"Position independent:
link near 0, the kernel relocates to APP_BASE"，`. = 0`，重定位由内核在
`ifmt->load()` 里按 `bias = load_base - 0` 完成。所以镜像不钉在 0x4ff68000，
"绝对跳转落回 base 之下"这条解释不成立。

**挪动 `__app_base` 的实验**（把链接脚本临时改成 64 KiB 对齐 →
`__app_base = 0x4ff70000`，MTIP 构建）：

```
tick self-check: 6 tick(s) after boot
starting /bin/sh ...
TinyOS shell (pid 1). Type 'help' for commands.
tos>
```

- shell **能起来**（说明 0x4ff70000 本身不是"不可取指"）；
- 但随后 `piperace 1 1` **没有任何输出**（同一份命令在 0x4ff68000 上是
  `piperace: ok`）。

所以：**用户态能否启动依赖 `__app_base` 的具体地址**，而且这种依赖不是
"某个地址一律坏"这么简单——它随地址与内核体积一起变。这正面印证了
"扳机变量 ≠ 根因变量"：现在能跑是**布局巧合**，不是不变量。

### 因此的收尾建议（按成本）

1. **把 app 窗口钉死**（`kernel.ld` 里给一个固定的 `__app_base` + ASSERT
   `__kernel_end <= that`），让内核体积不再影响用户态。但上面的实验说明
   "随便钉一个更高地址"也不安全（0x4ff70000 上 piperace 就坏），所以钉之前
   要先查清"哪些地址能用"——这正是那条地雷，不能靠试。
2. **启动时做一次 U 模式取指探针**：进 U 模式前用最小 frame 指向窗口基址，
   失败则由 trap 钩子记录并恢复，然后明确报
   `app base 落在不可执行区/与链接地址不符`，并在代码里写明
   "当前可用状态依赖内核体积小于某个值"。这是"不修"时最低成本的止损。
3. **四条闸**（与本条线无关，仍然有效）：
   - 全 target build-only（这次是编译失败，build matrix 更早更便宜）；
   - `regs_pc()/regs_sp()/regs_irq()` 平台无关访问器，诊断不再摸字段；
   - `g_mst_viol` 的非空性反例 + 判定顺序核实（读 frame 原值、构造之前）；
   - pipe 阻塞"进入/退出"计数 + 合成关中断用例。

### 通用教训（写在这里，防止再犯）

"换 X 就坏"时，先问**换 X 还顺带改变了什么量**（体积、对齐、布局、初始化
顺序）。这两天前段的结论几乎都押在"tick 源"这个变量上，而它只是让内核长了
16 KiB、把 `__app_base` 顶过了一条界——真正的根因是"app 基址不是不变量"。

### 打进"地址假说"的最后一颗钉子：0x4ff6c000 是可执行的

按"scan alignment, judge with prompt + help"的思路，先做了最便宜的对照：**纯 MTIP
构建、完全不碰 systimer**，只把 `__app_base` 临时挪到 16 KiB 对齐
（`ALIGN(__kernel_end,0x4000) + 0x4000` → `0x4ff6c000`）：

```
__app_base = 0x4ff6c000
Halt cause (8) - ECALL from U-mode
mepc = 0x4ff6c698          ← base + 0x698，shell 正在跑并做 write
```

- **取指成功、shell 起来了**（在 `base+0x698` 处进入 syscall 包装），
  所以 `0x4ff6c000` 不是"不可执行区"，**对齐塌界假说被证伪**；
- 它的症状是"没有输出"，也就是已经定位的 **USJ 端点卡死**那一簇。

因此两簇正式分开，且第一簇不再是"地址"问题：

| 簇 | 判据 | 现状 |
|---|---|---|
| 取指/启动 | 提示符 / U 模式 syscall | `0x4ff68000`、`0x4ff6c000`、`0x4ff70000` **都能跑起来** |
| 输出 | 有 U 模式 syscall 但主机收不到字节 | **USJ IN 端点 `IN_DATA_FREE=0` 后不再恢复** |

第二簇的最佳解释（与所有观测一致）：**设备在主机还没打开/没在读的时候写**，
FIFO 填满 → `usj_putc` 自旋 2,000,000 次后仍写入 → 端点进入 `IN_DATA_FREE=0` 的
死状态 → 此后所有输出消失。这解释了为什么"能不能看到输出"会随布局/时序漂移
（不同构建的启动时序不同），也解释了 `piperace 2 8` 恰好停在 3 个字符。

**收尾动作（不再依赖我猜）**：
1. `usj_putc`：`IN_DATA_FREE=0` 时**绝不写**（丢字节），并连续 N 次满就重新
   初始化端点（清 `INT_ENA`/latch、重写 `EP1_CONF`）；这是唯一能把端点从
   死状态救回来的动作，也是"主机暂时不读"时唯一正确的行为。
2. 加一条常驻计数：`usj_full`（自旋超时次数）与 `usj_reset`（重新初始化次数），
   JTAG 随时读——判据不再靠控制台。
3. 判据用"提示符 + help 回显"，**不用 piperace / pipe**。

> 修正记录：此前"地址决定用户态能否工作"的 headline 作废。三个地址都能启动；
> 差别只在输出通道，以及 `piperace`/pipe 那条独立悬案。

### 记档更正：第一簇是"未结案的已知缺陷"，不是"地址问题已作废"

上一轮"三个地址都能跑 → 地址问题结案"的写法要改。手上真正的一组事实是
**同地址、同镜像、只差构建**的对比：

```
MTIP    @0x4ff6c000 : 取指成功（ECALL from U-mode，mepc=base+0x698）
SYSTIMER@0x4ff6c000 : 取指失败（mcause=1, mepc=mtval=0x4ff6c000），带 MPIE 修复也不变
```

所以正确口径是：**地址不是充分条件**；变量回到那次构建本身，而已用空函数 A/B
把范围缩到 `p4_timer_reready()`/`attach` 在 exec 路径上的那两次写。

记录改成：

> **未结案的已知缺陷（P4）**：systimer 构建下，exec 路径调用
> `p4_tick_attach()`（`CLIC_WORD(20)` + `csrw mclicbase`）会让第一个用户程序
> 在入口取指失败。**镜像内容与地址已被排除**（两构建逐字节相同、MTIP 在同地址
> 正常）。不要再去查链接布局。

顺带核过一件事：systimer 那条路径里**没有** `mie` 的读改写，所以"清掉 mie
顺手结案 systimer"不成立；`mie` 清理仍然做了（MTIP 路径，见 `32a5867`）。

### USJ 那一簇：先分清"主机根本没读"和"反压"

最靠前的判断不是"绝不写"，而是**这次运行到底有没有主机在读**。调试台上
OpenOCD 走 JTAG，CDC 端口若没人打开/没人读，`IN_DATA_FREE` 可能永远不置位，
那么写多少都是丢——这能把"能不能看到输出随构建漂移"重新解释成**测试台差异**。
判据很便宜：记一个"主机读走字节数/IN token 计数"，整段运行为 0 → 内核无罪。

配套四点（按重要度）：

1. **丢要可见**：短写要返回实际写入字节数，让 `write_all` 重试，而不是静默
   截断；另加 `usj_bytes_dropped` 常驻计数。
2. **两种满分开计**：`usj_backpressure`（主机在慢读，退避重试）与
   `usj_no_host`（没人读，按策略丢弃、**绝不重置端点**）。
3. **端点重置的触发条件是主机侧事件**（看到新的 IN 事务 / `IN_DATA_FREE`
   恢复），不是"连续 N 次满"——盲目重写 `EP1_CONF` 会打断主机正在读的那一包。
4. **判据不能和被告是同一组件**：`提示符 + help` 依赖 USJ 本身，USJ 死了会
   假阴性。现在有与控制台无关的 `g_alive_mtime`（tick 更新、JTAG 可读，实测
   1.2 s 内从 0xd2b574df 走到 0xe161c117），存活判据用它。

另有一个便宜反证：若卡死真是"64 字节 FIFO 写满"，截断点应随写入量移动；
故意打一长一短两行各跑一次——截断点跟着变 → 溢出成立；始终停在同一位置 →
"端点从一开始就没有 free"，即上面"没人读"那条。

### 流程纪律（这几天已付出三次学费）

1. **证伪实验必须在失败配置里做**——M 探针、这轮的地址实验都是在健康构建上做的。
2. **消融/探针必须带"确实生效"的读回证据**——PMP 消融只回了 `cfg0`，没回
   `pmpaddr0`；NAPOT 的类型看 A 字段（`11`=NAPOT），`0x1F` 才对。
3. 记档写"观察 + 未排除项"，不写"已结案"；否则下一个人会照着错的结论查。

### §40 续：测量方法本身的坑（2026-12-06）

这一轮先证伪了三件"结论"，其中两件是自己测量方法的产物，先说清楚，免得
下一个人照着查：

1. **`p4-run.py` 每次打开 COM9 都会复位芯片**（`rst:0x17 CHIP_USB_UART_RESET`）。
   所以 `cat /proc/uptime` 在每次运行里都显示 ~0.4 s 是**正确**的——板子刚
   启动 0.4 s，不是时钟停了。此前"tick 冻在 0.40 s"的整条推理作废。
2. **JTAG 在核被 halt 后 `reg pc` / `minstret` 不能当"CPU 是否在跑"的判据**。
   卡住时连续 resume/halt 读到同一个 pc、`minstret` 2 s 只涨 13800，而
   `mcycle` 涨 4 亿（mcycle 在 halt 时也照走）。健康空闲态同样口径则是
   2 s 涨 468 万条。要看"有没有在跑"，只能用内核写的快照，不能用 halt 采样。
3. **把 `usj_flush()` 从 tick 里拿掉后出现的 "15.3 s" 与 "0.4 s" 的对比
   不能当证据**：两次运行都可能差在"端口打开时有没有复位"。所以"USJ 写
   会打死定时器"目前只是**观察到一次相关，未证实**。代码里仍然不让 tick
   碰外设，理由是定时器中断里做 USB I/O 本身就不该做，而不是因为已证实。

### 仍然成立的事实

- `mintstatus`（CSR 0x346）**不可读**，读它会非法指令陷入（实测）。
- 卡住时的内核快照（`process_snapshot`，由 syscall 刷新，tick 死了也能读）：

  ```
  tick 409  ps_tick 409   wait_block 2  wait_wake 1  lag_push 0
  pid 1 WAIT_CHILD(wait 3)  pid 3 running  pid 4 ready  pid 5 ready
  ```

  即：shell 在等 piperace，piperace 在等 pid 3，pid 3 占着 CPU 不再进系统
  调用，另外两个任务 ready 但得不到调度。**不是丢唤醒**（lag/wake 计数都
  对得上），是"占着 CPU 的任务不再让出"。
- 同样状态下 `mcause = 0x081f0008`（MPIL=0x1f）和 `0x08000008`（MPIL=0）
  都出现过；用户态返回现在**固定 pop 到 0**（`.Lrestore`），因为用户任务
  永远跑在 0 级——这是体系结构上正确的写法，不管 0x1f 那次是不是元凶。
- 健康的一次运行（同一启动内）：`cat /proc/uptime` 0.404 → `sleep 1000`
  → 1.405（+1.001 s，时钟正常）、`ls /bin | wc` = `5 46 330`、
  `piperace 1 1` = ok。`piperace 2 8` / `2 1` / `1 8` 仍挂起。

### 控制台

- 一次包发多字节会丢（429 字节进 13 个包，主机只收到几个字符），所以
  **一包一字节**；端点忙时**有界等待**（20000 次）后丢弃并计数，不再无界
  自旋。抓原始字节可见完整启动横幅与提示符。
- `console_putc()` 末尾恢复 `plat_console_flush()`；tick 不再碰 USJ。

### 下一步（按顺序）

1. 抓 pid 3 在卡住时的**内核栈**（它是"running"且不再进 syscall）：判断
   它是在用户态死循环，还是在某个 syscall 里转圈。判据用 `saved`/`kframe`
   里的 mepc/ra，而不是 halt 时的 pc。
2. 若在用户态死循环：查 piperace 的 `write_all`/`read` 在短写/短读后的
   重试条件，以及 `-w`/`-r` 子进程的退出路径。
3. 若在内核里：看 `pipe_write` 满环后的 `block_on_pipe_locked` 是否真的
   被走到（现在有 `g_wait_block`/`g_wait_wake` 与 `wpipe/wdir` 快照）。
4. 不建议再动 tick 源；`sleep 1000` 已能在同一启动内给出 +1.001 s。

### §40 续二：tick 被"系统调用风暴"饿死，不是优先级低（2026-12-06）

上一问"pid 3 怎么会卡 tick"，现在有数据了：

- **MPP 直方图**（trap ring 存 `mcause`，CLIC 下 `mcause[29:28]=MPP`）：
  `g_tr_mpp_m=408`、`g_tr_mpp_u=367`、`g_tr_m_userpc=1`。
  即"用户 pc 却从 M 模式陷入"共 **1 次**，下一次陷阱就自愈。**权限泄漏存在，
  但不是本次卡死的主因**。
- 卡住时（去掉 WFI 的对照构建，CPU 确认在跑）：2 s 内 `minstret` 涨 **2500 万**、
  `ring_n` 涨 **27441**（≈13.5k 次系统调用/秒），而 `tick_count` 只涨
  **2**；`mcause=0x08000008`（MPIL=0）、`mstatus=0x80`、CLIC line7 `ie=1 ip=1`。
  所以 **CPU 活着、时钟源 pending、级别账本=0，tick 却几乎不投递**。
- 表里：pid 1（shell）在等 pid 2；**pid 2 是 ready，却永远得不到调度**；
  pid 3 一直 running，每秒 1.3 万次 write/read。

结论有两层，互相独立：

1. **tick 速率塌了**（约 1–11 次/秒，正常 1000）。在 tick handler 里对
   line 7 做一次 `ie` 0→1 的强制边沿后，同一场景从 1–2 tick/2 s 变成
   253 tick/2 s —— **有量级差别，说明 CLIC 对 MTIP 的 pending 不是靠
   比较器自己重新触发**。这个改法仍是实验性的（可能打断正在服务的中断），
   未合入。
2. **调度饥饿**：`tick` 落在 M 模式的系统调用里时，`process_resched()` 按设计
   拒绝切换；一个以 13.5k syscall/s 循环的任务可以让 ready 任务永远不运行。
   这与 tick 快慢无关——即使 1 kHz，只要 syscall 密度高，落点仍多为 M 模式。

下一步两个可独立验证的修法：

- **A（时间不丢）**：`syscall_dispatch()` 入口检查 `mtime >= mtimecmp`，
  过期就补跑一次 `plat_timer_tick()`（重装+计数）。验收：syscall 风暴下
  `/proc/uptime` 仍与墙钟一致。
- **B（调度不饿）**：syscall 返回用户态前，若有更高优先级 ready 任务就
  让出（`preempt_if_higher` 的等价点），而不是只在 tick 里判。
  验收：`piperace 2 8` 里 ready 的父进程能拿到 CPU。

两块都能用现有的 `g_ps_snap` / `g_tr_*` / `tick_count` 判，不依赖控制台。

### §40 续三：调度饥饿的机制已确认；两种修法都会回归 `ls | wc`

机制（已用计数器确认，2026-12-06）：

```
g_tick_user = 4      g_tick_kern = 395     (399 次 tick 采样)
g_rs_req = 399  g_rs_take = 5  g_rs_skip = 395
```

- `process_tick()` 的 quantum 只在 **tick 打断用户态** 时才递减。tick 只有
  4/399 落在用户态，其余都在内核里 → quantum 几乎不减 → `need_resched`
  几乎不置位 → ready 的父进程永远不被选。**"请求根本没发出"**，不是丢唤醒。
- 同一场景：`piperace 2 8` 期间 2 s 内 `ring_n +1849`（几乎全是 tick）、
  系统调用只有 +16，而子进程在用户态空转。

两种修法都试过，**都能救活父进程，但都会让 `ls /bin | wc` 回归**：

1. 把 quantum 递减移到 `plat_fault_is_user()` 判断之前（tick 落在内核也计数，
   只在 `process_resched()` 消费时仍要求用户帧）；
2. 在 syscall 返回调用者时兑现 `need_resched`（`out == r` 才调用
   `process_resched`）。

结果：`piperace 2 8` 的父进程能拿到 CPU、整轮**跑完**（`g_ps_n` 回到 1），
但 `ls /bin | wc` 之后 shell 卡在 `write()`（`g_last_nr=1`、`g_ps_n=1`、
`g_sc_n` 持续增长），不再打印任何东西。两次都回退，main 保持 `c2fdc82`
（`ls /bin | wc` = `5 46 330`、`piperace 1 1` = ok、`sleep` 正常）。

另外一并记录（同批回退，未单独验证）：`console_echo_tick()` 每 tick 最多
drain 1 字节，避免 tx_room=63 时 tick 在 echo 上每字节自旋 ~0.1 ms；以及
`plat_console_tx_room()` 实际上只有 1 字节/包。

下一步应先查"频繁抢占为什么会让 `ls | wc` 的 shell 困在 write"，再重新
启用上面任一修法；判据用 `g_ps_n`/`g_last_nr`/`g_sc_n`，不看控制台输出。

### §40 收口：MIL 卡在 31 的根因与修法（2026-12-06，已实测）

前一节把锅归给 tick 投递；现在有了直接证据和修法。

**直接测量**：在 `piperace 2 8` 卡住时，从内核里读 CSR（P4 eco7 上
`mintstatus` 是 **0xFB1**，不是 0x346；读 0x346 会非法指令）：

```
mintstatus = 0x1f000000   -> MIL = 31
mintthresh = 0x0f
clicint7   = 0x1fc00100   ip=0 ie=1（比较器已按 +1 ms 装好）
mcause     = 0x081f0008   MPIL = 0x1f
```

即：**定时器线本身是 31 级，而 MIL 也被顶到 31**。CLIC 的规则是"级别 > MIL
才投递"，31 > 31 不成立，于是永远进不来。`mstatus.MIE` 是可写的
（实测 0x1 -> 0x9 -> 0x1），不是它的锅。

**MIL 为什么卡住**：这颗核的 `mret` 只在 **`mcause[31]`（中断位）为 1** 时
才用 `mcause[23:16]` 回写 `mintstatus.mil`；异常返回不动这个级别。而调度器
恢复的是**另一个任务保存的帧**，那帧通常来自一次 `ecall`（bit31=0）；于是
tick 处理器的 31 级从未被 pop，任务带着 MIL=31 继续跑，之后连 tick 自己都
进不来。这同时解释了为什么只有多进程/长时间运行时才发作。

**修法**（`arch/rv32/start.S`，`.Lrestore`）：写回 `mcause` 时，bit31 取
**当前正在返回的那次陷阱**的属性（`csrr mcause` 的 bit31），而不是帧里
保存的那一份；用户帧的 `MPIL` 仍固定为 0（用户态永远在 0 级），内核帧用
live MPIL。这样：中断返回 pop 一级，异常返回不 pop，正好一次。

**实测结果**（同一构建，P4 COM9）：

| 场景 | 结果 |
|---|---|
| tick 速率 | 423 -> 3478 / 3 s（≈1.02 kHz），`g_tick_dt = 200190..200258` |
| `piperace 2 8` | 跑完（`g_ps_n` 回到 1），不再挂 |
| 启动 | 横幅、提示符正常 |

T0：19 个 target 全构建通过，`go test ./...` 全绿。

### §40 更正：MIL=31 不是充分条件；控制台端点会永久"不 free"

**更正前一条。** 之后又测到 `mintstatus = 0x1f000000`（MIL=31）**同时 tick 稳定
1 kHz**（423→3478/3 s、`g_tick_dt`≈200k），所以"MIL 卡 31 导致停钟"不成立为
充分条件。`.Lrestore` 里"按当前陷阱的 bit31 决定 pop"仍按体系结构保留，但
**不能记为修复**；`piperace 2 8` 之后仍会复现。

**另一个角度（按"先看别的测试项"）：控制台端点自己会卡死。** 直接读
`USJ EP1_CONF`：

```
g_room_ep1_conf = 0x00000000   （1973 次连续采样，IN_DATA_FREE 恒 0）
g_usj_wr = 304  g_usj_flush = 304  g_usj_dropped = 0
```

即启动横幅那 304 字节发完、主机也读到了之后，**端点再也不报告 free**。
之前的 `plat_console_can_take()` 以 free 为准，于是 shell 在 `write()` 里
活锁：`help` 期间 `g_last_nr=13`（yield）刷 2000 多次、写出 0 字节、tick 仍在
跑。这不是调度、不是 tick，是**写路径把"端点忙"当成"永远不能写"**。

现在 `plat_console_can_take()` 恒返回 1：字节交给 `usj_putc()`，它有界等待
后丢弃并计数。效果是 shell 不再活锁（`help` 后回到 `read`，`g_ps_n=1`），
但端点不 free 期间输出仍然丢失——这被 `g_usj_dropped` 如实记录。

**仍未解释**：同一构建里 `help` 只让 `g_usj_wr` 增加 4（= 回显），2 KB 的
帮助文本根本没到驱动；需要从 shell 侧或 `console_write_some` 的短写返回
路径继续查。判据继续用 `g_usj_wr/flush/dropped` 和 `g_ps_n/last_nr`，
不看控制台是否有字。

### §40 续四：合并 IDF/Zephyr 的 USJ 结论 + 现在的可观测性障碍

按"参考其他系统"核对了 USB-Serial/JTAG 的写法：

- **ESP-IDF GH #19509**：复位后 CDC IN 端点会进入 `EP1_CONF = 0x0` 的死状态，
  `serial_in_ep_data_free` 恒 0，主机 IN token 全被 NAK；**写一次 `WR_DONE`
  重新提交**即可恢复（约 20 ms）。死状态附带 `INT_RAW = 0xb103`。
- **Zephyr** `drivers/serial/serial_esp32_usb.c`：同样在不可写时调
  `txfifo_flush()`，注释写明 WR_DONE 会重新提交"被 USB bus reset 丢掉的
  提交"。
- **C6/P4 TRM**：`SERIAL_IN_EP_DATA_FREE` 在写 WR_DONE 后为 0，直到主机取走
  数据；"FIFO 满"和"没主机"在寄存器上无法区分。

据此加了 `usj_unwedge()`（`INT_CLR` 全清 + `WR_DONE`），启动时调用一次、
`usj_putc` 有界等待超时后再试一次，计数 `g_usj_recover` / `g_usj_recover_ok`。

**实测仍不够**：`help` 期间主机 60 s 只收到 6 字节（回显）+ 5 字节（提示符，
约 20 s 后才到），帮助文本一个字都没有。结合"每字节有界等待 20000 次"，
量级正好是 2 KB × ~10 ms/字节、全部丢弃。`g_usj_recover_ok` 仍为 0，说明
这次 `WR_DONE` 没能把端点从死状态里救回来（可能需要 `in_ep1_st==idle &&
wr_addr==0` 的条件，或芯片复位后另有状态位）。

### 测得 tick 一直是好的

不接串口时连续两次读：

```
48216 -> 51220 (+3004 / 3 s)
17815 -> 20818 (+3003 / 3 s)
```

**1 kHz。** 此前 `tick ≈ 400` 的读数都是"刚复位"——串口 open/close 会触发
`CHIP_USB_UART_RESET`，JTAG 紧接着读到启动 0.4 s 的状态。

### 现在的可观测性障碍（重要）

**串口保持打开时，JTAG attach 会把芯片复位**（实测读数 `tick=78`、计数器
全部归零），所以"命令执行期间的计数器"和"主机收到的字节"无法同时测。
现有的替代：把计数写进 **RTC/retention RAM**（核心复位不清零），或者在
命令结束后由内核把 `g_usj_*` / `g_wr_*` 直接回显到控制台。

下一步二选一：

1. 先把计数放进 RTC RAM，再复现 `help`，复位后用 JTAG 读"上一次"的数；
2. 直接查 `EP1_CONF` 死状态的完整条件（`in_ep1_st`/`wr_addr` 在哪些位），
   照 IDF 的条件精确复现 un-wedge。

### §40 续五：两次"看清"尝试的结果（2026-12-06）

**1. `.noinit` 邮箱（DRAM）不可用。** 关串口触发的是芯片复位，ROM 会重新加载
镜像并把加载段的 memsz 清零，`.noinit` 也在里面；跨不过去。实测复位链里
`best`/`prev` 只留下 9 tick 的短命启动，跑完 `help` 的那次（~20 s）读不到。
要继续这条路，得用 RTC/LP RAM（P4 的地址未确认）或把 `.noinit` 放到加载段
之外。

**2. `/proc/console` 可用，但只在本启动内有效**（新增节点，输出
`tick/last_nr/ps_n`、`wr/flush/drop/busy/recover`、`wr_in/len/room_n/ep1_conf`、
`int_raw/int_st`）。问题是复现 `help` 之后，**连下一条命令的回显都没有**，
说明这 30+ 秒里 tick 根本没在跑（RX 轮询在 tick 里），所以 `cat` 也没机会
执行。这比"控制台慢"更严重：**大段输出期间整机被冻住**。

对照实验（`USJ_WAIT_SPINS`）：20000 → 启动横幅正常但 `help` 后冻 30 s+；
200 → 启动横幅直接乱码（健康路径也丢字节）；2000 → 启动正常、`help` 后
仍然冻住。所以"每字节等待"不是唯一成本，写大段文本期间还有别的东西把
CPU 按住（tick 不跑 → RX 不回显 → 我们看不到任何后续证据）。

**下一步（不依赖控制台与复位）**：把 tick 心跳引到一个 GPIO（板上有 LED），
或者把 tick 计数写进 RTC 域，然后用示波器/复位后读取判断"写大段输出期间
tick 是否还在跑"。在拿到这个判断之前，不再改 USJ 的时序参数。

### §40 续六：USJ 中断源号找到（22），泵接通但回显仍停在第 1 字节

**来源**：GitHub 拉不到，Gitee 的 esp-idf 镜像可以，直接拿到
`components/soc/esp32p4/include/soc/interrupts.h`：

```
22  ETS_USB_SERIAL_JTAG_INTR_SOURCE      <- P4 上是 22，不是 C3 的 26
53  ETS_SYSTIMER_TARGET0_INTR_SOURCE     <- 与之前的记录一致
```

**照 C3 的驱动接上后**（`drivers/serial/esp32c3/usj_console.c` 是成熟实现：
4 KiB 环 + 一次一包 + `SERIAL_IN_EMPTY`）：

- 源 22 映射到 CLIC line 21、打开 line 21、`usj_irq_init()` 只开 RECV_PKT；
- **中断确实在跑**：`g_diag_n = 78`（line 21 被取到 78 次）；
- 但第一次运行出现 **4 KiB 的 0x00**：`g_usj_flush=4400` 而 `g_usj_wr=364`。
  原因正是 C3 注释里点名的竞争——**中断里的 drain 和写者的 drain 同时推进
  `tail`**。C3 用 `plat_irq_save()` 包住整个 drain，我们漏了；补上后 0x00
  消失。

**仍未解决**：补上竞争保护后，启动干净、提示符正常，但 `help` 只回显
**第一个字符**就停。已知的成因线索：

1. `usj_in_timer` 只覆盖 `plat_timer_tick()`，而 echo 是在其后的
   `process_tick()` 里写的——等于没防住"定时器陷阱里写 EP1"；
2. 改成"写者永不排空、只在 syscall 入口和中断里排空"后，仍然在最开始停住。

**已回退**到 `fc2ea3a`（19 target 全构建、`go test` 全绿），上面这些改动没有
留在 main。下一步应当从 `process_tick()` 的 echo 路径入手：它确实是在
`trap_handler` 的 tick 分支里调用的，任何在那里发生的 EP1 写都会停钟；把
echo 改成"只入队 + 由 line 21 中断排空"（现在中断已经可用）是剩下的最后
一刀。

### §40 续七：判决实验否掉"端点卡死"，并做出跨复位的计数器邮箱

**判决（关键）**：在 `plat_board_early` 里用最原始的"轮询 FREE + 写一字节 +
WR_DONE"连打 4 KB 字符，主机收到 `4710` 字节（含字符流尾部 + 完整启动）。
**4 KB 都能出去**，所以 USB 端点、主机、线都没问题，问题在我们的环/中断驱动。

据此逐项排除：满 64 字节包的 ZLP、改 63 字节短包、改 1 字节/包、ISR 先清
后 drain、USB APB/48M 时钟与 PHY（IDF 默认已是开/`0x4200`）、以及 syscall /
idle / 中断三种排空点——**都没有让 `help` 的输出出现**。

另一个线索：提示符是 shell 经 `write()`（syscall 上下文）写的，**它出现了**；
之后消失的是 **echo（在 tick 里产生）**和命令输出。所以 TX 端点无罪，剩下的
嫌疑在"tick 收到 RX → 入 echo 队列 → 排空"这条链。

**新instrument：flash 邮箱**（`0x60000`，在 `lfs_offset` 之前的空闲区）。
关串口/attach 都会复位芯片，RAM 与 LP SRAM 都留不住；flash 可以。启动时
`plat_timer_init` 之后（`kprintf` 已可用）读出来打印，第一次收到输入的
系统调用里存一次。已验证跨复位可读：

```
p4 last: tick=0 nr=0 ps=0 rx=0 wr=162 flush=161 drop=1 free=161
p4 last: ep1=00000000 raw=00000000 st=00000000 dt=0 arm=200000 busy=1 rec=1
```

注意 `kprintf` 在 `plat_board_early` 阶段不输出（实测），必须放在 timer 初始化
之后。

T0：19 个 target 构建、`go test` 全绿。

### §40 补充：P4 输入后 shell 停住，根因是 1ca66de 的 mret 等级修改（2026-12-06）

**现象。** 启动、横幅、行回显都正常；第一行输入（单独一个 Enter 也算）之后
shell 不再运行：没有新提示符，命令不执行（`echo zzz > /zzz` 不落盘，事后
读 flash 文件系统也没有 `zzz`），内核心跳也停；但 tick 仍在计数（JTAG 实测
315 -> 1925 / 2 s）。`cat /proc/uptime`、`help`、`piperace` 全部无输出。

**二分。** 以 `561bfed`（P3，U-mode + flash 文件系统）为 good、`main` 为 bad，
每次只构建/烧录 `esp32p4-generic` 并发送同一行 `echo hi`：

- `561bfed`、`de43387`、`32a5867`、`5fe8f2b` 通过；
- `1ca66de`（`mret` 按当前陷阱的 `mcause[31]` 弹 CLIC 等级）失败。

`1ca66de` 的父提交（`5fe8f2b`）通过，所以回归只来自它。另一个独立症状：
`sleep 500` 之后提示符不再出现（`sleep` 是 shell 内置，走 SYS_SLEEP 和 tick
唤醒）；`1ca66de^` 没有这个问题。

**尝试过的修法（都实测过，都不够）：**

- A：内核帧用 live `mcause`，用户帧保持异常式返回。控制台恢复、`piperace 2 8`
  通过，但 `sleep 500` 之后不再唤醒。
- B：只在真正从陷阱返回时用 live `mcause`（`rv32_enter_user` 合成入口不算）。
  `echo hi` 仍然失败，说明 tick 唤醒用户帧时弹等级就是会停住 shell。
- C：只在 ecall 返回用户帧时把 `mcause[31]` 置 1（弹到 0）。`echo`/`sleep`/
  `cat`/`help` 全部通过，但 `piperace` 仍停在 `spawn p0` 之后。

**采用的处理：整体回退 `1ca66de` 的 `start.S` 改动**
（`git checkout 1ca66de^ -- arch/rv32/start.S`）。P4 上实测：

```
echo hi            -> hi + tos>
sleep 500          -> tos>（按时唤醒）
echo after         -> after + tos>
cat /proc/uptime   -> 4.388
echo zzz > /zzz    -> tos>
cat /zzz           -> zzz
help               -> 完整 2 KiB 文本 + tos>
```

**代价。** `1ca66de` 想修的 MIL=31 抢占问题回到未决（它的测量仍然成立：
任务在 tick 返回后可能停在 level 31；`piperace 2 8` 在它之前也停）。这次
不能用“输入后 shell 不再运行”去换抢占；等 §39/§40 的 pipe/调度问题有独立
证据时一起修。`piperace 1 1` / `piperace 2 8` 在本次回退后仍停在
`spawn p0` 之后，这是既有未决项，不是回退引入的（§39/§40）。


**顺便记录（既有失败，不是本次引入）**：	ostest smoke 里的 
selftest 在 QEMU rv32/rv32smp 上、在本次改动前的 4868021（含 1ca66de）上同样输出 
selftest: FAIL（
emote_selftest() 返回非 0）；本次回退不改变它，留到 B-6/真 lower 一起处理。



### §40 补充：P4 控制台丢字（2000 次等待太短，已改 8000，2026-12-06）

**现象。** `ls /` 等多行输出偶尔丢首字节（`dev/` 显示成 `de/`，`bin/` 成
`in/`），每条命令丢 0~1 字节，位置不固定。

**对账方法。** `/proc/console` 在命令前后各读一次：offered = `wr` 增量减去
读取自身已经到达主机的字节；received = 命令实际收到的字节。

**测量（基线 `USJ_WAIT_SPINS=2000`）。** 3 次 `ls /` 里 1 次 lost=1，
`drop`/`busy` 各 +1；offered=109，received=108。`help` 的 1962 字节在同样的
窗口里刚好全部送达，说明是“主机偶尔晚一两个 USB 帧”，不是固定丢。

**修改。** `USJ_WAIT_SPINS` 2000 -> 8000（约 8 个 1 ms 全速帧）。实测 10 次
`ls /` + 5 次 `help`：offered 与 received 全部相等，`drop` 全程 0；期间 tick
从 75 到 73662，控制台没有拖住时钟。

**代价与后续。** 端点真的卡死时每字节最多等 8 ms 再 `usj_unwedge`/drop，
2 KB 写仍会结束，不会无限自旋。长期方案仍是 C3 的 TX ring +
`SERIAL_IN_EMPTY` 中断（IDF 也走这条路），任务上下文完全不碰 FIFO；本轮先用
有界等待把真实数据损失消掉。


### §40 补充：P4 10 分钟稳定性 + tick 频率实测（2026-12-06）

**稳定性（`66ecc4e` 镜像）**：2888 轮，0 失败，`drop` 峰值 0；包含 144 次
`dd` 32 KiB 读校验、288 次 `help`（每次 1962 字节）对账、每轮 `ls /`、
每 25 轮 `sleep 500`，以及每 5 轮的 `cat /proc/uptime`。

**发现 1：tick 频率常量错了。** `P4_TIMER_HZ=200000000` 时实测空闲
801 Hz（200e6 * 801/1000 = 160.2 MHz），连续 `help` 时 508 Hz。改为
`160000000` 后：空闲 1001 Hz，`sleep 1000` 墙钟 1.057 s，`/proc/uptime`
与墙钟一致。`plat_cpu_hz()` 同步改为 160 MHz（mtime 与 mcycle 1:1）。
如果以后 bootloader 改了核心时钟，这两个常量要跟着改。

**发现 2：持续输出时 tick 仍会掉。** 空闲 1001 Hz -> 连续 `help` 585 Hz，
约 41% 的 tick 在用户任务忙时被抑制。这跟 §40 的 MIL=31 抢占是同一个
问题（`1ca66de` 曾试图修，但因控制台回归被回退）。等 C3 式 TX ring 落地、
任务上下文不再长时间占用 console 写路径后，再集中修抢占；届时应看到
busy 也回到约 1000 Hz。


### §40 补充：P4 CPU 160 -> 320 MHz（数字分频，2026-12-06）

**读到的初始状态**：`hp_clk_ctrl=0x1ffffffd`（CPU 源 = CPLL），
`root_clk_ctrl0=0x20`（CPU 分频 2），`root_clk_ctrl1=0`（MEM 分频 1），
`root_clk_ctrl2=0x10000`（APB 分频 2）→ CPLL 320 MHz、CPU 160 MHz。

**320 MHz 不需要模拟校准**：CPLL 本来就是 320 MHz，只要把 MEM 分频改 2、
APB 分频保持 2、CPU 分频改 1，再置 `root_clk_ctrl0` bit4
（`reg_soc_clk_div_update`）应用。寄存器顺序：先总线下调（MEM=160、
APB=80，满足 MEM<=200/APB<=100），再抬 CPU。

**实测**（`P4_TIMER_HZ=320000000`、reload 320000）：
- 空闲 tick 1007 Hz，`sleep 1000` 墙钟 1.058 s；
- 5 次 `ls /`：118/118，lost 0，drop 0；
- `help` 1962 字节完整；
- `USJ_WAIT_SPINS` 同步 8000 -> 16000：等待按 CPU 迭代数计，320 MHz 下
  16000 仍约 8 ms 墙钟；
- 持续 `help` 时 tick 仍约 591 Hz（MIL=31 的既有抑制，和频率无关）。

**360/400 仍需要模拟步骤**：CPLL 要从 320 改到 360/400，走
`clk_ll_cpll_set_config` + `regi2c_ctrl_ll_cpll_calibration_start/done/stop`
（regi2c 模拟寄存器写入），失败会挂死、需要物理插拔 USB。这一步单独做，
先保留 320 MHz 这个可回退的版本。


### §40 补充：P4 控制台改为 C3 式 TX ring + SERIAL_IN_EMPTY 中断（2026-12-06）

**改动。**
- 1 KiB TX ring：`usj_putc` 只入队（满则丢最新字节并计数），任务上下文不再等 FIFO；
- `usj_tx_drain` 每次从 ring 取最多 **63** 字节写进 FIFO + 一次 `WR_DONE`。
  63 而不是 64：64 字节包会被主机当成未完成 USB 传输，要等短包/ZLP 才释放；
  实测 2 KB `help` 中途停 8 s（2026-12-06），改成短包后消失；
- `SERIAL_IN_EMPTY` 中断驱动后续排空；INTMTX source 22 -> CLIC line 21；
  RX 也走同一中断线（trap 路径先 `tty_poll()`，再 `plat_irq_service()`）；
- `can_take` 返回 ring 余量：ring 满时短写，`write_all` yield，中断排空；
- 1 秒看门狗只在 `g_usj_flush` 完全没推进时重提交，且只清 IN_EMPTY、不清 RX 锁存。

**实测。**
- `help` 连续 1926 次：0 失败，最慢 0.09 s；改前 481 次里 1 次只收到 42 字节
  （后续数据在 8 s 后才到）；
- 5 次 `ls /`：offered/received 118/118，drop 0；
- `echo`/`cat`/`sleep 1000`（1.054 s）/littlefs 写读/`dd` 128 KiB 校验全过；
- 10 分钟 soak：3080 轮 0 失败、drop 0、154 次 dd 校验、308 次 help 对账；
- 持续 `help` 时 tick 从 591 Hz 提到约 877 Hz（任务上下文不再长时间占用 console）。

**代价。** ring 满时丢最新字节（有计数），与 UART 发送器满的行为一致；
`USJ_WAIT_SPINS` 不再使用，旧的逐字节等待/FIFO 忙丢字节路径删除。

**仍未决。** soak 中 `uptime` 只走到墙钟的约 73%（419/573 s）：连续用户负载下
tick 仍被抑制，即 §40 的 MIL=31 抢占问题；下一步用 `mcause[23:16]` 直方图定位。


### §40 补充：tick 丢失不是 MIL=31，而是 exec 的长关中断（2026-12-06）

给 `/proc/console` 加了 tick 打断时的 `mcause[23:16]`（被中断上下文的 MIL）
直方图。持续 `help` 8 s：

```
mpil0 = 7044    mpil31 = 0    mpilmid = 0
```

用户任务一直在 level 0，所以 **MIL=31 不是** 879 Hz 的原因。对比：

- `echo x`（shell 内建，不 exec）：1002 Hz
- `help`（每次 exec `/bin/tools`，从 SPI flash 读）：882 Hz
- `tick_dt_max` = 13,575,421（约 42 ms）

即 exec 的 flash 读路径有一段约 42 ms 的关中断；原来的 tick 在延迟后
从 `now` 重新计时，每次停顿都永久丢掉时间。

**修改**：`plat_timer_tick` 按 `mtime` 实际经过的周期数累加 `tick_count`
（上限 64），不再每次只 +1。sleep 走 deadline（`wake_tick =
plat_ticks() + n`），所以补记账是安全的。实测：

- `help` 8 s 循环：882 -> **1000 Hz**
- `sleep 1000`：**1.001 s**（墙钟）
- `echo x`：1007 Hz，空闲 1008 Hz

`/proc/console` 现在也输出 `tick_dt` / `tick_dt_max`，方便下次看定时器问题。

**仍未做**：把 exec 的 flash 读临界区切小。现在只是把丢的时间补回来；
关中断期间调度器仍然无法抢占（这是硬件/临界区的物理限制）。


### §40 补充：P4 HIMEM 布局，任务区 448 -> 576 KiB（2026-12-06）

**静态分析结论**（dump ROM + 读寄存器）：
- L2MEM 底部 128 KiB 是 **L2 cache**（`CACHE_L2_CACHE_CACHESIZE_CONF`
  `0x3FF10278` 读 `0x200`，one-hot bit9 = 128k），不是 SRAM；
- ROM 的 data/bss 拷贝到 `0x4FFBF000-0x4FFC0000`，栈在
  `0x4FFBCFC0`（core0）/ `0x4FFBEFC0`（core1）；
- `ROM_Boot_Cache_Init` 无条件把 L2 设成 128k，所以内核镜像不能链接在
  `0x4FF00000`（ROM 加载时那块还是 cache 存储）。

**HIMEM 布局**：
- 内核链接到 `0x4FF90000`（cache 之上、ROM 之下），ROM 直接加载；
- `__app_base = 0x4FF00000`，`PLAT_APP_MAX = __kernel_base`；
- `plat_board_early` 写 0 到 `0x3FF10278` 关 L2，底部 128 KiB 变成 SRAM；
- 用户区 `[0x4FF00000, 0x4FF90000)` = **576 KiB 连续**；
- 用户/内核栈判定从 `sp >= __app_base` 改为
  `__app_base <= sp < __kernel_base`（`start.S` 的 trap entry / `.Lrestore`
  和 `from_user()`）。

**实测**：`/proc/mem` SRAM 752 KiB、kernel 166 KiB、tasks **576 KiB**；
`echo`/`sleep 500`(0.50 s)/`help`/`ls`/`mem`/`wheap`/`stk`/`deep 3`/`dd`
128 KiB 校验/文件系统写读全部通过。

**代价与后续**：
- L2 关闭后 flash 读略慢（`help` 0.06 -> 0.09 s），可接受；
- 下一步加 **config 开关** 选择 HIMEM / XIP；XIP 需要移植 P4 的
  cache-MMU（ROM 已有 `Cache_FLASH_MMU_Init/Set`）。内核在 RAM 的优势是
  flash 读写时不需要为“取指不能走 flash”而关中断。


### §40 补充：P4 SRAM 与 L2 cache 的关系（2026-12-06）

在 cache 之上（`0x4FF20000`）对 384 KiB × 4 做读循环：

- L2 开（128 KiB，`0x3FF10278=0x200`）：**276 MB/s**
- L2 关（写 0）：**276 MB/s**

说明 P4 的 L2 **不在 SRAM 路径上**：HIMEM 关 cache 换 128 KiB 任务区，对
SRAM 带宽没有代价。

**PSRAM 还不能测**：镜像没有 IDF bootloader，AP Hex PSRAM（MSPI3，
`0x48000000`）未初始化，直接读会挂住 MSPI（实测）。需要移植
`esp_psram_impl_ap_hex.c` 的 MPLL/MSPI3/DLL/时序 tuning/MMU 初始化
（千行级），这是下一项。

当前停在 **HIMEM**：内核链接 `0x4FF90000`，任务区
`0x4FF00000-0x4FF90000` = 576 KiB 连续，L2 cache 关闭。


### SMP 后的 P4：core 1、每 hart tick、执行窗口与 `smp -s` 的既有停顿（2026-12-07）

双 HP 核已启动并调度（`0a94c0a`）。新得到的事实：

- `0x50110164` 和 core1 global reset 位在 always-on 域，**芯片复位不清零**。
  上一轮 SMP 启动会把核 1 指向旧镜像，而新镜像还在被 ROM 加载；
  所以 `_start` 先把它按回 reset、清启动地址，`plat_start_cpu` 再放。
- 启动 core1 需要四步（IDF `start_other_core`）：PMU stall code 0xFF、
  `HP_SYS_CLKRST_SOC_CLK_CTRL0` bit4（CPU 时钟）、`HP_RST_EN0` bit8（global reset）、
  写 `0x50110164`。只写启动地址不够（测过：cpu_count 一直是 1）。
- **CLIC 行字与 `mtimecmp` 是核内局部的**：两个 hart 用同一个地址
  （`0x2080101c` / `0x20004000`）访问自己的副本。hart1 写 `+8` 比较器或
  `+0x11000` CLIC 块时，它自己读得到，hart0 读到 0 且不会 fire。
- `tick_count` 只由 hart0 累加（墙钟）；hart1 的 tick 只重装自己的比较器，
  `process_tick`/`process_resched` 仍在 hart1 上执行（1 kHz 抢占）。
- exec 原地重写用户窗口，两个核的 L1 I-cache 分开。`plat_cache_sync_user`
  改用 ROM 的 `Cache_WriteBack_Addr`/`Cache_Invalidate_Addr`（map = ICACHE0|ICACHE1 / DCACHE，
  实测 6.9 us）。**不能用 `Cache_*_All`**：第二个 hart 运行时它们不返回
  （exec 会卡在那里，控制台同时失语）。
- 控制台：只有 CPU0 驱动 USB IN FIFO；hart1 只入 TX ring + kick。

**`smp -s` 的偶发停顿不是 SMP 引入的**：
双核上 10 分钟 `smp -s 2 120` 循环 136 轮，3 轮没有结果行（下一轮恢复）；
用 baseline `3bcca83` 的**单核**镜像跑同样的循环，**第 1 轮**就停在
worker 0 之后，所以这仍是 §39/§40 那个 exec+wait/调度未决项。
halt 时两个核都在运行、`tick_count` 2 s +2110（时钟在走）、shell 在
`ST_WAIT_CHILD`，不是死机。
另外 `ls /bin` 会丢 1.37 s 的 tick（`tick_dt_max=438106540`/320 MHz），单核镜像
完全一样，是既有 flash 读路径的问题。

**待办**：把这次的 halt 证据并入 §39/§40 的根因分析（exec+wait 下
父进程为何不再被调度）；PSRAM/XIP 仍未动。

### 2026-12-07：`piperace` / `smp -s` 停住的定位——内核活着，卡在串口/U屏输出通道

同一现象在 baseline `3bcca83` 的**单核**镜像上也能复现（`smp -s 2 100`
第 1 轮就停），所以不是 SMP 引入的。用 OpenOCD halt 后读内核计数器：

- `g_ps_seq`（每次 syscall +2）在停住期间**持续增加**；
- `tick_count` 以 ~1 kHz 继续增加，`g_ps_n` 从 3 降到 1，`g_last_nr=2`（SYS_READ）
  —— shell 已回到提示符在等输入，**内核没有死**；
- `g_usj_wr` / `g_usj_flush` 表明字节已全部交给 USB IN 端点：TX ring 空、
  `EP1_CONF` IN_DATA_FREE=1、`drop=0`、`recover=0`；
- 向主机发 1 个字节后，挂起的输出会一起出现（新的短包把 USB
  传输补完）。

主机读取方式很关键：pyserial 用 `read(512)`（固定大块 + 超时）时很容易停；
改成 `in_waiting` + `read(n)`（按到达字节数读）后，`smp -s 2 1` **10/10**、
`piperace 1 8` **3/3** 通过（37 ms、216 KiB/s）。但长时间高频循环（3 分钟
`smp -s 2 100`）仍会在某一轮后出现主机写超时（OUT 端点不再被服务），
所以**读法能改善但不能消除**。

尝试过、都没有解决：
- 按 IDF 做法在 IN_EMPTY 中补发 zero-length packet（`wr_done` 再写一次），
  并在 flush 后保持 IN_EMPTY 使能；`g_usj_zlp` 确实在增加，但停住仍然发生；
- 每 64 ms 从 tick 清一次 USJ INT 锁存；
- 包长 1 / 63 / 64 字节各试一遍。

**结论：** 之前把“串口不再吐字”当成内核/调度 hang 的判断需要修正。
P4 的 `piperace`/`smp -s` 在内核侧能跑完；问题在 USB-Serial/JTAG 的 IN/OUT
传输完成语义与主机驱动的交互。判据不要用控制台自己：
看 `g_ps_seq`/`g_ps_n`/`g_last_nr`/两个 hart 的 tick，或用 `in_waiting` 读法。
后续可选：换 Linux 主机（不同 CDC 驱动）做对照；或把 USJ 收发完全改成
IDF 的中断 + 64 字节 ring 模型（包括 ISR 里的 ZLP 时序）。

### 2026-12-07（续）：按 IDF 模型改写 USJ 之后的结果——仍停，已回退

按 `esp_driver_usb_serial_jtag.c` 重写了 P4 的控制台驱动：任务上下文只入 ring、
启动 IN_EMPTY；中断里一次取最多 64 字节写 fifo + `WR_DONE`，ring 空时再
`WR_DONE` 发 zero-length packet；OUT 方向由同一中断吸到软件 RX ring，
`plat_console_getchar()` 从 ring 取。编译、启动、回显、`help`（1962 字节）都正常。

但 `smp -s 2 1`（两个子进程）**仍然在第一个 worker 的输出中间停住**，状态和旧驱动一模一样：
TX ring 空、`EP1_CONF` IN_DATA_FREE=1、所有字节已 commit；然后主机写也超时（OUT 也死）。
用 **PowerShell SerialPort**（完全不同的主机读法）也起于同一位置（95 字节），
所以**不是** pyserial 的读法问题。

进一步缩小范围（旧驱动，同一个 `read(512)` 读法）：

```text
help              1962 B    ok
ls /bin            349 B    ok
cat /proc/mem      294 B    ok
smp -w 0 1          63 B    ok
smp -s 1 1         122 B    ok   （两次都 ok）
smp -s 2 1          停在 "worker 0: cpu 0"
```

即输出量、包长都不是触发条件；**两个并存子进程**才能稳定复现。
停住时内核仍在走：1 s 内 `g_ps_seq` +54（~27 次 syscall）、`tick_count`
~1 kHz、shell 回到 SYS_READ；`out_lock`/`out_lock_cpu` 均为空闲，`g_last_nr` 不再变化后
又会变。所以既不是控制台锁，也不是调度器。

**回退理由**：IDF 模型对这个停住没有改善（且在 `in_waiting` 读法下反而更容易复现），
旧驱动结构更简单、`help` 等长输出也正常，所以未保留。下一步需要能看到
USB 总线的手段（分析仪或 Linux 主机），判断停住时 IN 包到底有没有离开设备。

### 2026-12-07（再续）：ETW + JTAG 定位——**OUT 通，IN 不通**；回车到了设备，回复丢在 IN 路径

用管理员权限开了 Windows 自带的 ETW（`Microsoft-Windows-USB-USBXHCI`
level 5，`logman` + `tracerpt`），同时 JTAG 读设备计数器。复现序列：
`help`（正常）→ `smp -s 2 1`（停在 worker 0）→ 发一个 CR → 发 `echo back\r`。

ETW（xHCI 提交的 OUT 传输）：

```text
07:56:15.524  bytes 5   -> help\r
07:56:18.558  bytes 11  -> smp -s 2 1\r
07:56:22.575  bytes 1   -> CR
07:56:24.618  bytes 10  -> echo back\r
```

设备侧（JTAG）：

```text
g_usj_rx (收到的主机字节)   11 -> 12 (CR) -> 22 (echo)
g_usj_wr (内核产生的输出)   768 -> 926 (+158) -> 948 (+22)
```

即：**CR 确实到了设备**，内核回显了它、并且把挂起的
worker 行 + result + `tos> ` 推进了 TX（+158 字节）；但主机一个字也没收到。
TX ring 空、`EP1_CONF` IN_DATA_FREE=1、INT_RAW 里有 IN_TOKEN（主机还在 poll IN）。

**结论**：停住的是 **IN 方向**（设备→主机）；OUT（主机→设备）一直工作。
所以回车**能让 shell 回到提示符**，但那个提示符永远到不了主机。
这也解释了为什么主机 `write()` 会超时：数据已经到设备，是 host 侧在等
一个和 IN 相关的完成。

设备侧已没有可再做的事（已经把所有字节交给 IN 端点，且 EP1_CONF 没有
中断点 reset 位）。下一步只能看总线：USBPcap（需重启）或 Linux 主机，
重点看 IN 包的 DATA0/DATA1 toggle 和 host 是否 ACK。ETW 原始文件在
`%TEMP%\p4-usb.etl` / `p4-usb.xml`。

### 2026-12-07（USBPcap）：主机 URB 证据——第二个 exec 之后 IN 端点“假死”

装了 **USBPcap 1.5.4.0**（官方签名，从 GitHub 镜像取得），并用
`pnputil /restart-device` 重启根集线器让过滤驱动挂上（不用整机重启）。
P4 在 `\\.\USBPcap3`（bus 3, dev 1, VID 303A / PID 1001）。

复现序列：`help`（正常）→ `smp -s 2 1`（停在 worker 0）→ CR → `echo back\r`。
pcap 里的时间线（ep 0x81 = IN，ep 0x01 = OUT）：

```text
10.058  OUT  submit  'smp -s 2 1\r'      -> complete
10.095  IN   complete 45 B 'orker 0: cpu 0, ...'
10.095  IN   submit    <-- 从此不再完成
14.101  OUT  submit  '\r'                -> complete   (回车到了设备)
16.148  OUT  submit  'echo back\r'       -> 18.148 complete, status=0xC0010000 (cancelled)
20.210  IN   complete 0 B, status=0xC0010000 (cancelled)
```

设备侧同一时间段：`g_usj_rx` 11→12→22（收到 CR 与 echo），
`g_usj_wr` 768→926→948（内核回显 + 挂起的行 + `tos> `）；TX ring 空、
`drop=0`。USJ 寄存器块在“健康”和“停住”时**逐字相同**（EP1_CONF=2、
INT_RAW=0x10b、ENA=4），只有 0x500D2024 这个计数器变了。

**结论：** OUT 一直通；IN 端点在第二个 exec 之后开始对每个 IN token
回 NAK（主机 URB 一直 pending），而软件侧的 fifo 仍报“可写”、没有任何
错误位。已试过且无效：IDF 的 ISR+ZLP 模型、每包等待 WR_DONE 后的
“free→0→1”手握、每 64 ms 清锁存、包长 1/63/64、并在 baseline `3bcca83`
上复现（与读法无关）。

唯一剩下的软件手段是**检测到该状态后重新枚举**（拉低/拉高 D+ pull-up），或把这个现象交给 Espressif。pcap 在
`%TEMP%\p4cap.pcap`（bus 3 dev 1），解析脚本 `%TEMP%\usbpcap_parse.py`。

### 2026-12-07（更正）：“打开串口就复位”是错的——是 DTR/RTS 脉冲，不是 open

用 uptime 逐项量了一下（同一块 P4，同一个固件）：

```text
A）正常 open（不碰 DTR/RTS），读 u1=26.4 s
   关闭再打开 -> u2=2.0 s            ← 复位（在关闭时发生）
B）关闭前先 RTS=False、再 DTR=False（干净关闭）
   u1=6.19 s，关闭、等 3 s、重开 -> u2=10.87 s   ← 没复位
C）带着 DTR/RTS 仍为高电平直接 close（PuTTY 的行为）
   u3=2.54 s，关闭、等 3 s、重开 -> u4=4.54 s     ← 复位了
```

机制是经典的 ESP 自动复位电路：**DTR 低、RTS 高** 的瞬态拉低 EN。
所以：

- **连接（open）不会复位**（用户的经验是对的，PuTTY 源码也只是
  `fDtrControl/fRtsControl = ENABLE`，没有任何拉低动作）；
- **关闭（close）会复位**：驱动退出时把 DTR/RTS 拉低，形成上述脉冲；
- 我们之前每个脚本都“一连就启动”，是因为脚本在 open 后显式写了
  `s.dtr=False; s.rts=False`——DTR 先下降而 RTS 还高，正好是复位脉冲。
  要干净关闭就先 `rts=False` 再 `dtr=False`（或干脆不碰，接受 close 时的复位）。

**对“重连能否恢复”的影响**：PuTTY 断开时会复位，所以重连看到的是
刚重启的 shell（会话丢失）；而不复位的重开（例如先 RTS 后 DTR）并不会恢复
IN 端点的假死，因为没有复位也没有 USB 重新枚举。之前文档里写的
“Opening or closing COM9 resets the chip” 应看作“closing with DTR/RTS asserted resets”。


### 2026-12-07（根因与修复）：关终端复位是 CDC-ACM 芯片复位，且必须 CONFIG_UPDATE

- 寄存器：`USB_SERIAL_JTAG_CHIP_RST_REG`（USJ+0x4c）。bit2
  `USB_UART_CHIP_RST_DIS` 默认 0，即允许 CDC-ACM 的 DTR/RTS 复位整芯片
  （`rst:0x17 CHIP_USB_UART_RESET`）；bit0/bit1 是两条线“检测到复位”的记录。
- 第一次只写 bit2：APB 读回 `0x4`（位确实置上了），可 DTR 脉冲仍然复位。
  原因是这些控制寄存器在 APB 时钟域，48 MHz 的 USB 域有自己的副本，必须
  再写 `USB_SERIAL_JTAG_CONFIG_UPDATE_REG`（USJ+0x60 的 bit0）才会提交。
- OpenOCD 实测（同一块板、同一个固件）：`0x4c=0x4`、`0x60=1` 之后，
  `DTR` 拉低不再复位；随后 uptime 3.69 s → 带 DTR/RTS 关闭 → 重开
  6.76 s，连续、不复位。
- 已经落到 `plat_board_early`：置 bit2 后立即 `CONFIG_UPDATE=1`。
  这条路径关闭的是 USB 串口通道；调试器/JTAG 不受影响。
- **副作用：esptool 的自动复位失效。** `esptool write-flash` 直接报
  `Invalid head of packet (0x08)`（它等不到 ROM）。替代烧写路径：
  `FORCE_DOWNLOAD_BOOT`（LP_SYS `0x50110008` bit2）+ `SYS_SW_RST`
  （bit1）进 ROM 下载模式，`esptool --before no-reset` 写镜像，然后清
  bit2、清 `USB_UART_CHIP_RST_DIS` 并提交，再用一次“正常启动”脉冲
  （打开再关闭串口）。脚本：`scripts/esp32p4/flash.py`。
- **坑：`FORCE_DOWNLOAD_BOOT` 在 always-on 域，跨芯片复位仍然是 1。**
  实测 `esptool --after hard-reset` 之后芯片仍在 stub 里；必须先清 bit2，
  否则下一次复位又进下载模式。
- C3（COM4）关终端不复位：用户实测；差异就在 P4 这条默认开启的
  DTR/RTS 到芯片复位路径上。P4 侧的行为与寄存器描述一致。


### 2026-12-07（续）：下载请求改由内核识别（DTR 脉冲 + SYNC 0xC0）

关掉 `USB_UART_CHIP_RST_DIS` 之后 esptool 的 DTR/RTS 复位也失效了。为了
保住 `esptool` 的用法，又不把“终端关闭”误当成烧写请求，内核认一对信号：

- USJ 的 `DTR_CHG` 中断记下 DTR 下降（`INT_RAW` bit13，用 1 ms tick 计时）；
- 5 s 内收到 `0xC0`（esptool SYNC 帧的第一个线上字节，在
  `plat_console_getchar` 里判）就置 `FORCE_DOWNLOAD_BOOT`（`LP_SYS+0x08`
  bit2）再置 `SYS_SW_RST`（bit1），进 ROM 下载模式。

终端关闭只有前半段（DTR 下降），不会发 `0xC0`；实测关终端、连打一串
`U`（SYNC 的载荷就是 `0x55` 连续 32 个）都不触发。

实测（UP 与 SMP 镜像）：

```text
close（DTR/RTS 仍高）→ 重开：uptime 连续（9.226 -> 11.965 s）

脚本（无 OpenOCD）：pulse + 0xC0 → write-flash → write-mem 清位
  Wrote 87952 bytes at 0x2000  / 294912 bytes at 0x80000，Hash verified
  flash ok, shell is up

普通 esptool：`--before default-reset write-flash` 也能进下载模式并写完，
  但 `--after hard-reset` 之后仍停在 stub（FORCE_DOWNLOAD_BOOT 跨复位
  存活），还要一条 `write-mem 0x50110008 0x0 0x4` 才能回到应用。
```

`FORCE_DOWNLOAD_BOOT` 的清理放在烧写侧（脚本的最后一步），是因为 ROM
下载模式不会清它，而 TinyOS 没有第二阶段 bootloader 去清（IDF 是在
bootloader 里清的）。脚本里清位之后再关串口，ROM 下载模式里 USJ 的复位
路径是开着的，这次关闭产生的复位就把应用重新拉起来。

移植到 C3/C5/C6：`CHIP_RST`（+0x4c bit2）和 `CONFIG_UPDATE`（+0x60）
的偏移在 USJ 这个 IP 上是共用的，基址按各芯片内存映射填；`FORCE_DOWNLOAD_BOOT`
的位置不同（C3/C6 在 `RTC_CNTL_OPTION1`，P4 在 `LP_SYS+0x08` bit2），
系统复位寄存器也不同。检测逻辑（DTR 下降 + 5 s 内 0xC0）可以直接复用，
只要把“置位 + 复位”做成板级的一个函数。


### 2026-12-07（续）：控制台救援——设备无法自检，宿主发 0x1C

停顿状态在设备侧不可判：主机在发 IN token（`INT_RAW` bit8
`IN_TOKEN_REC_IN_EP1`）、`SERIAL_IN_EMPTY` 也是置位，USJ 寄存器与健康时
逐字相同；主机 ACK 了被丢弃的数据（DATA toggle 失步），所以“是否真的
送达”设备看不到。检测只能由宿主做。

恢复：宿主发 `0x1C`（Ctrl-\，OUT 通道一直是好的）。内核等 DTR 变低
（宿主先关端口，最多 3 s），100 ms 后用 `PAD_PULL_OVERRIDE` 拉低 D+ 50 ms
再恢复，重新枚举；同时重新置 `USB_UART_CHIP_RST_DIS`、清掉旧连接的 TX
包。内核和任务不动。

实测（健康控制台）：u1 383.453 → 0x1C → u2 393.619，`rescue 1`，串口
约 8 s 回来，芯片没有复位。

**Windows 限制**：从*停顿*状态触发时，设备能重新枚举（`INT_RAW` 的
BUS_RESET + GET/SET_LINE_CODE 都能看到），但 usbser 会卡住（写超时）；
重开端口没用，要重启“USB 串行设备 (COM9)”（设备管理器或
`pnputil /restart-device`，管理员）。重启设备本身不复位芯片（实测
uptime 连续）。健康状态下 0x1C 的重新枚举是干净的。工具：
`scripts/esp32p4/rescue.py`。

### 2026-12-07（观察）：flash 复位后的启动时钟是 0.5x

`/proc/uptime` 在最近几次 flash 后的启动里以 0.5x 走（10.3 s 墙钟只加
5.15 s），`tick_dt` 仍是 320250，说明 mtime 在 ~160 MHz 而代码按 320 MHz
算；`HP_SYS_CLKRST.CPU_SRC_FREQ0`（`0x500E60DC`）读回 `0x640`（200 MHz）。
这和本次救援改动无关，是 flash 的 `SYS_SW_RST` 启动路径上的时钟交接
问题，单独跟踪；此前卡片上的 1x 读数是 POR 启动。救援的 uptime 连续性
结论不受影响（比较的是同一个时钟）。


### 2026-12-07（修复）：flash 后 0.5x 时钟——分频更新脉冲必须和分频值分开写

- 根因：`p4_cpu_to_320()` 把 `reg_soc_clk_div_update`（bit4）和分频值写在
  同一次 store 里。`SYS_SW_RST` 之后启动时，分频字段已经是 0（上一个应用
  设过），这次 store 不生效——回读 `c0=0`（CPU/1），实际仍是 CPLL/2 =
  160 MHz；`P4_TIMER_HZ = 320 MHz` 的换算于是变成 0.5x。
- falsification（OpenOCD，同一启动）：先写 `0x500e6004 = 0`（分频，字段本
  来就是 0），再单独写 `0x10`（只写更新位），uptime 立刻从 0.50x 变
  1.00x。字段值不是问题，是更新时序。
- 修复：分频值先写一次，再单独写一次 `c0 | bit4`。
- 实测：flash 复位后启动 rate 1.00x（u1 4.99 → u2 15.29，10.3 s 墙钟），
  `sleep 1000` = 1.095 s 墙钟；`tick_dt` 仍是 320250。
- 之前卡片上的 1x 读数是 POR 启动（分频字段是 2，字段变化 + 同一次 store
  恰好生效）；flash 复位（`SYS_SW_RST`）之后的启动是 0.5x。两条路径现在
  都走两步写。


### 2026-12-07（400 MHz）：CPLL 从 320 提到 400——先打通 ana-I2C 读，再写模拟寄存器

- 320 是 CPLL 的复位值；400 需要改 CPLL 的模拟分频（IDF
  `clk_ll_cpll_set_config`，rev >= 2：`div7_0 = 10`、`div_ref = 0`、
  `dchgp = 5`、`dcur = 3`），经 LP I2C "ANA MST"（block `0x67`，
  sub-address 2/3/6）。
- 先验证**只读**路径（在内核里，不在 OpenOCD 里）：按 IDF `regi2c_impl.c`
  的序列（`LPPERI.clk_en` bit27、`clk160m = 1`、`ANA_CONF2` bit11 选块、
  写 `I2C0_CTRL` 后读 data 域），读到 `OC_REF_DIV = 0x50`、
  `OC_DIV_7_0 = 0x08`、`OR_LOCK = 0xc7`（bit7 = 1）。用 OpenOCD 在
  halt 状态下做同样的寄存器操作读回 0xff——这条总线要由运行中的内核来
  访问。
- 写入后读回 `OC_DIV_7_0 = 0x0a`，mtime 实测 400 MHz（旧常数下 uptime
  1.25x）。改 `P4_TIMER_HZ = 400 MHz` 后：rate 1.00x、`sleep 1000`
  1.24 s（含命令往返）、`help` 1962 B、`dd` 128 KiB 写读校验一致、
  `ls` 正常。flash/MSPI 时钟不跟随 CPLL。
- `USJ_WAIT_SPINS` 16000 -> 20000（同样的约 8 ms 墙钟窗口）。
- 风险：模拟写失败会挂死，需要拔插；这次一次成功。`OR_LOCK` 在写完瞬间
  读到 0，但 mtime 已经按 400 跑，说明锁位不是可靠的判据，频率以 mtime
  实测为准。


### 2026-12-07（reboot）：P4 的 `reboot` 真正复位

- `plat_reboot()` 原来是 `for(;;)`，`reboot` 命令会挂住。现在写
  `LP_SYS+0x08` 的 `SYS_SW_RST`（bit1），ROM 重新引导
  （`rst:0x3 (SW_SYS_RESET)`），uptime 归零、文件系统保留。
- 复位前最多等 200 ms，让控制台把 "reboot: resetting..." 推出去。实测
  这行仍可能被截断（控制台按字节成包、主机读得慢），但复位本身以
  `rst:0x3` 和新的 uptime 为准；重启后 `cat /proc/uptime`、
  `/proc/cpuinfo`（400 MHz）都正常。


### 2026-12-07（accept.py）：P4 验收脚本，24/24 + 3 项 NOT RUN

- 新增 `scripts/esp32p4/accept.py`（从 C3 套件移植）：复位走 `reboot`
  （主机侧没有 DTR 复位），覆盖 boot/FS/exec/source/^C/reboot 持久化/
  `prot null`/`crash` 等 24 项。
- 3 项 **NOT RUN**：`prot rodata/heap/stack`。`plat_board_task_protect()`
  还是 bring-up 的桩（整个用户区一条 RWX TOR）。P4 的 PMP 粒度是 G=5
  （128 B），loader 又按实际大小紧排段，32 B 的 .rodata 拿不到独立的
  R-only 区间；需要把段按 128 B 对齐，或者改用 NAPOT。
- 从 C3 套件里去掉的：`piperace`/`smp -s`（IN 端点假死，§40）、
  LED/key/ADC/SPI/I2C/PWM（板级设备表未做）、csc/rvm/rcc（这个 target
  不构建脚本工具链）。
- 实测：`python scripts/esp32p4/accept.py -p COM9` → **24/24 passed**，
  3 项 NOT RUN。


### 2026-12-07（PMP split）：`prot rodata/heap/stack` 全部 trap

- 粒度实测是 **G=5（128 B）**，不是原先假设的 4 KiB：`pmpaddr` 低 5 位
  读回 0，TOR 边界必须 128 B 对齐。
- `user/user.ld` 的可写段切分由 `ALIGN(32)` 改为 `ALIGN(128)`（128 是
  32 的倍数，ARM MPU 仍满足）；否则 `wx` 只保证 32 对齐，TOR 向下取整
  会把代码段尾部切掉（旧 FS 的 `reboot` 在 `0x4ff0407e` 取指故障）。
- 失败配置（128 对齐 + 通用 entry 0..4）：`prot rodata` 通过，但
  `pmpcfg0=0x20800d00`（byte 2/3 被 ROM 锁成 `0x80`/`0x20`）、
  `pmpaddr2=pmpaddr3=0`，entry 4（栈 RW）的 TOR 下界是 0 → 栈以下整段
  RW，`prot heap`/`prot stack` 存活（25/27）。
- 复现对照：把同样的五条 TOR 规则搬到 entry 6..10（entry 5 保持 trap
  vector，2/3 不动；`pmpcfg1` 只改 byte 2/3，`pmpcfg2` 只改 byte 0..2），
  三条 `prot` 全部 `store access fault`，`accept.py` **27/27**。
- 段布局：entry 6 下界（OFF）/7 code RX/8 data RW/9 空洞（OFF）/
  10 stack RW。


### 2026-12-07（控制台停顿）：3 对 piperace 稳定复现，设备端只有重枚举能清

- 复现：`piperace 1 1`、`piperace 2 1` 完整通过；`piperace 3 1`
  （6 个子进程 + 父进程 + shell）在父进程打印第一对结果时稳定截断，
  之后 IN 不再送达。同样的数据量（`piperace -w 40`，40 KiB）没有停顿，
  所以不是输出总量或包长问题，是**并发/任务切换**下的端点状态失步。
- 停顿后的设备侧（OpenOCD halt 实测）：
  - `EP1_CONF = 0`（`SERIAL_IN_EP_DATA_FREE = 0`，`DATA_AVAIL = 0`），
    `IN_EP1_ST = 2`；INT_RAW 只有 SOF / JTAG flush，**没有
    `IN_TOKEN_REC_IN_EP1`**——主机不再对 IN 端点发 token，但 SOF 还在。
  - 发送环里还剩 85 字节，`g_usj_free_seen`/`g_usj_flush` 停止增长；
    `g_usj_recover` 每秒 +1（看门狗在跑），但重写 `WR_DONE` **清不掉**。
  - 试过 `SER_AFIFO_CONFIG` 的 IN 异步 FIFO 复位（位 0/1）＋ WR_DONE：
    状态仍是 `EP1_CONF=0`、`IN_EP1_ST=2`。
- 只有重枚举能恢复：`scripts/esp32p4/rescue.py -p COM9`（0x1C，D+ 拉低
  50 ms）一次成功，芯片没复位，任务和 uptime 都在；`^C` 之后 shell 正常。
  主机侧看不到丢的那一段输出（复位时 `usj_tx_tail = usj_tx_head`）。
- 结论：和 §40 原来的观察一致——设备侧寄存器在停顿前后没有可判据，
  且 `WR_DONE`/AFIFO 复位都无效，只有 USB 重枚举重建 data toggle。
  目前把它记为**已知限制**：验收不跑 `piperace`/`smp -s`；需要时用
  `rescue.py` 恢复。要彻底修，得在“主机为什么不发 IN token”上做
  USB 层抓包（这台板子走远程 USB 链路，优先怀疑链路/主机驱动丢 ACK）。
- 现场恢复的两种办法（都不丢 flash/文件系统）：
  1. `scripts/esp32p4/rescue.py`（0x1C，最轻，芯片不复位）；
  2. OpenOCD `reset` + `resume`（整芯片复位，core1 还在 ROM 的复位里，
     `reset` 会报 “Hart didn't leave reset”，core0 正常启动）。


### 2026-12-07（堆边界）：G=5 让 sbrk() 必须按 128 对齐

- 现象：PMP 分区生效后，`wheap` 和 `bench` 在写堆时 `store access fault`
  （故障地址正好落在 brk 向下取整到 128 的边界上）；同一个镜像在 QEMU
  rv32（TOR，无 G）上通过。`top` 之后的程序扫描也因此暴露了这两条。
- 根因：数据段是 `[wx, brk)`，P4 硬件把 `pmpaddr` 低 5 位清零，brk 不是
  128 的倍数时，最后 `brk % 128` 字节落在 entry 之外。`wheap` 的
  `malloc(12 KiB)` 把 brk 推到 `...8040`，从 `...8000` 起的写就故障。
- 修复：新增 `plat_sbrk_grain()`（kernel/plat/memprot.h；弱默认 0，
  P4 返回 128）。`process_sbrk()` 把新 brk **向上**取整到该粒度，保持
  `[wx, brk)` 精确。不能反过来把 PMP 上界向上取整——那会把 brk 之后最多
  127 字节也映射成可写，`prot heap`（写 `brk+64`）就会重新“存活”。
- 实测（P4，COM9）：`wheap: 12 KiB declared, 12 KiB taken, pattern intact`；
  `bench` 三个 phase 全部 `done`；`prot heap` 仍在 `0x4ff05040`
  （brk+64）`store access fault`；`prot rodata/stack/null` 不变。
- 验收加了两条：`wheap` 和 `bench`（33 项）。



### 2026-12-07（续）：中途关端口不是停顿的原因

- 用 `piperace -w 2000`/`-w 4000` 在输出中途关闭端口、2 s 后重开，
  3/3 次 `echo alive` 都正常，uptime 连续；说明单纯“关端口”不会留下
  §40 的 IN 端点停顿。
- 试过“DTR 变低且有排队字节 → 自动 D+ 重枚举”：实测关闭时发送环往往
  已经排空（主机的 CDC 驱动会先收进自己的缓冲），条件不成立；加上自动
  重枚举有误触发和驱动重连风险，已回退，只保留 0x1C 手动救援。
- 因此 §40 的停顿仍按“主机不再发 IN token”处理，验收不跑 ≥3 对的
  `piperace`；需要时报 `rescue 1`（`cat /proc/console` 可看计数）。


### 2026-12-07（SMP 镜像）：PMP/sbrk 在两核上同样成立

- `esp32p4-smp`（`TOS_MAX_CPUS=2`）刷入同一块板，`/proc/cpuinfo` 两个
  processor 都是 400 MHz，`cpus 2`；`smp` 两个 worker 分别落在 cpu1/cpu0
  （约 52k blocks / 800 ms）；`smpbench` single 96 ms、dual 105+105 ms
  （wall 105，1.82x）。
- `scripts/esp32p4/accept.py` 在 SMP 镜像上 **34/34**，与单核一致；
  `reboot`（`SYS_SW_RST`）之后 core1 能重新起来，`cpus 2`、`smp` 都正常。
- 结论：PMP entry 6..10 的板级钩子和 `plat_sbrk_grain()=128` 没有单核
  假设；每个 hart 各自编程自己的 PMP。



### 2026-12-07（停顿的真正形态）：不是 wait 丢唤醒，是中断一起停了

- 用 JTAG dump 进程/线程表确认：`piperace 3 1` 停顿后 **7 个 piperace
  进程全部退出并被回收**，shell 线程在 `ST_WAIT_INPUT`（在提示符上等
  输入），不是卡在 `wait()`。`g_wait_block/wake/push/take` 为 3/3/4/4，
  每个退出码都送达了；此前“shell 卡在 wait”的判断不成立。
- 停顿的全貌：定时器 tick 停在停顿那一刻（`tick_count` 多次读取不变），
  同时 USB 的 IN/OUT 都不再服务；主机写超时、读不到提示符。也就是说
  **中断一起停了**，控制台只是受害者。`perf` 上的表现和 §39 的
  “ROM 调用后 tick 消失”同类。
- 这解释了为什么补救时好时坏：`usj_rescue_poll` 在定时器 tick 里跑，
  0x1C 救援和自动救援都依赖 tick；tick 停了就都不会执行（本次自动救援
  计数一直为 0）。
- 试过的自动救援（IN fifo 2 s 不 free → 自动 D+ 重枚举）已回退：它在
  tick 活着的停顿里能触发（`rescue` 计数 +1、`EP1_CONF` 回到 0x2），
  但 tick 一停就永远不会到 2 s，不能当修复。
- 下一步应直接查“谁清掉了中断”：CLIC line 7（timer）和 line 21（USB）
  的使能、`mtimecmp` 是否被写成很远的值、以及 `p4_timer_reready()`
  只恢复 line 7 而 USB line 只在 `plat_init` 里写一次。修复方向：
  ROM 调用返回后同时重写两条 line，并把 `mtimecmp` 钳在
  `g_tick_last + reload` 附近，防止一次坏读把下一 tick 推到很远。
- 现场恢复仍以 JTAG `reset` + `resume` 为准（0x1C 仅在 tick 活着时可用）。


### 2026-12-08（停顿排查，负结果）：CLIC/mtimecmp 的重武装都没修好

在 `piperace 3 1` 上逐项试过，均在原始位置复现同样的停顿，
所以下面这些**不是**根因（改动已回退，树保持干净）：

- `p4_timer_reready()` 同时重写 CLIC line 7（timer）和 line 21（USB）：
  让 tick 与 USB 两条线一起恢复，仍然停顿。
- 在 `p4_timer_reready()` 里重写 `mclicbase`（CSR 0x3a0，CLIC_BASE）：
  假设 ROM 的保存/恢复带回了 0，仍然停顿。
- 把 `mtimecmp` 钳在 `g_tick_last + reload` 附近（>1 s 的读视为坏读）：
  防止一次坏读把下一 tick 推远，仍然停顿。
- 在定时器 handler 里每个 tick 重写 USB line（line 21）：仍然停顿。
- 自动 D+ 重枚举（IN fifo 2 s 不 free）：tick 死了就永远到不了 2 s，
  回退。

调试过程中还确认了一个读数的坑：OpenOCD 读 `tick_count` 可能读到
D-cache 里的旧值（CPU 写的是 cache，调试总线读的是 DRAM），所以
“tick 冻住”的读数不能单独当证据；`resume` 后数字跳变不一定说明
中断恢复。下一次要拿一个**不经 D-cache** 的心跳（LP_AON scratch 或
SYSTIMER 计数）来判定。

下一步（二选一，倾向 1）：

1. **把 tick 换到 SYSTIMER**。P4 的 machine timer（CLINT/mtime）已经
   在 §39/§40 里反复出问题，而 `SYSTIMER`（16 MHz 固定时钟，自己的
   比较器和中断）是 IDF 在 P4 上实际使用的定时源，不依赖 CPU 时钟分频，
   也不走 CLIC 的 machine-timer 那条线。板级已有 `p4_systimer_reg.h`。
2. 继续在 machine timer 上做非缓存心跳 + `g_diag` 采样（USB ISR 里已有
   现成的 mtime/mtimecmp/CLIC 采样数组），先确定 tick 到底停在哪一步。

在此之前，`piperace` 仍不进验收；现场恢复用 JTAG `reset` + `resume`。


### 2026-12-08（tick 换到 SYSTIMER）：时间基准不再依赖 machine timer

- 背景：machine timer（CLINT/mtime）在 §39/§40 和 `piperace 3 1` 的停顿里
  反复停止，`mtimecmp` 的各种重武装都没救回来。P4 上 IDF 用的是
  **SYSTIMER**（XTAL 时钟、独立比较器和中断），本轮把 tick 换过去。
- 实现（`board/esp32p4-generic/platform.c`）：
  - `SYST_BASE=0x500E2000`，unit0 52 位计数；target0/1 两个比较器；
    `SYST_CONF` 打开 CLK_EN/UNIT0/TARGET0。
  - 两个必须的硬件细节：`UNIT0_VALUE` 是**快照**，读之前要写
    `UNIT0_OP.UPDATE`(bit30) 并等 `VALUE_VALID`(bit29)，否则永远读 0；
    写完 target 必须写 `COMP0_LOAD`/`COMP1_LOAD`，否则比较器永不触发。
  - 时钟不写死：用 mtime（400 MHz，1 ms = 400000）校准 1 ms 内的
    systimer 增量，实测 **40 MHz**，`tick_reload = hz/1000 = 40000`。
  - 中断源：target0=源 53、target1=源 54；映射到 **line 22**（外部源映射
    到 line 7 在本 CLIC 上不投递），`plat_irq_is_tick()` 认 22。
  - SMP：hart0 用 target0/源 53，hart1 用 target1/源 54 + core1 的 INTMTX
    （`0x500D6800`）。
  - 停掉 machine timer：`mtimecmp` 写成全 1，避免同一个 cause 7 双源。
  - `p4_timer_reready()` 改成重写 line 22 + USB line 21 + 重装 target；
    mtime 只留作延时/诊断的时间基准。
- 实测（P4，COM9）：
  - `sleep 1000` = **1.021 s** 墙钟（旧 machine timer 也准，但会停）。
  - `accept.py` **34/34**，单核与 SMP 镜像都过；`smp` 两 worker 各
    ~53k blocks/800 ms；`reboot` 后 core1 正常。
- `piperace 3 1` **仍然停顿**，但现在能定性：停顿后 SYSTIMER 的
  `INT_RAW` 对应位是 **1（pending）**，hart 在 idle、`mstatus.MIE=1`，
  却再也不进陷阱。也就是说**定时源和计数都正常，丢的是 CLIC 的投递**。
  在 idle 里重写 line（`plat_flash_park_poll`）无效、只失效 ICACHE_0
  也无效，两者已回退。
- 下一步：查 CLIC 的 line 使能在 exec 负载下为什么丢失/不投递（与
  ROM cache/flash 路径相关），而不是继续换定时源。


### 2026-12-08（CLIC 排查，续）：阈值正常、CPU 看不到 pending、tick 并非总是死的

这一轮把 `piperace 3 1` 停顿继续往下拆，结论和新的证据：

- **mintthresh=15 是正常值**，不是停顿的原因：健康时内核自己的 tick handler
  读到的就是 15（曾经怀疑是 ROM 抬高了阈值）。写 `csrw 0x347,0` 后样本仍
  是 15（写不生效或被立刻恢复），相关改动已回退。
- 在 idle 循环里临时做采样（并临时去掉 `wfi` 让它连续跑）：
  - 停顿后内核读到的 line word = `0x1fc00100`（ie=1，ip=0）；
  - 内核读到的 `SYSTIMER INT_RAW` = **0**，而 JTAG 读同一地址 = **1**，
    且 target（`0x05A6A801`）早已在 counter（`0x33F1…`）之后；
  - 用“raw=1 时把 `0xDEAD0001` 写进 TARGET0_LO”的探针验证：idle 里从未
    触发——CPU 侧确实一直没看到 pending。
  - 也就是说 pending 在硬件侧存在，但 CPU 的 MMIO 视图看不到/收不到；这
    可能是该外设窗口的 cache/PMA 属性，或 CLIC 的输入没有反映到 CPU。
- 另一次停顿的 PC 落在 `plat_console_tx_room`（tick 的 echo 路径）且
  `mstatus.MIE=0`，说明**tick 并非每次都被停掉**；有一类停顿是 tick 还在
  跑、死的是 USB 那条线（控制台）。之前“tick 全死”的判断不能一概而论。
- 以下都试过、都无效，已回退：line word 读-改-写保留 ip、line 改电平触发
  （attr 0x80）、idle 里重写 line、只失效 ICACHE_0、清 mintthresh、
  machine timer 与 SYSTIMER 互换。
- 共同点：某个 pending 源没有被投递到 CPU（CLIC 或其 MMIO 视图），USB 线
  和控制台随之一起停。继续追这条硬件路径的收益在变低。

下一步（不依赖这条投递）：

1. **控制台 TX 改为 tick 里轮询**：SYSTIMER handler 里调用 `usj_tx_drain()`，
   USB line 死了也能把 TX 环排空（旧 machine timer 时代不敢在 tick 里碰
   fifo，SYSTIMER 没有这个问题）。
2. **轮询兜底 tick**：在 idle 和 trap 边界检查 SYSTIMER target 是否已过，
   过了就手工跑一次 tick 记账（`tick_count`、`process_tick`）。这样即使
   CLIC 投递丢失，时间、sleep 唤醒和控制台仍然活着，丢失的只是抢占延迟。
3. 之后再回头查 cache/PMA 对该外设窗口的属性（为什么 CPU 读 raw 是 0）。


### 2026-12-08（轮询 idle + 自动重枚举）：停顿后设备自己重连

- 先定位到一个关键事实：停顿后 CPU 连续 6 次采样都停在 `plat_cpu_idle`
  的 **wfi** 之后。也就是说 idle 循环本身在跑，但一进 `wfi` 就再也不醒；
  之前“在 idle 里轮询兜底”的方案每次进 idle 只执行一次，被 wfi 挡在
  后面，所以无效。
- 改动：
  - 新增 `plat_idle_spin()`（`kernel/plat/tasks.h`，弱默认 0）；P4 返回 1，
    idle 不再 `wfi`，持续轮询。
  - P4 的 `plat_flash_park_poll()`（idle 循环里调用）：排空 USB TX 环、
    清 USB latch（否则主机下一个包会被 NAK）、`process_console_kick()`
    唤醒控制台读者。
  - 同一个钩子里做**自动重枚举**：IN fifo 连续 2 s 不 free 就拉低 D+ 50 ms
    再恢复（不再依赖 tick）。主机看到一次断开/重连。
- 实测（P4，COM9）：
  - `piperace 3 1` 停顿后 `g_usj_rescue_n=1`、`EP1_CONF` 回到 `0x2`
    （设备侧确实恢复），说明自动重枚举从轮询里执行成功；
  - 正常路径 `accept.py` **34/34**；`reboot`、文件系统、SMP 镜像都不受影响。
- 代价与限制：
  - P4 的 idle 变成自旋（一直占 CPU），功耗会高；后续可以改成“target
    已过期才自旋，否则 wfi”。
  - 终端如果暂停读数 >2 s 且有输出挂着，会触发重枚举（端口会断一次）。
  - Windows 的 usbser 在设备主动重枚举后仍可能卡住，需要重启“USB 串行
    设备”或拔插一次；设备侧不再需要 JTAG/rescue.py 才能恢复。
- 测试环境备注：本机 `soak.py --targets rv32` 这一轮报 `0/1`，但 smoke
  本身打印 `SMOKE TEST OK`，失败在“命令没回提示符/free 报告解析”。把
  本改动 stash 掉、用基线重跑 rv32 soak，结果**完全相同**，与本改动无关，
  按规则记在这里而不是隐藏。


### 2026-12-08（USJ 端点卡死）：寄存器级复位全部无效，只能重枚举

在 `piperace 3 1` 的停顿状态下（`EP1_CONF=0`、`SERIAL_IN_EP_DATA_FREE=0`、
`IN_EP1_STATE=2`），用 JTAG 逐个试了设备侧的复位/电源位，**全部无效**：

- `MEM_CONF`：`USB_MEM_PD=1` 掉电、再 `USB_MEM_CLK_EN=1` 上电 ——
  `EP1_CONF` 仍是 0；
- `SER_AFIFO_CONFIG` 的 IN 异步 FIFO 复位（WR/RD，位 0/1）—— 仍是 0；
- `INT_CLR` 全清 + `WR_DONE` —— 仍是 0（状态从 1 变成 2）；
- 之前还试过：写一个字节再 `WR_DONE`、AFIFO 0xF、清 `INT_RAW` —— 均无效。

结论：USJ 的 IN 端点状态机/data toggle 只能由 **USB 重枚举**（D+ 断开再
恢复）或主机发 ClearFeature 复位；设备侧没有寄存器能解开。软件能做的只有
重枚举，主机侧必须重开端口（Windows 有时还要重启 USB 串行设备或拔插）。
最可靠的现场恢复仍是 JTAG `reset` + `resume`（或拔插）。

这条与“CPU 看不到 pending”是同一层：USB 设备核在停顿后进入主机不再轮询
的状态，设备侧无法自愈，只能重建连接。


### 2026-12-08（TIMG0 实验）：有希望但不稳定；`--openocd` 可免拔插恢复

- 把 tick 源换成 TIMG0 T0（APB/100，alarm 比较，源 46 → line 22），
  同时关掉 SYSTIMER 的中断使能。
- 结果**不稳定**：
  - 未校准版本（alarm=1000，实测约 700 Hz）下 `piperace 3 1` **连续两次
    完整通过**（`piperace: ok`），`echo` 正常；
  - 校准到 1 kHz 后（无论是否在 tick 里排 TX）第一次就停顿。
  - 因此“换 TIMG0 就能解决”**还不能确认**，可能是 tick 频率/时序敏感，
    也可能只是两次运气。需要固定频率、每种配置多次重复统计才能下结论。
- 实验过程中板子有一次在启动阶段失去响应（串口和 `--openocd` 之外的
  握手都不行；怀疑是 TIMG 校准得到极小 reload 造成中断风暴）。
- 重要收获：**`flash.py --openocd PATH` 可以在无人在现场、不能拔插时恢复
  板子**——它会用 JTAG 写镜像并 reset/resume。这次就是靠它把已提交镜像
  写回、板子恢复；随后 `accept.py` **34/34**。
- 实验改动已回退，HEAD 仍是 `509214e`（SYSTIMER tick + tick 排 TX）。


### 2026-12-08（TIMG0 周期模式复测）：仍然停顿，定时源不是决定因素

- 按 C3 的写法（APB/div、周期模式：alarm=reload、`T0LOAD=1`、用 mtime
  校准 reload）重做 TIMG0 T0：`sleep 1000` = 1.437 s（`/proc/uptime`
  rate 0.80×），`piperace 3 1` **第一次就停顿**。
- 之前未校准版（alarm=1000，~700 Hz）连过两次，现在看是**时序运气**：
  周期模式同样会停，所以“换 TIMG0 就解决”不成立。
- C3 的对照也要注意：C3 的验收控制台是 **UART0（CH343）**，它的
  USB-Serial/JTAG 并没有被 piperace 覆盖；C3 用 TIMG0 且 piperace 通过，
  只能说明 UART0 + TIMG0 的组合没问题，不能说明 USJ 没问题。
- 已恢复 HEAD（`509214e`，SYSTIMER tick + tick 排 TX），实测 uptime
  rate 0.99×。


### 2026-12-12（USBPcap 定性 piperace 3 1 停顿）：主机 URB 挂起，非设备停止发 IN

管理员终端跑 `scripts/esp32p4/usbcap_run.py COM35`，同时抓 USBPcap1~4，
`piperace 3 1` 复现停顿，8 s 后发 CR，再 2 s 停抓。P4 在 **hub2**
（其余 hub：1/4 open failed，3 只有 pcap 头）。解析脚本
`scripts/esp32p4/usbcap_parse.py`，原始 pcap `build/diag/p4-piperace-hub2.pcap`（68 包）。

时间线（相对抓包起点，ep 0x81 = CDC bulk IN，0x01 = bulk OUT）：

```text
3.7596  SUB  ep=0x01 dlen=14  'piperace 3 1\r\n'        -> CMP OK
3.7598~3.8257  IN 一字节一包连续完成（回显 + spawn + 'p0: sent 1 KiB, '）
3.825668  SUB  ep=0x81 dlen=0   OK       <-- 最后一个 IN URB
11.7639   SUB  ep=0x01 dlen=1   '\r'     -> CMP OK        （CR 到了设备）
14.7726   CMP  ep=0x81 dlen=0   CANCELLED(0xc0010000)     <-- 3.8257 那个 IN 11.9 s 后才结束
```

结论（主机侧，URB 层）：

1. **主机并没有停止发 IN**：3.8257 提交的那个 IN URB 一直 pending 到
   14.77 s 被脚本终止时才 CANCELLED。usbser 一次只挂一个 IN URB，
   它没完成就不会提交下一个——这是"URB 挂起"，不是"主机不再 poll"。
2. **设备确实没有完成这个 IN**：停顿前每个 IN SUB 都在 <15 ms 内 CMP；
   停顿后那一个永远不 CMP。OUT（CR）始终 SUB/CMP 正常，与 §40 记录的
   "OUT 一直通"一致。
3. **CR 没能解开**（这次 after CR 无输出）：与早期"补 CR 能吐出 p1/p2/ok"
   的观察不同，可能因为这次是干净 HEAD（自动重枚举开启），CR 到达后
   设备侧 EP1_CONF 已 wedged。两种结果都指向同一处：IN 数据通路单向卡死。
4. **toggle 层面**：USBPcap 抓的是 URB submit/complete，看不到总线 DATA0/DATA1
   PID，无法直接证实 toggle 失步；但"IN URB pending 不被完成、OUT 正常、
   只有重枚举能恢复"与 §40 的历史判断一致。要铁证到 toggle 位需 USB 分析仪。

配套实验（本次已做并回撤，均无效，见当日 memory）：
- `syst_read64` 探针：3 s 调用 +3088、spin_max=2、timeout=0 → 排除其卡死。
- tick 发 ZLP（free 时）：wedge 时 EP1_CONF=0，一步没发（g_usj_zlp=0）。
- tick 检测 EP1_CONF=0 清 latch + WR_DONE 重 commit：触发 1 次，
  EP1_CONF 仍 0，端点未恢复 → 再证 WR_DONE 救不回失步状态。

至此软件侧手段（tick 源、CLIC 重武装、FIFO 复位、包长、ZLP、重 commit、
自动重枚举）已穷尽，问题定位在主机 usbser / USJ IN 数据通路的交互层面，
需要 USB 分析仪或 Espressif 支持才能进一步定性。


### 2026-12-12（C3 的 USJ 第一次吃 piperace 负载）：30/30 通过，P4 的停顿在 C3 上不复现

先说这次为什么算新数据：C3 的验收控制台一直是 **UART0（CH343）**，
`HISTORY.md` 里记着"C3 的原生 USB（USJ）在主机侧没验过"，12-08 那条也写明
"C3 的 USB-Serial/JTAG 并没有被 piperace 覆盖"。所以 §40 的判据到今天才第一次
搬到 C3 的 USJ 上。

现场：C3 原生 USB = `VID_303A&PID_1001`，Windows 侧 COM10（CDC）+ 一个
`USB JTAG/serial debug unit`（就是那块板的"双接口"）。`cat /proc/dev`：

```text
board: ESP32-C3 core (CH340K)
uart0    uart  pin 21  tx21 rx20 115200 [CH340K USB-serial]
usb0     usb   -       cdc console [native USB-Serial/JTAG]
```

`uptime` 报 `tick=1000 Hz cpus=1`，**单核**，这是后面分析的关键混杂因素。
踩坑一条：打开 COM10 会复位芯片（`uptime` 从 0.9 s 起算），和 COM9 那条
"开端口即复位"同一个原因（DTR/RTS 序列）；脚本里要一次开到底，别反复开关。

结果（全部走 USJ 控制台，不经 CH340K）：

| 命令 | 次数 | 结果 | 用时 |
|---|---|---|---|
| `piperace 3 1` | 20 | 全部 `piperace: ok` | 0.11 s 每次 |
| `piperace 4 32` | 10 | `ok`（p3 因进程表满 exec 失败，与端点无关） | 0.16 s 每次 |
| `piperace 3 64`（192 KiB） | 2 | `ok`，1163 KiB/s | 0.165 s |
| `bench` | 1 | `done`，`a2-byte ticks=19 sum=249` | 0.06 s |

30 次里没有一次出现"IN 不再完成"：每次结束后发 CR 都立刻回 `tos>`，
没有任何一次需要 `rescue`/拔插。对比 P4 **同一条 `piperace 3 1` 稳定截断**。

两版驱动的 IN 提交路径其实同构（都是"填 EP1 直到 `SERIAL_IN_EP_DATA_FREE`
清零 → 写 `WR_DONE`"，ring 都是 1 KiB），差别只有两处：

1. **单包长度**：C3 提交满 64 B（`USJ_PACKET`），P4 是 63 B——而 63 B 正是
   12-06 为了绕开"满包被主机缓存到短包到来"的 8 s 停顿才改的。C3 用满包
   却从不卡，说明"满包"本身在 C3 的 IP 上不是致命条件。
2. **核数**：C3 单核，P4 双核 SMP；§40 记录的触发条件是"并发/任务切换下
   失步"。P4 的 drain 虽然只在 CPU0 跑且关中断，但生产者来自两个核。

所以结论要按混杂因素收窄：**这否掉的是"C3 的 USJ 在同样命令下也会卡"，
不能反推"P4 是 USJ IP 缺陷"或"驱动没问题"。** 要让这条负面结果有分量，
下一步该做的是把 C3 的负载加上并发（`piperace 1 8 &` 多开）凑够核间争用，
或者干脆在 P4 上把 `piperace 3 1` 改成单核绑核再跑一次——若绑单核后 P4 也
不卡，那 §40 的"并发失步"就被坐实，剩下的才是 IP/主机侧的事。

顺带建议（未改动代码）：C3 的验收目前完全没覆盖 USJ 控制台，
`piperace 3 1` ×3 可以在 USJ 上作为一条回归项加进 `scripts/esp-c3/accept.py`，
成本 0.3 s，能守住"USJ 控制台退化"这一类回归。

### P4 USJ wedge：寄存器级现场与 UART0 旁路（12-13 凌晨）

在 `3e98712` 的 P4 板上用 `piperace 3 1` 再次命中 wedge，这次两侧都有现场。

**wedge 前后（同一块板，COM35 走 USJ）**

| 观察点 | 正常 | wedge 后 |
|---|---|---|
| `piperace 3 1` | 3 对全部 `verified 1 KiB` | 前 2 对完成，第 3 对无声 |
| `EP1_CONF` | `0x2`（DATA_FREE=1） | **`0x0`**（DATA_FREE/OUT_DATA_AVAIL/WR_DONE 全 0） |
| `INT_RAW` / `INT_ST` | `0x3` / `0x0` | `0x3` / `0x0`（IN_EMPTY 挂着但不使能） |
| 主机侧 CR | 回 `tos> ` | `Write timeout`（字节进不去） |
| UART (GPIO37) 旁路 | 有输出 | **也静默** |

**新结论：OUT 方向一起死，且主机侧救不回来。** USJ 的 IN/OUT 共用一个 FIFO，
TX 侧占满不放时 OUT 收不进数据，所以 `rescue.py` 的 0x1C 根本送不到设备；
管理员权限下 `CM_Disable/Enable/Reenumerate` 曾成功恢复一次（芯片不复位、
`uptime` 继续），第二次同样操作失效。

**恢复路径（实测）**：物理断电，或 JTAG `reset run`
（`openocd -f board/esp32p4-builtin.cfg -c "init" -c "reset run" -c "shutdown"`）。
后者已验证可让板子重新启动到 `tos> `，不需要拔线。

**重要反例**：命中的这次 `uptime` 报的是 `cpus=1`（core1 未上线），
也就是说 **`piperace 3 1` 在单核运行下同样能把 USJ 打进 wedge**。
§40 里"双核并发失步"不再是必要条件，绑单核实验的预期结论要重新写。

**可诊断性缺陷（待修）**：wedge 之后连 UART 旁路也静默，因为 USJ 镜像是在
`out_lock` 持有期间写的，TX 一死就把整个控制台锁住，"卡死瞬间内核在说什么"
永远看不到。修法：USJ 输出只做"有 room 才写、没 room 就丢"，绝不在锁内等待。

**UART0 旁路的已知坑**

1. 波特率全程 **115200 有效**（`CLKDIV=347`，低 12 位），升频到 CPU 400 后不变；
   曾误判为 "230400/460800"，实测 `printable=1.00` 仍在 115200。
2. 开机那几行 `p4 clk:/p4 timer:/p4 core1:` 看起来像乱码，实为**两核同时写
   同一 FIFO、按字节交错**（字节全部可打印），不是速率问题。
3. UART 镜像若做成 best-effort（FIFO 满即丢），开机突发输出会丢行；抓完整
   开机日志需要 128 深 FIFO 里留余量或有界等待。
4. `GPIO37=TX`、`GPIO38=RX`，只发不收即可；37/38 短接与 USJ 无关。

**另一条与 USJ 无关的观察（需单独跟）**：期间两次看到内核停在
`0x4ffa6818`（`j .`），前一条调用是打印
`"\ninit process exited with code %d - shutting down\n"`
（`kernel/process.c:3930`）——即 `/bin/sh` 作为 init 启动后退出，内核转入
`plat_shutdown()` 死等。同一镜像另一次启动却能正常出 `tos> `，故这是
**启动期不稳定**，与 §40 的端点失步不是同一件事，值得单列跟踪。

复现用的诊断镜像只在 `D:\projects\TinyOS-good` 工作树里（`3e98712` +
`INITDBG` 打印 + UART0 主控制台），用户工作树未改动。

## 42. P4：`EP1_CONF=0` 是"主机没在读"，不是端点卡死（2026-12-13，修正 §40）

**这一节修正 §40 的定性。** 之前把 `EP1_CONF=0`（`DATA_FREE=0`）当作"USJ IN
端点失步"，并据此认为整机停摆。用固件侧快照（`g_tw`）实测后，这个因果链
**是反的**：端点给不出空间有两种完全不同的原因，而 §40 只记了其中一种。

### 42.1 测量手段：把寄存器采样进 RAM，再用 JTAG 读 RAM

调试通道读不到 CLINT：**正常运行**时用 JTAG 读 `mtime`(`0x2000BFF8`) 也返回
0（两次校验），而读 SRAM 正常。所以改成**固件自己采样、写进 RAM**，死机后
用 JTAG 读那 9 个槽（`g_tw`，地址由信标每秒以 `T <addr>` 上报，因为 ELF 是
stripped 的、每次构建会移位）：

```
slot0-3  exec 的 cache 路径：写回前 / 写回后 / 失效后 / 重武装后
slot4    最后一次送达的 tick
slot5    selfheal 认定"真的错过了"的那一刻
slot6    每次通过 idle 的状态（即将 wfi 的那一瞬）
slot7    idle 通过计数 + mtime（读两次即可判断 CPU 是否还在转）
slot8    每次进入 tick 处理：hart 号 / 优先级 / tick_count / 两 hart 计数
```

每槽 6 字：`tag, mtime_lo, mtimecmp_lo, CLIC line7, mstatus, mie`。

### 42.2 结论：`piperace 3 1` 期间内核与 shell 都活着

`piperace 3 1` 之后两个通道都静默，但 JTAG 读 slot7/slot8（间隔 3 s）：

```
idle passes : 37551 -> 40725   (+3174)
tick_count  : 37767 -> 40977   (+3210)
hart ticks  : 37545 -> 40719
```

**tick 与 idle 都在正常推进，mtime 在走**，CPU 不在 `wfi` 里睡死，也不是
`mie` 被清（此前的"`mie=0`"结论作废：这个寄存器在本芯片 CLIC 模式下**读回
恒为 0**，用 JTAG 写 `0x80` 后立刻读回仍是 0，而机器会复活，说明读值不可信）。
静默的只有**控制台输出**，因为此时没有任何任务在写；`ps` 显示只剩 `sh`，
`uptime` 连续增长未复位——`piperace` 已经跑完退出，只是它的尾部输出丢了。

### 42.3 `EP1_CONF=0` 的真实含义

刚开机、**没有人打开 COM35** 时读信标：

```
W 00001f40 00000000 0000c20a 00002004 ...    EP1_CONF=0 而机器完全正常
```

设备把 banner 写进 FIFO 后主机没来取，`DATA_FREE` 就一直不置位。所以
`EP1_CONF=0` + `OUT` 写超时 = **主机侧没在读 IN**（或读的 URB 卡住），
`socket` 层面的"端点失步"只是它的一个特例。§40 里那几次现场，事后看都
符合"没有读者"，而不是 IP 缺陷。

### 42.4 exec 的 cache 例程没有打掉中断（本次数据）

```
slot0 E0  mtime=...  cmp 领先 997.61 ms  clic7=1fc00100  mstatus=00000080
slot3 E3  mtime=...  cmp 领先 999.91 ms  clic7=1fc00100  mstatus=00000080
slot4 A0  最后一次 tick：cmp 落后 258 counts (0.65 ms)  clic7=1fc00101
```

exec 前后 `CLIC line7` 与 `mstatus` 都没变化，而 slot3 之后仍有 tick 送达
（slot4，晚 364 ms）——所以 §38/§40 里"cache 例程把中断源打掉"在这块板上
**没有复现**。

### 42.5 顺手修掉的两个自身缺陷

1. `p4_timer_selfheal()` 原来以 `mie.MTIE` 判据，而 `mie` 恒读 0，导致**每次
   通过 idle 都重写 comparator**，把到期时间一直往后推——正是它自己在饿死
   tick。改为按"比较器真的过期 ≥2 个 reload"判断，并且**必须用有符号比较**
   （无符号时"比较器在未来"会回绕成"过期 4 s"，同样每 pass 触发）。
   修正后健康状态下 slot5 为空、`selfheal` 计数不再增长。
2. `usj_putc` 早就是丢弃式，不会举锁；但**控制台救援只能由主机发 0x1C 触发**，
   而 FIFO 满时那个字节进不来——死锁。已在 tick 里加 IN 看门狗：环里有数据
   且 FIFO 连续 300 ms 不动就重跑救援握手，4 s 退避。

### 42.6 仍未解释的部分（下一轮）

同一镜像里 `piperace 3 1` 有时**控制台静默 40 s+ 后自行恢复**，有时正常返回。
两条通道同时静默而信标（tick 直写 UART，不过 console）继续，指向 `out_lock`
被某个**阻塞**的任务长期占着。下一步是在 `console.c` 里导出
`out_lock` 持有者 pid 与 `g_out_lock_held`，由 tick 采样进 slot7 后两位，
即可直接指名。

## 43. P4：入口跳 0 是"复位后 strap 采样不可靠"，不是镜像（2026-12-13）

### 43.1 现象与误判

同一镜像（`3490ea7` 与 `3e98712` 都出现过）在复位后加载到第一段就崩：

```
rst:0x3 (SW_SYS_RESET),boot:0x8 / 0xb (SPI_FAST_FLASH_BOOT)
load:0x4ff90000,len:0x13abc        <- 只到第一段
Guru Meditation Error: Core 0 panic'ed (Instruction access fault)
PC : 0x00000000  MTVAL : 0x00000000  MCAUSE : 0x38000001  SP : 0x4ffbce00
```

`SP=0x4ffbce00` 是 **ROM 的栈**（同一地址上就是 ROM 的装载记录
`entry / len`），而内核栈顶是 `0x4ffb1cd0`（`_start` 的 `auipc sp` 直接可读）。
所以崩在应用第一条指令之前——**`_start` 那 11 条指令根本没执行**，
UART0 补丁、heap、`max_procs` 全都不可能是原因（此前对 `3e98712`、
`3490ea7+UART0` 的"源码有问题"结论全部作废）。

另一次 dump 直接暴露了机制：

```
Core 0 panic'ed (Store/AMO access fault)
PC : 0x4fc193e8   A4 : 0x5008d000   MTVAL : 0x05008c14
```

ROM 的 flash/SPI 初始化拿到的**外设基址是错的**，而它来自 strap 引脚。

### 43.2 复位方式决定成败（实测）

| 复位方式 | strap | 结果 |
|---|---|---|
| 物理拔插上电（真 POR） | `0x308` / `0x30b` | 一次成功，连跑数分钟 |
| openocd `reset run` | `0x8` / `0xb` | 必坏：跳 0 或总线异常 |
| CH343 `RTS→EN` 硬复位 | `0xb` | 同样坏 |

结论：**这块板子的 strap 采样只在上电时可靠**。所有"成功率"统计只要用了
`reset run` 就是在测 openocd 的复位，不是镜像。以后刷完必须真上电一次。

> **2026-12-13 更正（见 §45.3）**：本表结论已被实测推翻。同一颗芯片以
> `boot:0xb (SPI_FAST_FLASH_BOOT)`——正是表里判为"必坏"的那个值——完整加载
> 并跑到 shell。`0x8/0xb` 与 `0x308/0x30b` 不是成败判据；§43.1 的"入口跳 0"
> 另有原因，至今未定。**不要再拿这张表解释 P4 的启动失败。**

附带：`LP_SYS_SYS_CTRL(0x50110008)` 的 bit2 会被 esptool 的 USB-JTAG 复位
路径置位，置位后下次启动进 `wait usb download` 或同样跳 0。写回时必须
清 bit2，而不是"原样恢复读到的值"（`build/diag/flash_clean.py`）。

### 43.3 UART0 的角色：primary，不是 tap

第一版补丁把 UART0 做成 **secondary**，结果必然失效：
`console_sink_putc()` 是"先写 primary、再写 secondary"，primary 走
`usj_putc` 之后 USJ 一旦不排空，primary 这一侧就把字节吃掉/堵住，
UART0 一个字节也拿不到。实测就是**输入能回显、输出全消失**。

正确接法（已改，见 `board/esp32p4-generic/platform.c`）：

- `primary`   = UART0（GPIO37）：128 字节硬件 FIFO、有界等待、满了丢字节
- `secondary` = USB-Serial/JTAG：best effort，环满即丢（有计数）
- `plat_console_tx_room()` 改为按 UART0 `TX_COUNT` 回报，否则 USJ 一卡住
  连行编辑器的回显节奏都会停
- `plat_console_can_take()` 恒返回 1：把"CDC 的 fifo 死了"变成"丢字节"，
  不再变成"整块板子静默"

> **2026-12-13 更正**：这段的"已改"指的是 `D:\projects\TinyOS-good` 那棵诊断树
> （`3e98712` + INITDBG + UART0 主控制台），**用户工作树里从来没有过 UART0 代码**
> （`git log -S"UART0" -- board/esp32p4-generic/platform.c` 为空，`platform.c` 里
> 一个 `UART0_BASE` 都没有）。板上跑的镜像一直只有 USJ 控制台，所以"UART0 也静默"
> 这类结论在用户树上是不可复现的。用户树的 UART0-only 版本是 12-13 才落的，
> 见 §44 末尾"12-13 二次尝试"。

### 43.4 当前仍卡住的地方

改完之后两个口**完全同步**（同一份启动日志，USJ 4543 B / UART0 4544 B），
但 shell 进入"只回显不执行"：发 `ps`/`uptime`/`echo`，两个口都只出现回显，
没有命令输出、也没有新的 `tos>` 提示符。回显走的是 `console_echo()` 的
独立队列（`console.c` 注释：keystroke echo 是它自己的 owner），所以
**回显正常不代表 shell 在跑**——这正是 §42.6 里那个"`out_lock` 被阻塞任务
长期持有"的形态，现在有了稳定复现：拔插上电 → 提示符出现 → 发任何命令 →
只回显。下一步仍是导出 `out_lock` 持有者 pid。

### 43.5 本轮新增的调试脚本（`build/diag/`）

- `cap_dual.py` 同时抓 USJ + UART0，跨同一次复位
- `flash_clean.py` / `flash_recover.py` 置/清 FORCE 位后 esptool 写，带 hash 校验
- `hw_reset.py` 用 CH343 的 DTR/RTS 拉 EN 做硬复位
- `boot_stat.py` 连续复位统计（注意 §43.2：这个统计只对 POR 有意义）
- `sym.py` 无 pyelftools 时的 ELF32 符号查找

### 43.6 shell"只回显不执行"= 中断风暴（2026-12-13，新证据）

UART0-only 版本（`plat_console_putc → UART0`、`getchar → UART0 RX`、去掉
`USB_UART_CHIP_RST_DIS`）在真上电（`rst:0x1 POWERON`）下**完整启动并打完
整份平台转储**，然后停住：`p4 last: ep1=...` 之后再无输出，也没有
`TinyOS - a tiny ...` 与提示符。

JTAG 停住时抓到的现场：

```
PC      = 0x4FF9D014          <- 内核 trap 入口的存寄存器序列（sw s2,72(sp)...）
mcause  = 0xB8000015          <- bit31=1：这是中断，低 8 位 0x15 = 21
mepc    = 0x4FF9D494
mstatus = 0x00001881
UART0 STATUS = 0xE000C000     <- TX 计数 0、RX 计数 0（不是串口卡住）
CLIC 行字 0x20801000/1C/54 全读 0
```

也就是说 **CPU 一直在进 trap，任务永远得不到调度**。这条同时解释了：

- 为什么"输入能回显"——回显是 `tty_poll()` 在中断里做的（`console.c`：
  keystroke echo 有自己的 owner），中断照样跑，所以按键有反应；
- 为什么"命令不执行"——任务态根本没被轮到，shell 的 `read()` 之后什么
  都没发生；
- 为什么之前"控制台静默但 tick 还在跑：只有中断活着。

下一步：firmware 里已经有 `g_tr_ring[16][4]`（`{raw mcause, clic word,
mepc, mstatus}`，platform.c 第 305 行）在记录最近 16 次 trap，但 ELF 被剥了
符号、拿不到地址。把它导到固定地址（或每 tick 把 `g_tr_ring` 前 4 项写进
mbox），就能用 JTAG 直接读出风暴里的中断号与 CLIC 行字，不必再靠猜。

## 44. P4：控制台不通 = systimer 中断风暴 + 救援循环，不是 USB 坏了（2026-12-13 修正）

这一节先记一次**错误结论**：2026-12-12 记的是"ROM 下载模式下 USB IN 方向整条
不通"，把症状当成了硬件。物理拔插 + JTAG 采样之后推翻了这个判断，真正的原因在
内核侧，保留这段经过是因为它决定了重刷镜像的正确姿势。

### 修正后的事实

物理拔插 USB（真正 POR）之后，芯片没有停在下载模式，而是**正常启动了应用**：

```
0x50110008 = 0x1ffbc7f8        FORCE_DOWNLOAD_BOOT(bit2)=0，SW_RST(bit1)=0
halt -> PC  = 0x4FF9D18A       在内核 trap 入口
       mcause = 0x88000016     bit31=1 中断、bit27=MINHV、cause=0x16=22=SYST_LINE
       SYST_INT_ENA(0x500E2064) = 0x1
       SYST_INT_RAW(0x500E2068) = 0x1      target0 一直挂着
```

CPU 在 systimer 中断里反复进出，`mstatus.MIE` 关着，于是：

- 串口一个字节都没有——TX 只在 tick / USJ 中断里推；
- 主机写 `COM35` 表现为 `Write timeout`——USJ 的 OUT FIFO 没人取，NAP 到底；
- 唯一在跑的是中断本身，所以之前"按键能回显、命令不执行"也是同一个原因。

**决定性一步**：JTAG 上把 `SYST_INT_ENA=0`、`SYST_INT_CLR=0x7` 之后 `resume`，
CPU 立刻活了——连续两次 halt 抓到 `PC=0x4FF90CF4`（`cpu_id()`）和
`PC=0x4FF954A2`，不再是同一个 trap 入口。即：主板与内核都健康，卡住的是这条中断。

### 为什么刷不进去

应用在 idle hook 的 `plat_flash_park_poll()` 里，只要 IN fifo 两秒没进展就
**拉低 D+ 50 ms 做一次重枚举**。风暴期间 `usj_free()` 恒假，于是这个救援每两秒
触发一次；主机侧看到的正好是"设备在、传输超时、收到 0 字节"。刷机失败是这条
循环的症状，不是 USB 硬件故障。

### 再次尝试 ROM 下载模式的结果

JTAG 写 `FORCE_DOWNLOAD_BOOT|SYS_SW_RST` 确实让芯片回到 ROM：

```
0x50110008 = 0x1ffbc7fc   FORCE_DL 仍置位
PC        = 0x4FC00F42    ROM，且三次采样都是这一个地址
USJ       = EP1=0xC0 EP1_CONF=6 INT_RAW=0xd10f INT_ST=0x0c INT_ENA=0x200c
```

但 ROM 既不取 USB OUT（`Write timeout`），也不应答 UART0
（`esptool -p COM19`：`No serial data received`）。`INT_ST` 的 bit2
（`SERIAL_OUT_RECV_PKT`）是挂着的，说明字节到了 FIFO，只是没人处理——这条 ROM
路径在当前状态下不可用，不要再用它当刷机入口。

### 正确的刷机入口

**按住 BOOT（GPIO35）再上电**，让 ROM 在干净的 strap 采样下进下载模式。这是唯一
不依赖"芯片上电后自己进入某个状态"的路径：

1. 按住 BOOT
2. 拔插 USB（保持按住）
3. 松开 BOOT
4. `esptool -p COM35 --no-stub chip-id` 确认，再 `flash.py -p COM35 --target
   esp32p4-generic --fs`

### 顺带记下的两个诊断结论

- **不要在复位后让 openocd `shutdown`**：它会把核留在 halt，ROM 于是永远不去取
  USB OUT。`build/diag/oc_telnet.py` 现在支持 `OC_KILL=1`（直接杀进程、不复位
  目标）。这是之前"ROM 下载模式下 USB 不通"的直接成因之一。
- **`usj_probe.S` 的裸桩实验不能用来判定 USB 好坏**：桩执行了（`PC=0x4FF80022`
  在自旋里），但它是从"应用被 JTAG 顶掉"的状态开始跑的，USJ 的 pad/fifo 状态是
  应用留下的，主机侧一个字节也拿不到并不说明 IN 方向坏了。

### 已排除的环节

- **不是命令/参数**：`--no-stub` 与裸 pyserial 都失败，与 esptool 无关。
- **不是软复位没生效**：JTAG 写 `0x50110008` 的 `SYS_SW_RST` 之后 PC 从待刷
  stub 的 `0x4FC193A6` 回到 ROM 的 `0x4FC00F42`。
- **不是 ROM 没配 USB**：`0x500D2000` 读得到端点与中断配置（`EP1_CONF=0x06`、
  `INT_ENA=0x200c`），`INT_ST` 里 `SERIAL_OUT_RECV_PKT` 还挂着。
- **不是 UART0 通道**：`esptool -p COM19 --no-stub` 报 `No serial data received`
  （读超时，写是通的），串口侧无人应答。
- **这块板没有软件复位通路**：CH343 的 RTS→EN、DTR→EN 两种接法各脉冲一次，
  UART0 收 0 字节，连 ROM 的 `ESP-ROM:esp32p4` 横幅都没有，说明 modem 线没有
  接到 EN/BOOT，只能物理断电。

### 结局（2026-12-13，§45）

本节上面的"按住 BOOT 拔插 USB"路线在本板上**四次实测全部失败**（2×BOOT+RST、
1×BOOT 上电），芯片始终照常启动 flash 里的应用。实际走通的是 JTAG 改
`LP_SYS_SYS_CTRL` 的 `FORCE_DOWNLOAD_BOOT|SYS_SW_RST`，全程不需要按键，
配方见 §45.2；镜像为 **90544 B / 3 segments**，`accept.py` 34/34。
保留本节是为了记住：`usj_probe.S` 裸桩、"USJ 坏了"、"复位态卡死"这三条推断
都是错的，真因是 systimer 电平中断风暴。
5. JTAG 直载（`load_image kernel.elf` + `reg pc 0x4ff90000` + `resume`）绕过 flash
   的那条路已试过：`_start` 能单步执行（PC 逐 4 字节前进），但整跑之后
   `mcause=0x30000007`（store 访问错误）`mepc=0x4ff8ff08`，随后 PC 落回 ROM——
   看起来是 ROM 下载模式留下的 PMP/缓存状态，不是内核代码。等正常启动环境恢复
   后再复核，不要用这次结果判断内核。

### 12-13 二次尝试：UART0-only 控制台落地，UART0 寄存器已在硅上核对

**先按"摘掉 USJ 控制台、只留 UART0"改，再谈风暴。** 理由是它把三个候选一次性
切开：tick 是否被 `usj_tx_drain()` 拖死、`syst_read64()` 快照是否有效、重装目标
是否真的前移。

代码侧（`board/esp32p4-generic/platform.c`，`P4_CONSOLE_USJ 0`）：

- `plat_console_primary_*` → UART0；`plat_console_secondary_ready()` 返回 0，
  `console_sink_putc()` 于是只走 primary（`kernel/console_sink.c:47`）。USJ 的
  代码保留但运行时不进，不触发 `-Wunused`。
- `plat_timer_tick()` 里**删除 `usj_tx_drain()`**，顺序改为
  `syst_rearm(0)` → `SYST_INT_CLR=1` → `mbox_update()`；次要 hart 同样先重装再清。
- `plat_timer_init()` 里 USJ 源 22 → line 21 的映射与 CLIC 使能进 `#if`，
  `#else` 只把 `USJ_INT_ENA=0` 并清所有 latch。
- `plat_flash_park_poll()` 只剩 `process_console_kick()`（D+ 救援循环随之消失）。
- 镜像 **90560 B / 3 segments**（改前 90992）。

**UART0 寄存器实测（JTAG 读，未写）**，这条以前一直只有"ROM 配好了"的断言：

```
UART0_BASE 0x500CA000
STATUS  +0x1C = 0xe000c000   TXFIFO=0（发送器空转）
CLKDIV  +0x14 = 0x0030015b   int=347, frag=3 → 347+3/16
CONF0   +0x20 = 0x0004001c   bit_num=3(8 data), stop=1 → 8N1
```

40 MHz XTAL（ROM 自报 `Crystal frequency: 40MHz`）下 `40e6/347.1875 = 115211`，
与 115200 的偏差 0.01%，和 §41 记的 `CLKDIV=347`、`printable=1.00` 一致。
**基址、波特率、帧格式三项都成立，代码里"不重编程 CLKDIV/CLK_CONF/IO_MUX"是对的。**
IO_MUX 也没有被 ROM 显式接到 UART0 的迹象（GPIO37/38 的 `mcu_sel` 仍是 0），
但 §41 的实测证明不需要它——不要再去动 IO_MUX。

**刷机侧的新数据：ROM 通路不是死的，死的是 stub 握手。**

```
flash.py --openocd ... → esptool: Detecting chip type... ESP32-P4
                                  Connected to ESP32-P4 on COM35   ← ROM 应答了
                                  Uploading stub flasher...
                                  Running stub flasher...          ← 卡死
```

即 `FORCE_DOWNLOAD_BOOT` 之后 ROM 确实在跑并握手成功，卡在"跑 stub"这一步；
随后 `--no-stub` 直接写又回到 `Write timeout`。把进程杀掉后芯片停在半加载态，
再用 openocd 复位只会得到：

```
Target halted, PC=0x4FC00F42, Halt cause (5) - PMP Load access fault
```

**`0x4FC00F42` + PMP load fault 说明"调试复位后"的芯片并不在 ROM 下载模式，
而是 ROM 自己取数就被 PMP 挡住。** 本仓库内核从不写 PMP（`arch/rv32/start.S`
里没有 pmp 指令），所以这是 ROM/调试复位留下的状态，不是内核配错了。

- 因此 `reset run` / `mww 0x50110008` 这类"软"复位**不是**可用的恢复手段：
  它给不出干净 ROM，反而让 ROM 端 fault。**只有物理断电**。
- `build/diag/p4_rd.cfg`、`p4_state.cfg` 是本轮只读探针（Tcl `read_memory`；
  `mdw` 在非 telnet 会话里输出会被丢弃）。

## 45. P4：UART0 控制台在真机跑通，§43.2 与 §44 的恢复结论作废（2026-12-13）

### 45.1 结果

90544 B 的 `esp32p4-generic` 写入 `0x2000`、288 KiB ramdisk 写入 `0x80000`，
UART0 主控制台出字并进入 shell：

```
ESP-ROM:esp32p4-eco7-20260109
Build:Jan  9 2026
rst:0x17 (CHIP_USB_UART_RESET),boot:0xb (SPI_FAST_FLASH_BOOT)
SPI mode:DIO, clock div:1
load:0x4ff90000,len:0x138ac
load:0x4ffa38b0,len:0x2898
...
tos>
```

`echo p4` 连打 5 轮，5/5 回显。两点随之成立：

- §44 的 systimer 中断风暴在 `P4_CONSOLE_USJ 0` + tick 与 USJ 解耦后**不再复现**
  （否则第一次回车之后就不会再有提示符）；
- **CH343（COM19）确实接在 GPIO37/38 上**——ROM 自己的 banner 就是从这条线出来的，
  所以"不重编程 IO_MUX"是对的，不要去动它。

### 45.2 可复现的刷机配方（不按任何键）

```
# 1. 读真值，只改 bit1/bit2（其它位是时钟分频）
openocd -s <scripts> -c "set _ONLYCPU 0x1" -f board/esp32p4-builtin.cfg \
        -c "init" -c "halt" -c "mdw 0x50110008 1" -c "shutdown"     # 0x1ffbc7f8
# 2. 置 FORCE_DOWNLOAD_BOOT，resume
# 3. 再开会话：置 FORCE|SYS_SW_RST，shutdown（target error = 复位生效）
# 4. 写盘
esptool -p COM35 --before no-reset --after no-reset --no-stub \
        write-flash 0x2000  build/tinyos-esp32p4-generic.bin \
                    0x80000 build/tinyos-ramdisk-esp32p4-generic.bin
# 5. 送回应用（DTR 复位，新镜像已清 CHIP_RST_DIS）
esptool -p COM35 --before default-reset --no-reset --no-stub read-mac
```

关键在第 4 步：**`--no-stub` 配 JTAG 强制下载**才是通的路。§44 记的
"卡在 Running stub flasher"是 stub 路径的死法，不能说明 ROM 通路不通。

脚本：`build/diag/p4_force_download.ps1`（强制下载，读-改-写，读失败即中止）、
`build/diag/p4_probe_state.ps1`（只读，dmstatus + `0x50110008`）。

### 45.3 两条被实测推翻的结论

1. **§43.2「strap 只在上电时可靠」不成立。** 本轮正常启动自报
   `boot:0xb (SPI_FAST_FLASH_BOOT)`，正是该表判为"必坏"的值，却完整加载到 shell。
2. **§44「只有物理断电」作为恢复手段不成立。** JTAG 写 `FORCE|SW_RST` 给出的是
   可用的 ROM 下载模式，配合 `--no-stub` 能直接写盘；`reset run` 的 PMP fault
   是另一回事，不能外推成"所有软复位都不可用"。

一条仍然成立的：`SYS_SW_RST`/`FORCE_DOWNLOAD_BOOT` 在 always-on 域，
写 `FORCE` 之后必须清回去（`1ffbc7f8`），否则每次上电都进下载模式。

### 45.4 openocd 的坑（本轮代价：一次错误诊断）

不带 `-c "set _ONLYCPU 0x1"` 时，`board/esp32p4-builtin.cfg` 会连 `hp.cpu1`
一起 examine，失败后把**所有** hart 报成：

```
[esp32p4.hp.cpu0] unavailable.
Error: [esp32p4.hp.cpu0] Examination failed
```

这与"内核被按在复位里"的现象完全一致，据此曾误判芯片处于复位态、去查
`SYS_SW_RST` 残留（实测 `0x1ffbc7f8`，bit1/bit2 都是 0）。带上参数后立刻
`Examined RISC-V core … Examination succeed`、`Chip revision v3.2`。
**手工跑 openocd 一律加 `set _ONLYCPU 0x1`。**

### 45.5 仍未解释

- **BOOT(GPIO35) 始终没把芯片带进下载模式**：2 次 BOOT+RST、1 次 BOOT+上电，
  每次都表现为芯片照常启动应用。是按键/走线问题，还是 P4 的 boot strap 不在
  这颗脚上，未定。刷机已不依赖它，但 `board/esp32p4-generic/board_devs.c`
  里 "Held at reset it enters the ROM download path" 这句注释需要实证或删除。
- `scripts/esp32p4/flash.py`、`accept.py` 的默认端口仍是 `COM9`；本板是
  `COM35`（USJ）/ `COM19`（CH343 UART0）。

## 46. P4 SMP：空闲轮询把 L1 D-cache 仲裁器活锁（2026-12-13，已修）

**症状**：SMP 镜像启动到 `starting /bin/sh ...` 后停住，或报
`cpu=1 instruction access fault mepc=0`、`cpu=0 store address misaligned`
（mtval 落在 .text）、`exec: process or thread table full`。刷机后的第一次
启动几乎必坏；复位后一直读串口则常常正常。同一份代码的 UP 镜像 3/3 正常。

**根因**：这个端口 `plat_idle_spin()` 返回 1（P4 合上 wfi 会丢中断），所以
两个 hart 的空闲循环都全速重扫共享运行队列（`proc_lock` + `threads[]`）。
ESP32-P4 有已确认的 L1 D-cache 仲裁勘误（espressif/esp-idf#19369，
IDFGH-18624）：一个 hart 持续访问同一条可缓存行、另一个 hart 发生 miss 时
可以活锁/饿死。Espressif 的结论是 `l1_dcache_undef_op=0`；本板 ROM 留下的
该字段实测就是 0（`p4 cache: arb=00000000->00000000`），所以剩下的触发条件
就是“全速自旋”本身：`/bin/sh` 的 exec 在 core 0 上读 flash、建窗口时，
core 1 每几条指令就重扫一次表，core 0 读到的帧/表变成垃圾（mepc=0、
非对齐 AMO、表满都是它的表现）。

**修法**（三处）：
1. `plat_idle_backoff()`（`kernel/plat/tasks.h` 新钩子，弱默认空）在
   `arch/rv32/platform.c` 的轮询空闲路径里每次空闲轮转调用一次；P4 用
   ~4000 次寄存器循环（约 30 us；刻意不用 mtime，它在本芯片停过）。保留
   轮询和唤醒延迟，只是不再全速打共享缓存行。
2. `p4_cache_arbiter_fix()`：在 `plat_board_early()` 和 `plat_start_cpu()`
   之前把 `0x3FF10004` 的 `l1_dcache_undef_op`（bits 15:8）清 0（防御；
   ROM 已经是 0，别的 ROM/IDF 初始化可能写成 2）。
3. `plat_irq_foreign()`：控制台/tty 归 boot CPU；hart 1 收到外来控制台
   中断只清掉并在本 hart 关闭，不再进 `tty_poll()`（通用路径会让第二个
   hart 并发跑单线程控制台）。

**证据**（P4 rev v3.2，WT9932P4-TINY-1V2，UART0 COM19）：
- 修前：连续 6 次刷机后启动全部停在 `starting /bin/sh`（部分带 trap）。
- 修后：刷机后启动 6/6，再 6/6 复位+等待，`accept.py` 34/34，
  `smpbench` 2.68x，`/proc/cpuinfo` `cpus 2`。
- `piperace 2 64` 仍在 `spawn` 后停住：12-07 的基线同样如此（§39/§40），
  不是 SMP 引入，T4 不用它。
- T4 10 分钟混合负载结果见本次验收卡。

### 46.1 USJ 重新接入：改成纯轮询，不走中断（2026-12-13）

根因消除后把 `P4_CONSOLE_USJ` 从 0 翻回 1，启动立刻停在
`plat_irq_enable()` 之后：USJ 中断线（INTMTX 源 22 -> CPU line 21）是
电平馈送，而 USB-Serial/JTAG 的 IN_TOKEN(bit 8)/SOF(bit 1) 即使被
`INT_ENA` 屏蔽也会把 `INT_RAW` 置位；实测 `INT_ST=0`、`INT_ENA=0x2004`，
CLIC line word 却一直是 `0x1fc00101`（ip=1），trap 无限重入
（串口上是 `S0x...s` 循环），banner 永远出不来。这跟 §44 的“tick 里排空
USJ ring”不是同一件事，是 CLIC 侧的锁存。

修法：**控制台不用 USJ 中断**。
- `plat_timer_init()` 不映射 INTMTX 源 22，`CLIC line 21` 显式写 0，
  `USJ_INT_ENA = 0`；`p4_timer_reready()` 不再重挂该 line。
- RX：`plat_console_getchar()` 直接读 OUT fifo，`tty_poll()` 每 1 ms
  排空（和 UART0 一样）；DTR 电平在 getchar 里读，esptool 的 SYNC(0xC0)
  下载请求仍能识别。
- TX：只保留 ring，写路径、空闲轮询和 wedge 检查负责排空；没有
  IN_EMPTY/IN_TOKEN 中断可丢。
- `console_sink_note()` 按输入来源切换 active sink（USB 输入后 USJ 优先，
  UART0 变成 best-effort），UART0 仍是 primary，所以没有 USB 主机时启动、
  复位证据和 `accept.py` 都不受影响。

实测（P4 rev v3.2，COM35）：
- `accept.py -p COM35` **34/34 PASS**（含 reboot、^C、dd、wfile）。
- USJ 上 `cat /proc/cpuinfo` 为 `cpus 2`；`cat /proc/console`
  `wr 1365 flush 79 drop 0 busy 0 recover 0/0`。
- UART0（COM19）同一镜像仍 34/34；两个口都能独立驱动 shell。
- 10 分钟 USJ 混合负载结果见验收卡。

### 46.2 tick 回到固定频率的 SYSTIMER；顺带修正 10x 时基错误（2026-12-13）

**CLINT 实验**：把 tick 换回标准 machine timer（`mtimecmp` + CLIC line 7）后
实测两件事，都不利于 CLINT：
1. **P4 的 mtime 跟 CPU 时钟走**（不是独立固定频率）：`mtime` 与 `mcycle`
   在板上是 1:1（板级探针的原结论），CPU 改频就得重算 reload。用
   `reload=400000` 实测 `sleep 1000` = 10.1 s、`tick_dt` = 400250 counts；
   把 `P4_TIMER_HZ` 改成 40 MHz（`reload=40000`）后 `sleep 1000` = 1.11 s，
   证明 mtime 实际是 **40 MHz**（旧常量 400 MHz 大 10 倍）。
2. 即便频率对了，`smpbench` 在 CLINT 版本上仍会停在 header 后（§39/§40 的
   机器定时器停摆类问题），而 SYSTIMER 版本不会。

**结论**：tick 用 **SYSTIMER**（XTAL 固定时钟，不随 CPU PLL 变）。用户的
偏好也是“固定的东西，不要改频就重调”。实现：
- `SYST_HZ = 16000000`：systimer 实测 **16.0003 MHz**（用 10 ms mtime 窗口
  量的：旧代码把窗口当 1 ms，于是量成 160 MHz，`syst_reload=160003` 把
  1 kHz tick 变成了 100 Hz）。
- `syst_reload = SYST_HZ / 1000 = 16000`；hart0/hart1 的 target0/1 各自
  重装，和 12-08 的设计一致。
- `P4_TIMER_HZ` 改为 **40 MHz**（mtime 速率，只给 `tick_dt`、SRAM 带宽和
  诊断用）。mtime 继续作为时基和 `plat_now_ns` 的来源。
- CLINT 的 `mtimecmp` 仍然 park 在 all-ones，不使用。

**验证**（P4 rev v3.2，SYSTIMER，SMP）：
- `sleep 1000`：**1.1 s**（修前 10.1 s）。
- `uptime`：5.993 s → 10.792 s，跨 5 s 主机睡眠 +4.8 s。
- `/proc/console`：`tick_dt 42484`（≈1.06 ms），`hart ticks 14564/15152`
  （两 hart 都 ≈1 kHz）。
- `accept.py`：UART0 **34/34**、USJ **34/34**。
- 10 分钟 soak 见验收卡。

**USJ 在慢 CPU 下的两个窗口**（时基修正后暴露）：
- 64 KiB dd 在 ~40 MHz 上关中断 **8.6 s**（	ick_dt_max 344882528），
  旧的 2 s USJ wedge 窗口会在 soak 中间把控制台重新枚举（
escue 2，
  主机句柄直接报错）。窗口改为 **15 s**。
- tick 墙钟的 periods 上限原是 64（64 ms），8.6 s 的 flash 写会把 uptime
  截掉 8.5 s；改为 **60000**（60 s），足够覆盖最长 flash 写。

**顺带发现（未修，单列）**：时基修正后，`coremark` = 126 iterations/s、
`smpbench` single = 887 ms，而 12-07 卡的 90 ms 是在 10x 慢的时基下测的
（真实也是 ~900 ms）。也就是说这颗板子的 HP 核实际约 **40 MHz**，不是
`/proc/cpuinfo` 标的 400 MHz；`p4_cpu_to_400()` 的 CPLL/分频是否真正生效
需要单独查（与本次 SMP/控制台/时基修复无关，所有旧“ms”数据都要按 10x
重新理解）。

## 47. P4 USJ 控制台静态审阅（2026-12-13，无板，待上板复测）

板子暂不在手边，按代码把 USJ 路径核对了一遍，结论与上板复测清单写在
[`docs/P4-USJ-NOTES.md`](P4-USJ-NOTES.md)。两点值得先处理：

1. **TX ring 只有 hart0 排空**（`usj_tx_drain()` 的 `cpu != 0` 早退，为旧
   的 IN_EMPTY 中断并发而设）。现在中断已关，生产者（可能是 hart1 上的
   任务）在 hart0 长时间不 idle 时会把 1 KiB ring 写满并丢字节。建议用
   一把 `usj_tx_lock` 保护 drain，允许两个 hart 都推包。
2. **`mbox_flash_save()` 在 `plat_note_syscall()` 里做 ROM flash
   erase+write**：任意 hart 的 trap、和 littlefs 共用 flash 控制器、40 MHz
   下 100 ms~1 s。它是 bring-up 取证，建议删除或限制到 hart0 的 idle
   上下文并拿 `fs_lock`。

另有两项 P2（自旋预算按 400 MHz 写、wedge 15 s 仍可能误触发）记录在
笔记里。**2026-12-13 晚已落代码**：`usj_tx_lock` 允许两个 hart 排空
（P1-a），mailbox flash 写只在 `cpu_count <= 1` 时执行（P1-b）；数据路径
同时抽成共享驱动 `drivers/serial/usj/`，C3 与 P4 共用（C3 旧的
`drivers/serial/esp32c3` 已删除）。**未上板验证**，按笔记 §5 的清单复测后
才算修复。

## 48. P4 CPU 实际 40 MHz 的定位（2026-12-13）→ 320 MHz 已修复（2026-12-14）

**状态：已修复**。0.9.0 的 P4 以 **320 MHz** 发布，下面保留定位过程与
上板结论。

`/proc/cpuinfo` 标 400 MHz，但 `coremark` 126、`smpbench` 887 ms、mtime 实测
40 MHz。把历史卡片对了一下：12-06 的 `hp_clk_ctrl = 0x1ffffffd`（CPU 源 =
CPLL），现在是 `0x1ffffffc`（bit0=0，只差这一位）——**CPU 源在 USB-UART
复位后停在 XTAL**，而 `p4_cpu_to_400()` 只改分频和 CPLL，从不写
`0x50111040` 的源选择。12-13 打开 DTR 硬复位（`05acf8b`）之后所有启动都走
USB 复位，于是从 400 悄悄退回 40；12-07 的 400 MHz 证据是 POR 路径。

修法（已落代码，待上板）：先拉 CPLL 到 400（CPU 还在 XTAL，安全）→ 再设
分频 → 用固定 16 MHz 的 systimer 标尺测 mtime；若仍 <200 MHz 且
`hp_clk_ctrl` bit0=0，置 bit0 选 CPLL 再测一次。`P4_TIMER_HZ` 变成
fallback，`plat_cpu_hz()` 返回测量值；启动打印
`p4 cpu: N MHz (mtime/systimer), hp=...`。完整分析、风险和验证清单见
[`docs/P4-CPU-CLOCK-NOTES.md`](P4-CPU-CLOCK-NOTES.md)。

**2026-12-14 上板结果**：写 `0x50111040` bit0 的镜像进入
`rst:0x7 (HP_SYS_HP_WDT_RESET)` 循环，卡在 `load:` 之后——该位不能这样
写（只读状态位，或需要 IDF 的切源序列），已从启动路径删除；保留测量后
启动稳定：`p4 cpu: 40 MHz (mtime/systimer), hp=1ffffffc`，
`/proc/cpuinfo` 报 40.000 MHz，`sleep 1000` = 1.21 s，`coremark` 127，
`smpbench` single 977 ms / speedup 1.95x。**0.9.0 按 40 MHz 发布**（release
note 写真实值）；CPLL 切源作为独立后续项，启动测量保证以后一眼可见。

**2026-12-14 当天修复：320 MHz**。根因有三条，都在 IDF
`rtc_clk_cpu_freq_set_config()` 的顺序里：

1. `0x50111040` 就是 `LP_CLKRST.hp_clk_ctrl`（base + 0x40），bits[1:0] 是
   源选择；读成 `0x1ffffffc/d` 只是因为同寄存器其它 enable 位默认 1。
2. 切源前 CPLL 必须上电并完成自校准：`PMU_IMM_HP_CK_POWER` 的 tie-high
   （XPD/​XPD_I2C/​GLOBAL_ICG）+ `ANA_PLL_CTRL0` 的 `cal_stop=0` → 写模拟
   分频 → 等 `cal_end` → `cal_stop=1`。切到未锁定 PLL 就是 `rst:0x7`。
3. 上变频时分频器按 APB → SYS → MEM → CPU 逐个写，每次脉冲
   `reg_soc_clk_div_update` 并等自清。

目标取 CPLL 的复位值 **320 MHz**（`div7_0=8`，`f = 40 × div7_0`；
400 需要 `div7_0=10`）：CPU /1、MEM /2 = 160、SYS /1 = 160、APB /2 = 80。
`cal_end` 查不到就不切源；切源前在常电域 `LP_SYS.lp_store0` 写标记，横幅
输出后才清，所以一次失败只花一次复位、下次启动自动留在 XTAL 并打印
`cpll: skipped`。

上板：`p4 cpu: 320 MHz (mtime), 320 MHz (mcycle), hp=1ffffffd`，
`/proc/cpuinfo` 320.000 MHz ×2，`sleep 1000` = 1.048 s，`smpbench` single
108 ms（977 → 108），`accept.py` UART0/USJ 各 34/34。10 分钟 USJ soak 跑了
1272 条命令，末尾 1 次 `smpbench` 卡住、`^C` 后恢复（无 trap/panic），
按 §39/§40 的既有 exec/console 卡死对待并单独跟踪，不计为"0 失败"。详见
[`docs/P4-CPU-CLOCK-NOTES.md`](P4-CPU-CLOCK-NOTES.md) §8 与
`docs/acceptance/2026-12-14-p4-cpll-320-esp32p4smp-*.md`。400 MHz 仍是
可选项（只改 `p4_cpll_cfg(10)`），不在 0.9.0 里做。

## 49. P4 USJ：没人读端口时每 15 s 假重连一次（2026-12-14，整套救援机制已删除）

**状态：2026-12-14 删除**。删掉的不只是"每 15 s 假重连"，而是整套 USJ
"救援"：自动 D+ 重连、Ctrl-\（0x1C）手动救援、`scripts/esp32p4/rescue.py`。
`0xC0` 的下载路径不受影响。

- **现象（原始）**：只接 UART0、没人打开/读取 COM35 时，主机每 ~15 s 响
  一次"设备插拔"音（掐表 15 s）；采样能看到 COM35 消失约 0.5 s 又回来，
  COM19 不动，系统不复位。
- **原因**：`platform.c` 的轮询里有一个 IN 端点看门狗——`!usj_free()`
  持续 15 s 就把 D+ 上拉拉低 50 ms 让主机重新枚举。没人打开 CDC 口时 IN
  包永远没人取走，`usj_free()` 一直是假，于是每 15 s 触发一次。
- **为什么是删、不是收紧条件**：这套救援是 2026-12-07 为 `piperace 3 1`
  的"USJ 假死"加的；后来定位到那是**内核侧**的停（写者卡住），重枚举只是
  把待发字节丢掉、换一条新连接，卡住的写者依旧卡着——它从来没有真正恢复
  过任何东西（这正是 `a418cce` 加 DTR 门控之后仍然只有"噪声消失"这一条
  实测、而没有一条"救援成功"实测的原因）。
- **触发条件已不存在**：内核侧问题修好之后，`piperace 3 1` 在 USJ 上连跑
  **20 次 0 卡死**（每次 ~0.3 s），`/proc/console` 的 `rescue` 前后都是 0，
  `recover` 只有启动时那 1 次。
- **现在的行为**：没人读 → 不再重连；端点若真卡死 → 拔电（设备侧没有
  寄存器能解开，见 §40/§45 的记录）。
- **代码**：`platform.c` 删除 `usj_rescue_start/drop/poll`、自动 D+ 块、
  `USJ_PAD_OVERRIDE`、`/proc/console` 的 `rescue` 计数；共享驱动删除
  `usj_drop_queued()`（唯一调用者就是救援）；`scripts/esp32p4/rescue.py`
  删除；`accept.py` 的提示改成"power-cycle the board"。
- **验证**：没人读 75 s → 设备消失 0 次；`accept.py -p COM35` 34/34、
  `accept.py` 34/34；`piperace 3 1` 20/20。见
  `docs/acceptance/2026-12-14-p4-usj-no-rescue-esp32p4smp-*.md`。
- **不是 320 MHz 引入的**：这套代码自 `05acf8b`/`2c42064` 起就在。

## 50. P4：`smpbench` 混合负载下会卡死（40 MHz 与 320 MHz 都有），2026-12-14

**状态：已修（2026-12-15，`16e4afb`）**。根因和修复见本节末尾；下面保留排查记录。

- **现象**：混合 soak（`smpbench` + 64 KiB `dd` 写/读 + `rm` + `ls/free/ps/uptime`）
  里，`smpbench` 偶尔在打印 `smpbench: 5000000 iterations per worker,
  best of 2` 之后不再返回。多数情况 `^C` 还能打出 `[pid N] killed` 并回到
  prompt（tty 回显正常 → 内核活着）；少数情况 `^C` 也无效、shell 不再响应。
- **上板复现（同一晚，同一棵树）**：
  - 320 MHz / UART0：第 63 轮 `dd if=/soak.bin` 卡住，`^C` 无效（shell 死）；
    另一轮第 159 轮 `smpbench` 卡住，`^C` 恢复。
  - 320 MHz / USJ：第 63 轮（约 500 条命令）`smpbench` 卡住，`^C` 恢复
    （就是 10 分钟 soak 里的那一次）。
  - **40 MHz 对照**（同一棵树，只把 CPU 源强制回 XTAL，实测 40 MHz）：
    第 59 轮 `smpbench` 卡住，`^C` 恢复；随后在 200 轮纯 `dd` 之后再跑一次
    `smpbench`，**第 1 次调用就卡死且 `^C` 无效**。
- **排除项**：
  - 200 轮 `dd of=` + `dd if=` + `rm`（12.5 MiB 写入/删除）在 40 MHz 下
    0 次卡死，`free` 的 kernel heap 全程 2080 B、SRAM 770048 B 不变 →
    不是 littlefs/GC/内存泄漏。
  - `smpbench` 单独连跑 150 次（320 MHz、UART0）0 次卡死 →
    不是"第 N 次必挂"，需要混合负载/时序。
- **结论**：**既有问题**，40 MHz 就有，不在 320 MHz 改动的作用域内；症状上
  属于 §39/§40 的 exec/pipe 家族，但这次有可重复的触发器。
- **影响**：现在的 P4 T4 脚本（含 `smpbench`）过不了"10 分钟 0 失败"。
  **不能把 `smpbench` 从 soak 里删掉来变绿**；要么修掉卡死，要么在发布卡里
  显式记录"T4 含已知 smpbench 卡死"并由发布决定承担。
- **下一步（未做）**：可恢复那几次说明内核还活着、只是某个任务卡住。建议
  加一个诊断钩子：tick 侧发现 shell 5 s 没进展时，打印全部任务的
  pc/state/wchan，再按 pc 定位；或者在 `exec`/pipe 路径加断言。
- **2026-12-14 追加（USJ、320 MHz）**：同一台板子上
  `smp -s 2 120` ×2 和 `smpbench` ×2 都正常，`piperace 3 1` 20/20，
  但 **`piperace 4 32` 直接卡死**：打印 `piperace: 4 pair(s), 32 KiB
  each` 之后不再返回，`^C` **无效**（shell 死）。这是目前最稳定的
  复现用例（一次就中），也再次说明问题在内核的并发 exec/pipe 路径，
  不是 USB 端点——同一次启动里 `0x1C` 救援已被删除，也没有触发任何重连。

### 2026-12-14 定位：一部分卡死是"tick 丢失"（CLIC 锁存），不是任务死锁

- **与 320 MHz 无关**：把 `p4_cpu_to_cpll()` 临时改成强制 XTAL（实测
  40 MHz）后，`piperace 4 32` **第一次运行就同样卡死**，`sys` 侧的数字
  与 320 MHz 时同构。所以 0.9.0 的时钟改动不背这个锅。
- **插桩证据**（Ctrl-T 任务表 dump + 跨 hart dump + systimer/CLIC/trap-ring
  读出；补丁留在本地 `build/diag-instrumentation.patch`，**未提交**，
  因为插桩版本身不稳定）：
  - 卡死时"没在打 tick"的那一侧 hart 仍然活着：在 idle 回退循环里，
    `mstatus = 0x88`（MIE=1）；`piperace` 的写/读一侧分别是
    `run`（在 cpu 0）和 `wpipe`，`proc_lock free`、`spin=0`。
  - `SYST_TARGET0_LO` 停在 4 亿 counts 之前，`SYST_INT_RAW = 1`、
    `SYST_INT_ENA = 1`。
  - **该 hart 自己的 CLIC 行 22 读回 `0x1fc00100`：ip=0、ie=1** ——
    源是高的、核是开的、优先级够，但挂起位没有置起来。
  - trap ring 最后 8 条都是 `cause=b8000016`（line 22）打在同一个 idle
    循环地址上，之后不再有任何 trap。
- **结论**：tick 被 CLIC **静默丢弃**（ack 落在比较器仍为高电平时，
  锁存不再触发），不是锁、不是缺页、不是任务死锁。死在 hart 0 时是
  "tick 冻结 + 控制台死"；死在 hart 1 时系统还跑，但那个 hart 不再被
  抢占（`hart ticks` 一侧停在 4 秒左右）。
- **试过但没解决（均已回退）**：
  1. 把 M 态返回路径的 MIL 也强制为 0；
  2. 在 idle 轮询里检测"源高 + 目标已过 + ip=0"就重装比较器；
  3. 在 tick 里先重装、清中断，再回读 `SYST_INT_RAW`，如果还置着就再重装+清
     （最多 4 次）——`piperace 4 32` 仍然第一次运行就挂。
  **注意**：第 2 条里的"ip=0"是插桩在 idle 循环里**读 CLIC 行字**得到的；
  CLIC 的 ip 在某些实现里是读清/读敏感的，所以这个读数本身可能扰动了被测
  状态，不能当成纯净证据。剩下的硬事实只有：源高、目标已过、`raw=1`、
  该 hart 活着且 MIE=1、之后一条 trap 都没有。
- **下一步**：查 P4 CLIC 行 22 的 level/edge 语义（当前 `attr=0xC0`，
  `ctl=0x01`），注意不要在被测 hart 上频繁读行字；备选方案是换一个不会
  丢锁存的 tick 源（TIMG 早期实测不计数，LP timer 没有试过）。

### 2026-12-14 追加：触发条件是"管道吞吐量"，不是任务数、不是 flash 读

冷启动后只跑一条命令，每种 3 次：

| 命令 | 结果 |
|---|---|
| `piperace 3 1`（3 对，1 KiB） | **3/3 通过** |
| `piperace 1 32`（1 对，32 KiB） | **1/3** |
| `piperace 3 32`（3 对，32 KiB） | **0/3** |

- 1 对也会挂 → **不是任务数**（`max_procs` 抬到 16、4 对全部 spawn 成功
  后照样挂），也不是"表满"的错误路径。
- 1 KiB 从不挂、32 KiB 必挂 → 触发概率随**管道阻塞/唤醒次数**上升
  （32 KiB = 每对 256 次 128 字节搬动，1 KiB 只有 8 次）。
- 也不是 flash 读：把 `p4_timer_reready()` 改成 `plat_block_read()` 每读
  一块就重挂定时器，冷启动 `piperace 3 32` 仍然 **0/5**。读路径本来就不
  关中断（只有写/擦除关），ROM 内部会屏蔽但重挂不能救回来。
- 含义：问题更可能在 pipe 的 block/wake 路径上（某个窗口里任务以
  "中断关闭"的状态被恢复，或唤醒丢失后一直占着 CPU），"tick 丢失"是
  它的后果而不是原因。下一步应在这条路径上做**不读 CLIC 寄存器**的
  插桩（例如在 `block_on_pipe_locked` / `pipe_wake_locked` 里计数并
  记录每对 (pid, wdir, 次数) 到 RAM，卡死后由另一 hart 的 Ctrl-T 读出）。

### 2026-12-14 追加：卡在 exit 路径——读端退出没有唤醒阻塞的写端

按上一条做的插桩（Ctrl-T 任务表 dump + 管道事件环 + 跨 hart 自动 dump，
**不读任何中断控制器寄存器**；这套诊断本身过了 `accept.py` 34/34），
`piperace 3 32` 冷启动卡死时给出：

```
1 2 2 wchild 3      piperace 等 pid 3
2 3 3 wpipe wdir=1  pid 3（writer）仍阻塞在管道写
3 4 4 run cpu=0     pid 4（reader）在 hart 0 上，最后进的系统调用是 exit
pipe block=62 deliver=61 eagain=0     ← 唤醒全部成功，不是丢唤醒
last_nr=0                              ← SYS_EXIT
exit_stage=8                           ← sched_switch 里"本核无可运行任务"
```

也就是说：

1. reader 子进程传完 32 KiB 后正常 `exit()`，走到 `task_release`（关 fd）
   并在 `sched_switch` 里发现本核没有可运行任务（其余都在等）；
2. 它的写端伙伴 pid 3 **仍然停在 `wpipe`**，而读端已经关掉 fd ——
   **EPIPE 没有送到**；
3. 父进程 `wchild` 等 pid 3，shell `wchild` 等父进程，整条链僵住；
4. hart 0 随后在 idle 里等一个不会再来的唤醒，tick 冻结是**次生现象**。

下一步（未做）：查 `fd_close()` → `proc_pipe_closed()` 在读端退出时对写端
的唤醒——`pipe_drop_reader()` 的 "last" 判定、`wpipe/wdir` 匹配、
`plat_frame_set_ret(-1)` 是否都走到了。

**2026-12-14 复查（给 `process_pipe_closed()` 加了 close-r / woke-w 两个
事件）**：关闭路径本身是干净的——reader 关读端时 `readers` 归 0，且
`writers` 也是 0（该对两端都正常结束），所以不需要 EPIPE，没有 `woke-w`
事件是正确的。真正卡住的那一对里：**写端阻塞在 `wpipe`，读端却是 `run`
但不读**。结合 tick 已死、`proc_lock free`、`spin=0`，读端很像是在
**M 态、关中断**地跑用户代码（start.S 里记过的 §40 老问题：CLIC 返回没有
把任务放回 U 态，或 mret 带回了 MPIE=0）。下一次要动的是 `.Lrestore` 的
判定：只要 `mepc` 落在用户窗口内，就强制 MPP=U + MPIE=1，不再只看 sp。

**2026-12-14 再复查（给 `fd_close_in()` 加了 fdcl-r/fdcl-w 事件）**：
`piperace 3 32` 卡死时，**卡住的那一对（pid 3/4）从头到尾没有任何 fdcl
事件**——它们的 fd 一个都没关；而正常结束的两对（5/6、7/8）都是
`fdcl-w → fdcl-r → close-r`。也就是说不是"退出了但唤醒丢了"，而是**这
一对的两个任务都还活着，其中一个在 cpu 0 上是 `run` 却不再前进**，另一个
在 `wpipe` 等它；角色还会互换（有时 writer 在跑、reader 在等，反之亦然）。
所以这不是 pipe 的唤醒 bug，而是"某个任务在 M 态停住、同时 tick 不再
到来"这个更底层的问题。下一步要么在 hart 1 上用软件中断给 hart 0 取样
（能记录它停在哪条 pc），要么接受现状先把 P4 作为已知限制发布。

**2026-12-15 框架清理 + 跨核取样结论**：
- 框架清理（`10e4da1`）：`.Lrestore` 的返回状态改为帧内一次算好并照抄
  （不再读 live `mcause` 弹 MIL；所有返回 `MPIL=0`），删掉 `g_mst_viol`、
  mbox 死代码、`plat_apb_hz()`，`esp32p4-smp` `max_procs` 8→16。
  `build all` 20/20、QEMU smoke 3/3、`accept.py` 34/34。
- **仍未修掉** `piperace 3 32` 冷启动卡死（0/5）。跨核取样（源号 **79**
  不是 80，映射到 CLIC line 23；健康时 `ipi_ack=9` 验证通过）显示卡死时
  `cpu_int_from_cpu0=1 ipi_ack=0` 且 trap ring 没有 line 23 条目 ——
  **hart 0 不只是丢了 tick，而是不再接收任何中断**，同时 `proc_lock free`、
  两核 `spin=0`、worker 仍标 `run`。下一步要查为什么 hart 0 在 M 态/CLIC
  里对外部中断完全屏蔽（MIL 卡高或 MIE=0 的路径），而不是 pipe。

**2026-12-15 定性与修复（`16e4afb`）**：
- **根因是 P4 CLIC 的 `mret` 入口类型不匹配**，不是 pipe、锁或 ROM：
  - `mcause[31]` 是 interrupt 标志，`mcause[23:16]` 是 MPIL（旧中断级别）。
    这颗 CLIC 的 `mret` **只有在 `mcause[31]=1` 时才用 MPIL 恢复
    `mintstatus.MIL`**；而且 P4 上 **`mret` 的 bit31 与当前退出陷阱的入口
    类型不匹配会破坏 CLIC 状态**（后续同优先级中断不再投递，异常也可能
    不再投递）。
  - 旧 `.Lrestore` 把**保存帧**的 `mcause[31]` 原样写回。tick 中断抢占后
    调度器恢复一个由 `ecall` 保存的任务帧时，当前陷阱入口是 interrupt
    （live bit31=1），帧 bit31=0；`mret` 不弹 MIL，用户态带着 tick 线
    同级的 `MIL=31` 继续跑，之后同级的 SYSTIMER line 22 永远不再投递，
    该 hart 的 tick 就停了。之后 hart 上的任务/管道状态看起来像 pipe
    卡死，之前 `piperace: bad byte` 也是这种损坏状态下的次生现象。
  - **不能只读 live `mcause` 判入口类型**：`sched_idle()` 在陷阱处理程序
    内打开中断，嵌套 tick 会把 live `mcause` 改成 interrupt 类型；外层
    处理程序若是一个 ecall（exception），返回时就会拿错类型再次触发
    mismatch。
- **修法**：`ktask_cpu_t`（经 `mscratch` 访问）增加每 hart 的陷阱嵌套栈
  `trap_depth` + `trap_kind[8]`。`trap_entry` 在保存帧后压入本陷阱的
  `mcause[31]`，`.Lrestore` 开头弹出入口类型；写回 `mcause` 时强制
  bit31 与入口类型一致：
  - interrupt 入口：bit31=1；帧本身是 exception 保存的则清 MPIL=0
    （回到 MIL 0），interrupt 保存的帧保留 MPIL；
  - exception 入口且当前 MIL=0：bit31=0；
  - exception 入口且当前 MIL≠0（中断处理程序内发生异常）：bit31=1 且
    MPIL=当前 MIL。
  同时保留原 `.Lrestore` 的栈判定特权（`[__app_base, __kernel_base)`
  为 user）和 MPIE 规则。全部新逻辑用 `TOS_RV32_CLIC` 宏包起来，只有
  esp32p4 目标定义（C3/qemu/RP2350 仍走标准 trap/mret 路径，不碰
  `mintstatus` CSR）。
- **验证**（`esp32p4-smp`，UART0 COM19，WT9932P4-TINY-1V2 P4 v3.2）：
  - `piperace 3 32` 冷启动 **5/5 ok**（修复前 0/5），约 66 ms；
    `piperace 4 32` 3/3、`piperace 4 64` 3/3、默认 `piperace` 3/3。
  - `accept.py` UART0 **34/34**，`accept.py -p COM35`（USJ）**34/34**。
  - T0 `go build/vet` PASS（`go test` 仅原有
    `TestPinnedToolchainSources` 失败，OPEN-ITEMS §15）；T1
    `build all` 20/20；T2 smoke rv32/rv32smp/arm 3/3 + 两个 `-expect`
    + soak 3/3。
  - 10 分钟 USJ 混合 soak（`P4_SOAK_SECS=600 P4_PORT=COM35`）**PASS**：
    1318 轮 `smpbench` + 64 KiB `dd` 写/读/`rm` + `ls/free/ps/uptime`，
    `late=0 stalls=0 bad=None`，见验收卡
    `docs/acceptance/2026-12-15-rv32-clic-mret-esp32p4-smp-16e4afb.md`。
- 临时探针（Ctrl-T/idle/SYSTIMER/pipe 读写计数等）已全部移除；保留的
  `29c75f3`/`54a8843` 等诊断基础设施前一轮已提交。
- 仍未跑：Pico 2（ARM/RV32 ×4）、RP2040（×2）、C3、ATK 硬件门槛
  `NOT RUN`（板不在本机）；0.9.0 tag 仍需这些板补齐。

## 51. ESP32-P4 板级驱动：GPIO/LED/key/ADC/PWM/SPI2/I2C（2026-12-15，`60421ba`）

`board/esp32p4-generic` 补齐了 C3/RP2040 已有的外设驱动接口（GPIO、WS2812
LED、BOOT key 在 `396d079` 已有）：

- **ADC**（`adc.c`）：ADC1 one-shot 通道 0..7（GPIO16..23），12 bit，12 dB
  衰减（标称满量程 3.9 V，受 3.3 V 供电限制）；走 LP_ADC `0x50127000`
  （MEAS1_CTRL2 启停/轮询 DONE，12 bit 结果）。ADC2（GPIO49..54）不暴露。
- **PWM**（`pwm.c`）：LEDC `0x500D3000`，8 通道/4 timer，20 bit 分辨率；
  时钟固定为 40 MHz XTAL（`PERI_CLK_CTRL22.LEDC_CLK_SRC_SEL=0`），
  输出经 GPIO matrix（信号 126+chan），拒绝 USB PHY（24..27）和 UART0
  控制台（37/38）。
- **SPI2**（`spi.c`）：GP-SPI2 CPU buffer 模式，固定 40 MHz XTAL，
  SCK=GPIO30 / MOSI=GPIO29 / MISO=GPIO31（J7 排针，GPIO matrix 信号
  53/55/54），CS 由调用者给 GPIO。注意 P4 的 GP-SPI 数据缓冲是按 32 位字
  **小端**（byte0 在 [7:0]，与 C3 不同），且输入选择寄存器数组从
  `0x500E0158` 开始（`FUNCn_IN_SEL_CFG = 0x158 + 4n`，SVD 漏了 FUNC0 那一
  项，按 `0x15C+4n` 会错一位）。
- **I2C**（`i2c.c`）：GPIO bit-bang，SDA=GPIO7 / SCL=GPIO8（DSI/CSI FPC
  的 I2C 引脚），和 C3 一样避开了硬件命令 FIFO。
- `board.conf`：`peripherals = ..., adc, spi, i2c, pwm`，`features = pwm,
  spi, i2c`；`board_devs.c` 增加 `adc0..7`、`spi0`、`i2c0`、`pwm0` 设备行。
- `scripts/esp32p4/accept.py`：从 34 项扩到 **47 项**（`/proc/dev`、WS2812、
  BOOT、GPIO 上下拉/回读、ADC 8 通道、PWM 设置/释放/拒绝、SPI 传输、
  I2C scan）。

**实测**（WT9932P4-TINY-1V2，P4 rev v3.2，COM19 UART0 / COM35 USJ）：
- `esp32p4-smp` `accept.py` UART0 **47/47**，`-p COM35` **47/47**；
  `esp32p4-generic` `accept.py` **47/47**。
- SPI 用临时把 FSPIQ_IN 路由到 MOSI 焊盘做内部回环：`spi loop 0 -1
  1000000` 回 `55 aa 00 ff` 且 `loopback ok`，1/4/8 字节 `spi send` 也完全
  一致（验证了时钟、GPIO matrix 路由和字内字节序）。
- PWM：2 Hz/50% 连续 `gpio 12` 采样出现 0/1 交替；1 Hz 0%/100% 等一个
  周期后回读 0/1；`pwm 24`/`pwm 37` 被拒绝。
- ADC：8 通道均成功出数（悬空约 2.4–2.7 V 原始计数值），`/dev/adc0` 可读。
- T0 build/vet PASS（`go test` 仅原有 `TestPinnedToolchainSources` 失败）；
  T1 `build all` 20/20；T2 smoke rv32/rv32smp/arm 3/3 + soak 3/3 PASS。

**未做（电气验收，后续有表笔/示波器/外设时补）**：
1. PWM 波形频率/占空比（示波器或 LED/舵机）。
2. SPI 真实 MOSI→MISO 跳线下的 `spi loop 0 -1`（本次是用 GPIO matrix
   内部回环代替验证）。
3. I2C 接真实从设备（`i2c scan 0` 应列出地址；当前无器件时 0 devices
   正常返回，需要总线有上拉）。
4. ADC 用已知电压（接 GND/3V3）核对线性/零点；当前只验证 eFuse 校准
   未加载时的原始计数和完成位。

## 52. ESP32-P4 WS2812 一直白灯：GPIO 写延迟计入高电平（2026-12-15，`728107f`）

`/dev/rgb0` 读写状态正确但 5050 RGB 灯一直白、不响应任何帧（白色正是片上
XL-5050RGBC-WS2812B；旁边的小红灯是 3.3V 电源指示，不可控）。

**根因**：GPIO51 上写 `GPIO_OUT1_W1TS/W1TC` 的 store 本身会让 CPU 停顿约
85 周期（320 MHz 下约 270 ns），pad 在 store 完成时才翻转；所以高电平时
间 = store 延迟 + 两次 store 之间等待。旧代码在 W1TS 后等 400 ns 再写
W1TC，实际 0 码高电平约 700 ns；XL-5050RGBC-WS2812B 把 200..410 ns 判为
0、640..1000 ns 判为 1，于是 0 全变 1，全零帧也锁成白色（全 1）。实测
`a=mcycle; W1TS; W1TC; b=mcycle` 两次连续 store 为 178 周期；100/400/700 ns
等待只额外增加 36/138/243 周期。

**修复**（`board/esp32p4-generic/board_devs.c`）：
- 0 码：`W1TS` 后立即 `W1TC`，高电平约 270 ns（store 延迟本身）。
- 1 码：`W1TS` 后等 470 ns 再 `W1TC`，高电平约 750 ns。
- 低电平：清位后等 1700 ns（0）/1200 ns（1），实际约 2.0/1.5 us；
  帧尾 reset 320 us。
- 删除遗留的 `ws_pin_sweep/ws_dbg_probe` TEMP DIAG 死代码。

**验证**（WT9932P4-TINY-1V2，P4 rev v3.2，COM19 UART0 / COM35 USJ）：
- 用户目视：临时红色映射 `rgb0=1` 灯变红、`rgb0=0` 熄灭；最终白色映射
  `rgb0=1` 白色、`rgb0=0` 熄灭。
- `esp32p4-smp` accept.py UART0 **47/47**、USJ **47/47**；
  `esp32p4-generic` accept.py **47/47**。
- T0 build/vet PASS（go test 仅既有 `TestPinnedToolchainSources` 失败）；
  T1 `build all` 20/20；T2 smoke rv32/rv32smp/arm 3/3 + soak 3/3 PASS。

验收卡：`docs/acceptance/2026-12-15-p4-ws2812-esp32p4smp-728107f.md`。

## 53. P4 USJ 控制台偶发 `spin lock` panic / 写超时（2026-12-15，未关闭）

2026-12-15 跑 `scripts/esp32p4/accept.py -p COM35` 时出现两次偶发失败：
- 一次在 `cat /proc/dev` 输出中途控制台停止，随后输出里出现 `spin lock`
  （`kernel/cpu.c` 的 40M 自旋超时 panic），COM35 写超时；
- 一次在 `echo 1 > /dev/rgb0` 处写超时，随后 COM19/COM35 都无提示符。

同一镜像随后（COM19 `reboot` 或重刷后）手动 `echo 1/0 > /dev/rgb0` 正常，
USJ accept.py 也跑到 **47/47**；UART0 accept.py 多次 47/47。第一次 panic
发生在任何 LED 写之前，且本次只改 `board_devs.c` 的 WS2812 驱动，不改
kernel/USJ/console，所以判断为既有偶发问题，尚未复现定位。后续 P4 T4 soak
和重复 USJ accept 时继续观察；若再出现记录 `[spin] cpu ... stuck on lock`
地址和当时命令。

**2026-12-16 最终提交复测（`ae55451`）**：刚接入时 `accept.py -p COM35`
在 `cat /proc/dev` 处连续 3 次同样失败（18/47）；用旧提交 `728107f` 的镜像
复测也在同一位置失败，确认不是 `5c17467`/`ae55451` 引入的回归。按错误提示
**物理断电/重插** P4 后，`esp32p4-smp` 与 `esp32p4-generic` 的 UART0/USJ
accept 均 **47/47**。10 分钟 USJ soak 第一次跑到 534 s（1006 条命令）时宿主
写阻塞（旧本地脚本没有 `write_timeout`），重开端口后重跑完整 600 s：
**1133 条命令，late=0 stalls=0 bad=None**（`smpbench` + 64 KiB `dd` 写/读/rm
+ `ls/free/ps/uptime`）。该 USB-Serial/JTAG IN 端点停顿仍会偶发，仍未定位到
内核/驱动内的根因；后续若复现继续记录端点寄存器/panic 地址。卡片：
`docs/acceptance/2026-12-16-p4-final-ae55451.md`。

## 54. ESP32-C3 双口板 0.9 门禁：GPIO/LED/WS2812/USJ flush（2026-12-15，已修）

板子为 ESP32-C3-MINI-1 双口核心板（CH340K UART0 = COM36 + native USJ =
COM10，丝印 `GPIO8 LOG RGB LED`）。0.9 preflight §3.5 的实现侧 C3 门禁
在 `13c59a7`、`9e37e99`、`7736f1c`、`fb74175` 完成，发现并修掉：

1. **C3 GPIO 驱动两个寄存器布局错误**：`IO_MUX_GPIOn_REG` 是
   `0x60009004 + 4*n`（原来少了 +4，配置到前一个脚）；C3 的
   `GPIO_FUNCn_OUT_SEL_CFG` bit8 是 `OUT_INV_SEL`，原代码按 P4 的
   OEN_SEL 写 `128 | (1<<8)`，把所有 GPIO 输出反相。`accept.py` 增加
   GPIO4 输出回读检查（42 → 43 项）。
2. **RGB LED 在 GPIO8 而不是 GPIO6**：WS2812 时序重定为 0 码
   high 8 / low 52、1 码 high 22 / low 36、reset 10032 nop
   （5 周期/次，160 MHz；high≈0.33/0.8 us），发送循环放 `.text.iram`
   （SRAM），首次使用先拉低并等待 IO_MUX 稳定（strapping 上拉会让首帧
   G 字节被采成 1，绿灯）。目视确认 `rgb0=1` 白、`rgb0=0` 灭。
3. **C3 `plat_console_flush()` 无条件 `usj_flush()`**：UART0 会话没有
   主机读 COM10 时，每次写控制台都自旋 ~30 万次 MMIO（中断关闭），
   期间 UART0 RX FIFO 溢出；xfer PUT 在 ACK/NAK 后下一行丢开头
   159–317 字节（4/5 或 0/3）。只在 `console_sink_room() >= 0`（USB 为
   活动控制台）时 flush USJ，UART0 会话不再等 USB。
4. **transtest 的 CH340K 节奏**：128 B / 2 ms 对 CH340K 在 115200/1M 都会
   喂爆 FIFO；按 VID 区分 native CDC（保持 128 B / 2 ms）与 USB-UART
   bridge（32 B 分片，间隔 max(5 ms, 1.5×线速)）。115200 与 1 Mbaud
   （临时 `uart_baud=1000000` 构建）均 6/6 PUT/GET CRC。

**验收结果**（`2026-12-15-c3-dualport-0.9-gate-fb74175.md`）：
- `accept.py -p COM36` **43/43**；`-p COM10` **41/43**（2 项是 USB 复位
  重枚举的已知行）。
- `transtest.py COM36` **6/6**（重复 6/6、6/6）；`COM10 --no-reset` **6/6**；
  1 Mbaud COM36 **6/6**。
- `rawstorm.py` COM36/COM10 都是 511 B、gaps=0 lost=0 worst=0。
- T0 PASS（仅既有 pinned）；T1 20/20；T2 smoke 3/3 + soak 3/3；T4 NOT RUN。
- §11 的 PWM/SPI/I2C 电气验收仍未做；其它板 Pico 2/RP2040 门禁仍
  `NOT RUN`，0.9 tag 未切。

**2026-12-16 最终提交复验（`ae55451`）**：C3 双口板 UART0 accept **43/43**；
USJ accept **41/43**（仍只有 `boot banner` 与 `write survived reset` 两项 USB
复位重枚举限制，`reboot resets the chip` 与文件系统持久化均 PASS）；
`transtest` COM36 与 COM10 `--no-reset` 均 **6/6**（1024/16384/65536 CRC 全对）；
`rawstorm` 两个口均 **511 B, gaps=0, lost=0, worst=0**。1 Mbaud 与 LED 目视
沿用 2026-12-15 结果。卡片：
`docs/acceptance/2026-12-16-c3-final-ae55451.md`。

## 55. 裸命令名被根目录同名目录遮蔽（`/pio` 遮蔽 `/bin/pio`，2026-12-16，`ae55451`）

RP2040 上跑 `pio_accept.py` 时只有 **2/17**：`pio` 命令静默无输出，但
`/bin/pio` 手工运行正常、`ls /bin` 也有 `pio`。根因是
`kernel/syscall.c` 的 `do_exec()` 对裸命令名先查 cwd 再回退 `/bin`，而候选
检查只看 `path_stat()` 成功；当前目录为 `/` 时根目录的 `/pio` 程序目录
抢先命中，随后 `process_exec()` 对目录失败且不回退 `/bin/pio`。
`user/sh/sh.c` 的 `program_exists()` 同样把目录当作可执行程序，所以连
`/bin/tools` 回退和错误消息都没有，表现为静默失败。

修复：`do_exec()` 只让 cwd 候选为 `TOS_FTYPE_REG`（普通文件）时获胜，否则
回退 `/bin/<name>`；`program_exists()` 同步只认 `TOS_FTYPE_REG`。QEMU rv32
`cd /tmp; mkdir hello; hello` 冒烟确认仍执行 `/bin/hello`。RP2040 两镜像
`pio_accept.py` 均 **17/17**（汇编/装载/loopback），`accept.py` CDC/UART
均 30/30，`rpi-pico-smp` 10 分钟 soak PASS（68 cycles）。目视
`--visual` blink/ws2812 未跑。验收卡：
`docs/acceptance/2026-12-16-rp2040-0.9-gate-ae55451.md`。


## 56. Pico 2 本轮仅有 native CDC：accept33 启动标记无法观察（2026-12-19，`7f89998`）

`kernel/ramdisk.c` 的 `ls /bin` 目录快照改动在 Pico 2 上刷 `rpi-pico2-smp` /
`rpi-pico2-rv32-smp` 后，`accept33.py --no-flash -p COM10 --dtr --dd-rounds 100`
的功能项全部通过（ARM 18/20、RV32 18/21，含 dd+rm 100 轮、prot/deep/stk/
smpbench/csc-rvm-rcc）。但台架此时只有 native USB CDC COM10，没有 UART0
USB-TTL：CDC 在 reboot/flash 时重枚举，主机重新打开端口时 TinyOS 的一次性
启动 banner / `[A]`..`[E]` 已经打印完，因此这些启动标记项无法观察，不能写成
PASS。补齐 UART0 线后重跑 `accept33.py` 可关闭；C3 COM4 本轮也未接入，
C3 上板回归同样未跑。卡片：`docs/acceptance/2026-12-19-lsbin-snapshot-rpi-pico2-7f89998.md`。


## 57. 在线体验 demo 的浏览器覆盖与模拟范围（2026-12-19，`ca45711`）

`web/` 的 WASM ESP32-C3 在线 demo 已部署到
<https://yafengabc.github.io/TinyOS/>，并在 Chromium 完成启动与命令端到端验证
（含 `csc -> rvm -> rcc -> cover`、`wfile`、`reboot` 和重置文件系统）。
尚未验证 Firefox / Safari / 移动端触屏与长时就绪；这些浏览器若需正式支持，
应在对应环境补跑页面启动、输入、快捷按钮和重置测试。WiFi/BLE 与真实 flash
时序不在模拟器范围内，属于设计边界，不是缺陷。验收卡：
`docs/acceptance/2026-12-19-web-demo-pages-ca45711.md`。


## 58. ESP32-C6 4 MiB 模块与原生 USB CDC COM12 本轮未测（2026-12-19，`c5491a9`）

`esp32c6-generic` 已改为启动时从 ROM legacy flash 记录指针（`0x4087ffec`）
读取 JEDEC ID，接入 `plat_flash_detected_bytes()`；8 MiB 参考模块（JEDEC
`C8 40 17`）实测启动日志 `[flash] detected 8388608 bytes`，`/proc/flash`
显示 detected/configured 均为 8388608、lfs_blocks 1920。台架没有 4 MiB C6
模块，因此 4 MiB 的实机刷写与 littlefs grow 仍为 **NOT RUN**（`0x16` ->
4 MiB 的解码沿用 C3 路径，内核按较小的探测值裁剪），需要 4 MiB 模块时补跑。
同一轮主机只枚举了 COM11 CH343 UART0，未出现 303A:1001 原生 USB CDC
（COM12），因此 `accept.py -p COM11 --usb-port COM12` 与 USJ 双控制台复测
**NOT RUN**；上轮 47/47 记录见 `2026-12-18-esp32c6-usj-e37398a.md`，接回原生
USB 线后补跑。验收卡：
`docs/acceptance/2026-12-19-esp32c6-ci-flash-c5491a9.md`。


## 59. RGB LED 真彩色路径仅 C6 实机验证（2026-12-19，`2a5cec7`）

`kernel/hwdev.c` 的 LED 设备 `write()` 新增 6 位十六进制 `RRGGBB` 颜色
解析，`board/esp32c6-generic`、`board/esp32c3-generic`、
`board/esp32p4-generic` 三块 WS2812 板都实现了 `plat_led_rgb()`。本轮
只有 ESP32-C6（COM11）做了真机验证：目视 `rgb red` 亮红色，`accept.py`
48/48；C3 COM4 未接入、P4 无板，二者只做了 T1 编译验证，硬件为
**NOT RUN**。另外 RMT 驱动尚未接入，当前仍是 `.text.iram` 里的 bit-bang
定时循环；真彩色亮度和色准没有仪器化测量。验收卡：
`docs/acceptance/2026-12-19-esp32c6-rgb-led-2a5cec7.md`。


## 60. ESP32-C6 tick 改 SYSTIMER 后 CLINT 备选与其它板未测（2026-12-19，`08b4a16`）

`esp32c6-generic` 的 tick 已从 TIMG0 T0 改为 SYSTIMER target0 周期模式
（16 MHz unit0，period=16000，source 57 经 INTMTX/PLIC）；C6 COM11 实测
`accept.py` 48/48、10 分钟 soak 262 cycles/0 errors/0 resets、sleep/uptime
计时正常。CLINT 计时备选路径本轮未实现、未测（**NOT RUN**；用户允许在
SYSTIMER 或 CLINT 中二选一，本次选了已有时基的 SYSTIMER）。其它板未刷写，
只做 T1 编译验证（仅改 C6 board 的计时实现）。验收卡：
`docs/acceptance/2026-12-19-esp32c6-systimer-tick-08b4a16.md`。


## 61. RGB LED 状态动画仅 C6 实机验证（2026-12-19，`9fd9913`）

`esp32c6-generic` 新增默认 RGB LED 状态动画（空闲蓝/青呼吸、UART0/USJ
收发时约 5 Hz 红色闪烁并尾随 200 ms），手动 `rgb` / `/dev/rgb0` 覆盖后
可用 `rgb auto` 恢复；C6 COM11 已目视确认并在最终镜像跑 `accept.py`
48/48 + 2 分钟 soak（52 cycles，0 errors/0 resets）。共享 `kernel/hwdev`
增加了弱 `plat_led_auto()` 与 `auto` 写入，但 C3/P4 未实现该动画、其它板
未刷写，硬件验证为 **NOT RUN**（仅 T1 编译通过）；本轮也没有原生 USB
COM12 的 `xfer` 复测（§58）。验收卡：
`docs/acceptance/2026-12-19-esp32c6-rgb-status-animation-9fd9913.md`。


## 62. 0.9.1 preflight 硬件缺口：Pico 2 UART0 / RP2040 / ATK / C6 USJ（2026-12-20，`15b8c37`）

0.9.1 发布前回归（`docs/acceptance/2026-12-20-release-0.9.1-preflight-15b8c37.md`）
在现有台架完成 QEMU 全量、C3 COM4、C6 COM11、Pico 2 native CDC COM10 的
可用项。仍缺：

- Pico 2 只有 native CDC COM10，没有 UART0 USB-TTL：`accept33.py --no-flash`
  的功能项全过（四个镜像），但启动 banner 与 `[A]..[E]`/`[B]..[E]` 启动标记
  无法经 CDC 观察，官方 `reboot_soak.py` 也因 CDC 重枚举断开而无法运行；
  以 `gate_boot.py --uart COM10 --cdc COM10` 补做重启门，启动标记仍为
  **NOT RUN**（同 §56）。
- RP2040（`rpi-pico`/`rpi-pico-smp`）与 ATK-DNRP2350AM 板未连接：对应板级
  T3/T4 为 **NOT RUN**，只参与了 T1 `release.conf` 构建。
- ESP32-C6 原生 USB CDC COM12 仍未枚举：`accept.py --usb-port COM12` 的 USJ
  双控制台项同 §58 为 **NOT RUN**。

## 63. QEMU smoke 中 `rselftest` 输出 FAIL（2026-12-20，既有问题）

在 `docs/TESTING.md` §4.1 的 rv32 / rv32smp / arm QEMU smoke 中，`go run
./cmd/tostest smoke` 均打印 `SMOKE TEST OK`、`piperace: ok` 且 `prot stack`
expect 正常，但命令列表中的 `rselftest` 三目标都输出 `rselftest: FAIL`。
该 smoke 使用 clang 构建的内核与既有用户镜像（非 toscc；本轮未修改
kernel/arch/user），清洁重建 `build/user` 后同样复现，因此与 toscc ARM
改动无关。后续需检查 QEMU loopback lower 的 `remote_selftest()` 返回码并
修正期望或实现；本轮在验收卡 `2026-12-20-toscc-arm-p0-1-round3-98492ee.md`
中如实记录，不将 `rselftest` 记为 PASS。

## 64. toscc RV32：热点内联外部链接的叶函数会变慢（2026-12-22，6c71d33）

放宽 inline.go 的 callee.Private 门禁，允许把外部链接的叶函数（core_list_find/core_list_reverse）复制进 core_bench_list 的元素环，CRC 全对，但同一次上电内交错测三轮：pf（不内联）9331 ticks 恒定，带内联的版本 9455 ticks 恒定，即 **慢 1.33%**。静态证据：core_bench_list 296 行 / 56 条栈访问 / 7 次 call，对照 219 行 / 35 条 / 9 次 call——省下的两次 call 被多出的 21 条 sp 访问吃掉。根因是本后端的寄存器分配没有 spill 代价模型，环内活值集合已经饱和。代码已回退，未提交；下一轮要动 P0 应先降 core_bench_list 环内的活值压力，而不是先内联。

## 65. toscc RV32：紧凑指针环每节点 9 周期 vs clang 3.4，差距不在指令数（2026-12-22）

同板上把 CoreMark 计时段拆到函数级（临时副本 + `clock_ms`，非仓库）
后，clang -O2 与 toscc 的分项（N=2000）：

| 分项 | clang | toscc | 比 |
|---|---|---|---|
| `core_bench_state`（calc_func flag 0） | 337 ms | 740 ms | 2.20× |
| `core_bench_matrix`（flag 1） | 397 ms | 531 ms | 1.34× |
| `core_list_find` + `core_list_reverse` | 235 ms | 730 ms | 3.11× |
| `core_list_mergesort`(cmp_complex，热) | 125 ms | 177 ms | 1.42× |
| `core_list_mergesort`(cmp_idx) | 67 ms | 129 ms | 1.93× |

同 boot 的整机参考：clang 4495 / toscc 7939 ticks（约 1.77×）。按上表
反推，1.77× 里约 65% 来自 `calc_func` 冷路径（即 state/matrix），约 29%
来自 find+reverse 环，mergesort 只占 6%——**CRC 查表、mergesort 结构都
不是投入方向**。

把 find/reverse 抠成独立最小程序（`%TEMP%\chase.c`，同一份 C，两边都带
步数计数器，2000×102 次调用）后，遍历步数两边完全相同（10,962,000），
耗时 clang 249 ms / toscc 658 ms；即便把计数器编进去也是 614 / 1439 ms。
即**每节点 3.4 周期 vs 9.0 周期**，而两条内环的汇编差别最多只有一条
`lh`（本轮的 load-LICM 已把 find 环从 6 条降到 5 条，同板 7939→7904，
仅 0.44%）。

结论：剩下的 1.7× 不是“少几条指令”能拿回来的。同板分项（同一次上电、
N=2000、`clock_ms` 只放在每段两端，计时开销可忽略）：

| 段 | clang | toscc | 比 | 每次 `core_bench_list` 的调用数 |
|---|---|---|---|---|
| list（整段） | 4669 ms | 7871 ms | 1.69× | — |
| `core_bench_state` | 347 ms | 739 ms | 2.13× | 2 |
| 其中 `core_init_state` | 87 ms | 124 ms | 1.43× | 2 |
| `core_bench_matrix` | 395 ms | 531 ms | 1.34× | 2 |

按调用数折算，7871−4669=3202 ms 的差距里 **state 占 1568 ms（49%）、
matrix 占 544 ms（17%）**，list 自身只剩 1089 ms（34%，1.23×）。即下一步
该压 `core_state_transition` 的每字符路径（状态分派 6~7 层 `beq` 链 +
同一字节 `lbu` 两次），而不是继续抠指针环。

## 65b. RVC 上板 fault 的根因：32 位指令跨 PMP 页取指（2026-12-22，已确认）

上一节记的 `instruction access fault at 0x20023ffe` 不是 RVC 编码本身坏，
而是 **32 位指令落在页末前 2 字节**：Hazard3 的 PMP 按 4 KiB 分页授权，
一条跨页的取指即使两页都可执行也会 fault。证据三条，互相独立：

1. 观察到的 fault PC 全部 ≡ 0xffe (mod 0x1000)：`0x20021ffe`、`0x20023ffe`。
   全 4 字节对齐的 `-no-rvc` 代码不可能把指令放在 …ffe 上。
2. 用 `%TEMP%\pgchk.py`（按 ELF program header 走指令流，`low2&3==3` 判
   4 字节）扫当前 RVC 镜像：恰好一条 32 位指令在 vaddr `0x1ffe`
   （`637b8608`，一条分支），装载到 `0x20020000` 就是 `0x20021ffe`。
3. 用 `-target rp2350rv`（同名 rv32，但打开 `ld.Options.PadPages`）重链，
   同一条指令前插入 2 字节 `c.nop`，扫描结果 0 条跨页；**同一个 RVC 镜像
   上板直接跑通**：`p3 2000 → ticks=8110 crc=e9f5,e714,1fd7,8e3a,4983 ok=True`。

代价结论：RVC 让镜像 17268 → 12131 字节（−30%），但**更慢**：8110 vs
`-no-rvc` 的 7871（+3.0%）。因此 toscc RV32 继续默认 `-no-rvc`；页补齐只
在需要 RVC 密度时开。顺带发现：`tos deploy` 不带 `-config` 时拿不到板级
`[user] rvc = auto` 策略，clang 参考镜像同样会随机踩这个坑（本轮一次
`qC` 就死在 `0x20021ffe`），所以临时基准要么加 `-no-rvc`、要么用
`rp2350rv` 目标重链。


## 66. toscc：隐式声明函数的取址得到 0（2026-12-22）

临时基准里 `core_list_mergesort(list, cmp_complex, &res)` 用了未声明的
`cmp_complex`/`cmp_idx`/`core_list_mergesort`（coremark.h 里没有这些
原型），clang 只给 warning 并按真实符号取址，toscc 生成的代码把函数指针
取成 0，运行到 `jalr` 即 `illegal instruction at 0x00000000`。上板最小
复现：`phT`（`%TEMP%\chase`/`phbench` 系列）。补上原型后正常。真
CoreMark 不受影响（原型齐全），但隐式声明应当报错而不是静默取值 0。


## 67. toscc：汇编码层面的 load-CSE 不成立（MMIO 双读），必须在 IR 层做（2026-12-22）

`core_state_transition` 的每字符路径里同一个地址被连读两次（循环条件
`*str` 一次、`NEXT_SYMBOL = *str` 一次，落在两个不同寄存器），看起来是
纯冗余。第 30 轮按"同一基本块内、无 store/call 夹在中间"的规则做了一个
汇编级 `rv32FoldRepeatedLoads`，单测 5 例全过，整份 coremark 只少了 4 条
指令（14032 → 14037 B，因为 `.balign 4` 补齐回吐了空间），但**上板立刻
读不到计时器**：

```
cse1 2000 -> "Total time (secs): 0" / "ERROR! Must execute for at least 10 secs" / Errors detected
```

CRC 全对，只有时间塌成 0。差异落在 `core_portme.s`（521 → 520 行）——被
折掉的第二次 `lw` 是 `clock_ms` 对硬件计时寄存器的**必须重读**。汇编文本
里已经没有任何 volatile 信息，所以"两条相邻 load 同址即可合并"是错的：
MMIO、状态寄存器、清中断寄存器都靠重读取值。结论：

- 汇编层的 load/load 合并要整类放弃，而不是加白名单（`N(sp)` 之外都可能
  是 MMIO；`N(sp)` 又基本被 `rv32PromotePoolValues` 覆盖）。
- 正确位置是 IR：`goc32/internal/ir` 里还有类型和 `volatile` 信息，在
  那里做 (addr → value) 的表，遇 volatile load、store、call 就清表。
  这是缩小 `core_state_transition` 2.13× 差距的前置条件之一（另一个是
  状态机 unswitching/threading）。

## 68. toscc：各优化 pass 在 CoreMark 上的实测贡献（2026-12-22，5137775）

基线 `p2` = 7871 ticks（2000 迭代，ATK-DNRP2350AM RV32-SMP，COM26）。
逐个用 `TOSCC_NO_<PASS>=1` 重编、重推、上板，CRC 全部保持
`e9f5,e714,1fd7,8e3a,4983`：

| 关掉的 pass | ticks | 相对基线 | 镜像 |
|---|---|---|---|
| （无，基线） | 7871 | — | 14032 B |
| `POOLREG` | 8098 | **+227** | 14021 B |
| `BOOLTHREAD` | 7971 | +100 | 14031 B |
| `LICMLOAD` | 7927 | +56 | 14035 B |
| `LOOPACC` | 7909 | +38 | 14047 B |
| `MULTICOPY` | 7873 | +2 | 14044 B |

也就是：没有哪个 pass 在当前形态下是负收益，关掉任何一个都不会变快。
反过来看，投入产出最高的方向是**把 pool 值提升铺到更多形状**（一个
POOLREG 值≈227 ticks/整份基准），其次是把布尔/分支线程化铺得更广。另一个
失败的尝试：在 spill-slot 之后再加一遍 `rv32PromotePoolValues`
（`TOSCC_NO_POOLREG2`）与把 spare 候选扩到 `a0/a1/t0/t1/t2`，两者在
coremark 上都是 0 变化（14032 B / 7871 ticks），说明该基准里剩下的
pool 对已经都被现有条件覆盖，卡的不是候选寄存器数量。

## 69. toscc：旋转循环头部的重复 load（已修，c559413）

`for (; *p; p++)` 旋转后，尾部预取的字节会被循环体再读一次（预取寄存器
一条指令后就被比较用的 `xori` 占用）。新 pass `rv32FoldRotatedReloads`
把预取与入口 load 都改名到循环体扫描的寄存器，删掉重载：
真板 CoreMark 2000 迭代 7871 → **7699 ticks（−2.19%）**，CRC 全对，
整份镜像只命中 `core_state_transition` 一处。细节与前提条件见
`docs/acceptance/2026-12-22-toscc-rv32-rotated-reload-c559413.md`。

挂载点必须在管线**末尾**（`rv32ShrinkFrameSpace` 之前）：在
`rv32RotateLoops` 之后立刻挂一份完全不命中，那时文本还是 `beqz + j` 的
未定形状态。两份同时挂与只挂末尾结果相同（14034 B / 7699）。

仍未合并的同类冗余（每字符 1 条）：入口 load 之前的 `beq a2, t2`
（`state != CORE_INVALID`）和 3 层状态分派链；要消掉得做状态机
unswitching/threading（块复制 + 常量状态传播）。

## 70. toscc：旋转状态机回边上的常量状态（已修，c52712a）

case 体用 `li a2, K` 写回状态再跳回预取块，于是回边上的状态是常量，却仍要
走"非法态测试 + 7 条线性分派"。新 pass `rv32ThreadStateEdges` 为每个常量
状态生成一份预取副本，跑完 `,` 测试后直接落进对应 case 体：
真板 CoreMark 2000 迭代 7699 → **7455 ticks（−3.17%）**，CRC 全对，
`core_state_transition` 数字循环 13 → 9 条/字符。

两个坑：

- **`,` 测试不可省**：它守卫整个分派，每个字符都要跑。第一版把前缀全跳过，
  CRC 立刻变成 `f2fc/fc62/06ba`（逗号路径丢了）。
- **推板后第一次 `*2000` 可能是旧值**：本轮第一次报 7699、第二次 7455/7456。
  上板验收要跑两遍再取值。

剩余：`xori('.')` 与 `bgeu(数字)` 互斥，把数字判定提前可让数字路径只付 2 条。

## 71. toscc：CoreMark 剩余 1.64× 差距的分布与下一步（2026-12-22，be1dc52）

真板 RV32 CoreMark 2000 迭代：toscc **7371** vs clang -O2 **4495**（1.64×，
自 10388 起累计 −29%）。逐段（`%TEMP%\cmQ`，N=2000）：

| 段 | clang | toscc | 比值 | 剩余差距 |
|---|---|---|---|---|
| core_bench_state | 347 | 615 | 1.77× | 268 ms |
| core_bench_matrix | 395 | 531 | 1.34× | 136 ms |
| core_list_init | 87 | 200 | 2.30× | 113 ms |
| core_init_state | 87 | 124 | 1.43× | 37 ms |
| core_bench_list 整段 | 4669 | 7375 | 1.58× | 2706 ms |

已经查明的结论，避免下一轮重走：

1. **字符循环不再是瓶颈**。`core_state_transition` 的数字循环现在 7 条/字符，
   clang 同一循环是 10 条（`li a4,44`/`beq` 链），单看这条内环 toscc 已经更快。
   state 段的 1.77× 因此不在内环，而在 `core_bench_state` 的按 token 调用包装
   （每 token：地址重算 3 条 + 计数更新 3 条 + 调用的 prologue/epilogue）与
   `crcu32` 收尾。
2. **matrix 内环 4 元素一组**：元素本体 5 条/元素（`lh`/`lh`/`add`/`mul`/`add`），
   与 clang 持平；多出来的是每组 3 条余量守卫
   （`sub q0,b,i; slti q0,q0,4; bnez q0,tail`，来自 `rv32UnrollLoops`）加
   `sw t4,0(s5)`/`lw t4,0(s5)` 各一次（累加器跨回边落内存，
   `rv32PromoteLoopAccumulators` 因为该函数里没有"整函数未使用"的寄存器可用
   而没有提升）。守卫可以直接改成 2 条
   （`addi q0,i,factor; bltu bound,q0,tail`，无需夹取），预计 −25 ms。
3. **`core_list_init` 的 2.30× 几乎全是调用开销**：每节点 29 次
   `core_list_insert_new`，6 个实参 mv + prologue 3 sw + epilogue 3 lw。clang 把
   这个小函数内联掉了。掩码冗余（`and s2,a2,a5` 里 `a2` 已知 7 位）只有 2~3 条
   /节点，量级 1 ms，不是主因。
4. **栈机代码形状**：`cmp_complex`/`calc_func`/`core_list_mergesort` 里仍能看到
   `sw a5,0(sp) # goc32pool` + `lw a0,0(sp)` 之类往返（每比较 ~2 条）、
   `mv t2,s10; jalr ra,t2,0`（间接调用多一条 mv）。这些是"每个调用/每次比较"
   的固定税，单靠汇编级 pass 已接近榨干。

**下一步的性价比排序**（都是多轮工作）：

1. 内联"极小叶子函数"（≤12 条、单 return、无内存副作用可证），先覆盖
   `core_list_insert_new`/`copy_info`/`core_list_remove` 这类；这是 list 段
   1.58× 的主因，收益预计 300~600 ms。
2. `rv32UnrollLoops` 守卫改 2 条 + 让 `rv32PromoteLoopAccumulators` 在寄存器紧张
   时能复用循环内已死的 s 寄存器（matrix ~80 ms）。
3. `crcu8` 的位循环 if-conversion（两条臂合流成 `xor` 掩码形式，
   `t=(s1^s0)&1; s0=(s0>>1)^(-t & 0xA001)`），位循环 10 → 7 条（~40 ms）。
4. IR 层 load-CSE（带 volatile 标注）才能安全地收拾 pool 往返（§67 只记了结论）。

## 72. toscc：本轮三条"看起来等价却错/更慢"的教训（2026-12-22，4199e1d）

1. **把 `mv` 折进唯一消费者，不能只保证目标寄存器已死。** 第四十一轮先做了
   `sw sR,K(sp)` + `lw d,K(sp)` + `消费 d` → 直接把消费指令里的 `d` 换成 `sR`。
   代码看着完全等价（`blt s7,a5` → `blt s7,s6`），但整份 coremark 在板上
   CRC 全错（`2210,2010,...`，1200 ticks，无 fault）。补上"窗口内源寄存器不得被
   写"的检查后**仍然错**；最终只保留"重载改 `mv` + 删空槽"，并进消费者交给
   流水线里本来就有完整活跃信息的拷贝折叠。**未定位的根因仍是悬项**：如果以后
   要重开这条路，先用 `TOSCC_NO_LSFOLD`/`TOSCC_LS_MAX` 这种可分项关断的开关
   做逐处二分，而不是整份开。
2. **`j` 落到紧跟的标号上就删**（纯 layout 改动）两次把板子打成
   `load access fault at 0x20023f80`，而有/无该清理两版最终汇编的差异只是
   `add a0,a7,a2` vs `mv s4,a2; add a0,a7,s4` 之类等价寄存器选择。现象与根因
   不匹配，**不要**在没弄清的情况下再启用这类"删一条跳转"的 pass。
3. **指令更少 ≠ 真板更快。** 第三十八轮 `li 65535`+`and`、第三十九轮
   `srai`+`andi 1`→`andi 1<<k`、第四十轮常量分支折叠，三者都是"指令数减少但
   真板持平或变慢"（慢 25~40 ticks），原因是热循环位移跨了取指/对齐边界。
   结论：**每条汇编级折叠都必须单 pass 开关 + 真板 A/B**，`TOSCC_NO_*` 常开。

另外记一条运维事实：板子被此类 bug 打死后 USB CDC 会从总线上掉下去（`COM26`
报 `PermissionError(13)` 甚至 `FileNotFoundError`），软件手段（DTR 翻转、
`taskkill` 卡在内核态阻塞的 python）都无效，必须物理重插；重插前串口被占的
python 进程 `Stop-Process` 不掉是正常现象。
4. **同一镜像的真板 tick 有双模态。** 第四十二轮 `caL` 镜像五次运行给出
   `5970 / 5970 / 5970 / 6166 / 6167`，CRC 全部相同；`bc` 系列早前也见过
   `5945 / 6140` 交替。看起来是板子/主机侧某种低速档，与代码无关。判据取
   重复出现的那一档，**单次结果不作数**；报告里写区间而不是单值。

## 73. toscc：非 static 被调函数的内联（`TOSCC_KEEPINLINE`）尚无真板数据

`InlineSmall` 原本只内联 `static` 函数，因为只有它能被删掉。第四十二轮之后加了一条
可选路径：非 static 被调函数也可以在每个调用点复制一份，函数体照旧保留。这是让
`calc_func` 进到 `cmp_func`（同一 TU）的唯一办法——coremark 的 mergesort 比较点
每个比较要 2 次 `call calc_func`，每个都带 6 条序言和一次 pool 拷贝。

现状：**默认关闭**（budget 0，行为与之前完全一致），有 3 个单测（含"外部副本必须
保留"）。预算扫描（80/120/160/240/400）在真板上**没有跑完**：
`ki80` 镜像推到 `/bin/ki80` 后串口 CDC 掉了（`mode COM26` 报"not currently
available"，`serial.Serial` 打开即 `PermissionError(13)`，`pnputil` 无
`/restart-device`，`Disable-PnpDevice` 报"常规故障"），需要物理重插。

因此**下一步**（板子回来后按此顺序做，别跳过）：

1. 先重插，确认 `tos>` 提示符；把已知良好的 `build\opt\cj3.tos` 推回 `/bin/cj3`
   并跑一次，确认 5938/5939，排除环境因素。
2. 再推 `ki80`（`TOSCC_KEEPINLINE=80`）跑一次。**如果它挂死或 CRC 不符，先查
   inline 把哪个函数复制进了哪个循环**（`core_bench_list` 帧 96→128 B 是
   `core_list_reverse`/`core_list_remove` 被复制进去的结果），不要再去调预算。
3. 只有 `ki80` 干净通过，才往 240/400 走（400 会动更大的函数体，镜像 15163 B）。

风险记录：非 static 内联是"复制但不删"，代码增长是纯成本，还可能让栈帧变大
（`core_bench_list` 96→128 B），栈小的板上要留神。

补充（同日，第二次）：重插/自发重枚举后板子回到 `tos>`，把 `build\opt\cj3.tos`
推回去跑，得到 `5938` / `6134`（双模态，CRC 一致），确认基线没问题；随后推
`ki80` 再跑，`mode COM26` 又变成"not currently available"，`runline.py` 留了个
阻塞在驱动里的 python（`taskkill` 能杀掉进程，但端口仍然没回来）。即
**ki80 两次都让串口 CDC 掉线，cj3 不会**，所以优先怀疑内联后的代码，而不是线。

QEMU 侧线索：用 `TOSCC_KEEPINLINE=80` 重建 rv32 镜像后，`tu_coremark 50`
（toscc 编译的 coremark）在 QEMU 里能跑完、`crclist/crcmatrix/crcstate` 与已知
值一致，只有 50 迭代的 `crcfinal` 不同并报 `Errors detected`（迭代数不同时属于
预期，需要基线镜像对拍确认）。也就是说**这不是一条稳定复现的编译错误**，更像是
板上特定路径（栈/中断/长时运行）才暴露的问题。

下一步（板子重新上电后）：
1. 先跑 `cj3 2000` 确认 5938，排除环境。
2. 跑 `ki80 20`（几十毫秒的短跑），只看提示符是否回来与 CRC 是否
   `e9f5,e714,1fd7,8e3a,4983`；短跑也挂就说明是代码不是时长。
3. 若短跑能过、长跑才挂，再用 `ki80 200/500` 递增二分。

### 结论（2026-12-23，板子回来后实测）：非 static 内联会写坏内存，已整体回退

板子重新枚举后按上面顺序跑了。`cj3 2000` 得到 `6133`（双模态的慢档，CRC 正确），
`df` 显示 littlefs 只用了 54%、可用 1.67 MB，所以**不是文件系统满**。

推 `build\opt\ki80.tos`（`TOSCC_KEEPINLINE=80`）后跑 `ki80 20`，两次都得到同样的
乱码输出、然后**正常回到提示符**：

```
CoreMark 1.0 - TinyOS (fixed iterations)
2[[[CTTE[ICCMs[[[[E
tos>
```

即 20 次迭代就能复现、每次一模一样——不是时长累积、不是栈深慢慢涨，而是**一开始
就把数据写坏了**（打印参数表那几行就已经错位）。长跑（2000）时被写坏的指针再被解
引用，串口 CDC 就跟着掉线，这解释了前两次"掉线"。

排查到的边界：

- 汇编里**没有重复标号**（`.LC`/`.L*` 全唯一），所以不是标签覆盖。
- QEMU 里同一构建的 `tu_coremark 50` 输出与基线镜像逐字相同（连 `Errors detected`
  都一样，那是 50 迭代的预期），所以问题跟着**板上的运行环境**走，不是纯代码静态错。
- 上一轮已经证实 `core_bench_list` 的栈帧从 96 B 涨到 128 B（`core_list_reverse`
  /`core_list_remove` 被复制进去），板上 `free` 显示 `stack area 16384 (live 8192,
  peak 16384)`——**栈区峰值已经打满**，再涨帧就是溢出。

处理：`973385d` 用 `55dbe3c` 整体 revert，`TOSCC_KEEPINLINE` 不再存在；静态小函数
内联路径没动、未受影响。回退后重编 `cj4.tos`（14403 B，与 `cj3` 同一 crc32
`ff586006`），真板三次 `5938 / 5938 / 5939`，CRC 逐位一致。

要再碰这条路，先解决两件事，否则会重复踩：
1. 用 `-keep` 汇编写一个最小复现（例如只把 `copy_info` 复制进 `core_bench_list`），
   定位到具体哪条指令写错了地址；
2. 背板栈区峰值已 16 KiB 打满，任何会增加帧深的改动都必须先抬 `stack area` 或者
   把内联的帧复用做出来。

## 74. toscc：扩展消除的宽度比较方向写反了（已修，de57026）

`extImplies(k, target)` 原来统一用 `k.width >= target.width`。`width` 的语义是"这个值
需要多少个低位"，所以冗余判据是**源不比目标宽**（`k.width <= target.width`），等于写反
了方向：只有"宽度正好相等"这一种情形会命中（`andi d,s,65535` 之后再来一次 16 位零扩展
正是这一种，所以历轮没见过问题）。

修正后要分别处理三种组合，`sext` 那一栏不能想当然：

| 源 | 目标 | 冗余条件 |
|---|---|---|
| zero | zero | `k.width <= target.width` |
| zero | sign | `k.width <  target.width`（低于 2^(w-1) 的值符号扩展是恒等） |
| sign | sign | `k.width <= target.width`（高位全等于 bit w-1，而 bit w-1 在新字段里） |

第一版把 `sign -> sign` 直接判成恒真，被新增的性质测试抓住：两位值 `1` 满足 `sext2`，
但 `sext1(1) = 0xFFFFFFFF`。`TestExtImpliesIsSound` 现在枚举全部 (kind,width) 组合，
对每种组合取样值数值校验"丢掉这一对不会改变任何符合源状态的值"。

## 75. toscc-behavior（QEMU rv32）：`rir`、`scripting` 两个用例 `access fault`（2026-12-23）

跑 `python scripts\toscc-behavior.py --arch rv32` 报：

```
FAIL rv32 rir: rc=0 bad=['access fault']
FAIL rv32 scripting: rc=0 bad=['access fault']
```

同一套用例在 `TOSCC_NO_EXT=1`（扩展消除整体关掉）下**同样失败、同样两条**，因此与本轮
`rv32_ext.go` 的改动无关，是既有问题（QEMU rv32 上的 RIR8 / 脚本解释器路径）。AMX 段
另有 `csa: too many parameters at 11`（该测试脚本的参数个数超过 AMX 表的上限）。
这三条都不影响真板 CoreMark 判据，但 `toscc-behavior` 的 rv32 全表在修掉之前不能算绿。

## 76. toscc：删除死纯指令（已修，55608bc），以及它先写坏的两件事

`rv32DropDeadAlu`（`rv32_deadli.go`，门禁 `TOSCC_NO_DEADALU`）删掉"结果没人读"的纯
ALU 指令，复用 `rv32LiIsDead` 的活性搜索。它在真板上是**中性**的：CoreMark 少 33 条，
ticks 5754/5753/5754 → 5755/5754/5755，CRC 不变。进代码的原因是这一族死代码以后会继续
被折叠 pass 造出来，留着比每轮临时清理省事。两条踩过的坑：

1. **`sp`/`ra` 在 `ret` 之后是活的。** 第一版直接把 `li` 的判据套过来，而那条判据是
   "往后扫，遇到 `ret` 就算死"。对常量成立（`li` 没有源），对 ALU 就致命：函数尾声的
   `addi sp, sp, 80` 只被 `ret` 跟着，被删掉后每个函数返回时 sp 都偏移一整个帧。
   这一版**没有上板**，是对比汇编时看到 calc_func / cmp_complex / core_bench_list /
   core_list_init 的尾声 `addi sp` 全没了才拦下的。现在 sp/ra 直接排除，`ret` 分支里也
   补了 `ra`（`ret` 隐式读 ra，只看 a0/a1 不够）。
2. **指令可以读自己的目的寄存器。** `addi a4, a4, 4` 紧跟 `lh a4, 0(a0)` 时结果确实死了，
   但第一版用"候选指令不得读目的"来防坑 1，把这类也一起放过了；正确的判据只是"更新后
   的值没人读"。

同时修掉一个**构建不确定**的缺陷（同 commit）：`rv32PromoteLeafSaved` 用 `for reg :=
range saves` 遍历 map 分配 volatile 寄存器，顺序随机，同一份源码两次构建会给出
`mv a2, a0` 或 `mv a3, a0`。这就是第四十六轮留下的疑点——`cp5.tos` 14368 B、回退后重建
的 `base47.tos` 14366 B，同源码不同字节。排序后两次构建逐字节相同。它同时让
`TestPromoteLeafSavedDropsFrame` 变成偶尔红的 flaky 用例，已改成结构性断言（跟随重命名
检查每一处使用），不是放宽。

教训：**上板之前先比一次汇编**。这两个坑都在 `.s` 里一眼可见（少了一整排 `addi sp`、
函数体只剩 `ret`），代价是几十秒的 `git diff --no-index`；上板的代价是一次物理复位。

## 77. toscc：u16 计数器不再回绕截断会变慢（2026-12-23，实验，未进代码）

`core_bench_list` 内层循环的回边是 8 条：

```
.L3:
	slli a4, s4, 16
	srai a4, a4, 16      ; a4 = sext16(i)
	li   a5, 65535
	addi a4, a4, 1
	and  s4, a4, a5      ; i = (i+1) & 0xffff
	slli a4, s4, 16
	srai a4, a4, 16      ; sext16(i) 供比较
	blt  a4, s11, .L2
```

`and` 的作用是把计数器截回 16 位，但读 `s4` 的只有 `andi a3, s4, 255`（喂 `sh`）和这两对
`slli/srai 16`，全都会丢掉高半部分。于是试了一个 pass：函数范围内只要某寄存器的所有读者
都只观察低 16 位，就把 `and d, s, 65535` 降级成 `mv d, s`，让 copy 折叠把它吃掉。

- 触发 5 处（core_bench_list 的 s4/s0/s2 等），整份 coremark 少 36 条，回边 8 → 6。
- 真板：5754/5753/5754 → **5780/5779/5780**，CRC 不变。**慢 26 ticks**，已回退。

原因：去掉截断后，`addi s4, a4, 1` 直接写回环携带的寄存器，计数器更新落在比较的依赖链上；
带 `and` 的版本里 `addi` 写的是刚从 sext 出来的临时值，计数器寄存器本身可以更早稳定。
Hazard3 是顺序双发射、没有乱序执行，这种差别直接体现成 tick。

教训与 §72 同一类：**指令更少不等于更快**，判据只能是真板。这条也说明"把 u16 计数器
一直保持符号扩展表示"（clang 的做法）在本后端不是白拿的收益，真要做得连循环结构一起改，
而不是单点折叠。

## 78. toscc：`core_bench_state` 的 `xori`+`beqz` 折叠被寄存器压力挡住（2026-12-23，实验，未进代码）

`core_bench_state` 的两个按字节扫描循环，每字节是 7 条：

```
.L9:
	lbu  a4, 0(a7)
	xori t4, a4, 44
	beqz t4, .L12
	xor  a4, a4, s7
	sb   a4, 0(a7)
	add  a7, a7, s5
	bltu a7, s6, .L9
```

clang -O2 只要 6 条：它把 `li a4, 44` 提到循环外，循环内直接 `beq a5, a4, ...`。
于是写了一版 `rv32CmpConstLoops`：在循环前（最近的标号处）物化 `li T, K`，把
`xori D,X,K` + `beqz D,L` 换成 `beq X,T,L`（校验 `D` 在跳转后的直落路径上已死、
循环内无 call、`T` 覆盖整段区间）。两版实现（先复用 `rv32FindLICMLoops`，再换成自己的
"任意回边 + 最近标号"查找）都**一次也没命中**：

- 用 `rv32FindLICMLoops` 版：该循环是"顶部判出口"形状（`.L8: bgeu …; lw a7,84(sp); .L9: …`），
  头块最后一条不是条件分支，被 LICM 的循环识别直接排除。
- 换成自己的查找后仍不命中，原因不是循环识别，而是 **`rv32PickTRegs` 返回空**：
  `core_bench_state` 里 t0–t4 在区间内已被占用，t5/t6 在入口处仍活跃（`rv32HoistTLiveness`
  `live[hPos]` 命中）。整个函数没有一个可跨循环停留的 caller-saved 寄存器。

结论：这个差值不是指令选择的差值，是**寄存器分配的差值**。clang 的分配器把 `44` 常量和
循环内的其他值压进同一批寄存器，我们的后端在这个函数里把 10 个 s 寄存器 + 若干 t 寄存器
全数占满（`lw s5,108(sp)`、`lw s4/a7` 来回绕栈也是同一个成因）。要拿到这 1 条/字节的收益，
得先有"把循环内常量重新物化、腾出寄存器"或"按区间分配的 s 寄存器缩减"，属于分配器层面的
工作，不是再加一个 peephole 能解决的。

已整体回退（`peephole.go` 复原、`rv32_cmpconst.go` 删除），重建镜像与 `da5.tos` 同
SHA-256 `4E52A232…A5F03`。与 §77 合起来看：第 49、50 两轮分别从"计数器表示"和
"比较常量物化"两个方向逼近 `core_bench_state`，都被同一个原因挡住——**寄存器不够**。
下一步应从分配器入手，而不是继续找单点折叠。

## §79 掩码折叠与 store 前截断：指令更少但真板更慢（第 52 轮）

`rv32DropRedundantByteMasks`（zbits）在管道前段运行，而 `li T,65535` 这条常量是后段的
`rv32ForwardPoolLoads`（`lw r,K(sp)` → 常量本身）与扩展折叠造出来的，所以前段一次都命中
不了——`TOSCC_NO_ZBITS=1` 与默认构建在该轮逐字节相同即为证。补上"末段再跑一次 zbits"
之后，宽度传播仍缺 `ori`/小 `andi` 分支，补齐后才折掉 2 处（9411 → 9408 条）。

真板：`sw9` 5730/5730/5731 vs 该版 5757/5946/5947。同类变体"与 `sh` 同宽的掩码删掉"
（`sh` 自己就截断低半字）也是 5757/5757，两者合起来 5757/5757/5945。全部回退。

形态是 `lh a4,0(s8); li a5; addi a4,a4,1; and a4,a4,a5; sh a4,0(s8)` → 去掉 `li`+`and`。
两条指令更少，却落回 Hazard3 的装入-使用惩罚：load → 依赖 ALU → store 之间少了一条独立
指令。与 §77（u16 不截断，慢 26）同属"依赖链落在环携带寄存器上"的一类，这类改动**不能
用指令数预测 tick**。

第 52 轮最终只留下一条中性的改写：`lw`+`beqz` 落空侧对同一地址的重复读取折成 `mv`
（`rv32_reload.go`，`TOSCC_NO_RELOAD`），5730 = 5753→5730 基线持平，少一次访存。

## §80 toscc 前端两个静默错误代码（第 53 轮测量时撞到）

用 `core_bench_list` 的分片副本做动态测量时撞到，两处都不报错、只出错代码：

1. **未声明的函数名当值使用 → 地址发成 0。**
   `zz_split.c` 里调用 `core_list_mergesort(list, cmp_complex, res)`，而 `cmp_complex`
   未在该 TU 声明（`coremark.h` 里也没有）。后端生成 `li a1, 0`，板上
   `illegal instruction at 0x00000000`。补上 `extern ee_s32 cmp_complex(...);` 即正常。
   隐式声明至少应当按符号取址，而不是常量 0。
2. **`extern int a[];` 的下标访问读垃圾。** `m = g_masks[k]` 读出 `-268435456`；
   把同一组掩码改成函数参数传入就正确。函数内 `static const int m[] = {…}` 也触发过一次
   （改成参数后消失）。待复现最小例后再定位是 `extern` 不完全数组类型还是局部数组初始化。

## §81 汇编级"边事实"穿线必须把比较值当主体，不能把 `zero` 当寄存器（第 54 轮）

第一版 `rv32ThreadCondJumps` 用 `o[0]` 当"被测寄存器"，于是 `bge zero,s1,.L16` 的
主体被判成 `zero`，目标块首条 `bge zero,s3,.L15` 的主体也是 `zero` —— 两条都"测 zero"，
掩码一过就错误地把 `bge zero,s1,.L16` 改成 `bge zero,s1,.L15`（跳过了 `s3`/`s0` 两处
退出检查）。汇编 diff 上只有一行、CRC 在板上照样对得上（该路径当时没被 coremark 走到），
是比对汇编时发现的。

规则：分支先归一成 `(主体寄存器, taken 边的符号掩码)` —— `blt zero,r` 的主体是 `r`、
掩码是 `{>0}`，`bge zero,r` 主体是 `r`、掩码是 `{<0,==0}`，落空边取补集；两条分支的主
体 `sameReg` 且 `掩码 ⊆ 对方 taken 掩码` 才允许改目标。`zero` 只能出现在操作数位置，
不能进主体。
## §82 两条"少指令但不变快"的真板结果：`lhu` 槽重载的零扩展、RVC 全开（第 57 轮）

两个独立实验，都做了完整真板 A/B，结果都不是收益：

1. **删掉 `lw d,K(sp)` 之后的 `slli d,d,16` + `srli d,d,16`**（当该槽整个函数只被存过一次、
   且存进去的寄存器最后一次定义是 `lhu`，值本来就已零扩展）。`calc_func` 命中 1 处，指令
   9416 → 9414。真板 `t56` 5699/5699 vs `t57` 5700/5701 —— **慢 1~2 ticks（中性偏慢）**。
2. **打开 RVC**（去掉 `-no-rvc`）。镜像 22796 → 17500 B 裸文本、LZ4 14371 → 12446 B，
   CRC `e9f5,e714,1fd7,8e3a,4983` 逐位相同、`ok=True`（所以跨 PMP 分页取指**没有**炸，
   用户此前的"跨页指令"判断在这一版上不构成障碍）。但真板 `c57` 5725/5725/5726 vs
   `t56` 5699/5700 —— **慢 25 ticks**。压缩指令在这颗 Hazard3 上不划算，`-no-rvc` 保持。

两条都回退（代码与工作树均未留改动）。结论与 §77/§79 一致：**这个 coremark 上指令数
不是判据**，只有"热循环少一条 taken 分支"这一类结构改动能稳定换来 tick（54/55/56 轮
分别是 −10/−8/−11）。后续不要再在这条路上堆指令级微优化。

## §83 放宽 SSA/参数寄存器门限，真板明确更慢（第 58 轮，+133 ticks）

思路：`planSSARegs` 要 `cross[name]` 且 `score>=4`、`planParamRegs` 要动态使用次数 >=3，
于是 `calc_func`（每次比较被调用两次）把 info 指针和原始 16 位字各泄到栈上，而函数里还
有 7 个 callee-saved 寄存器没人用。把两个门限同时降到 2，`calc_func` 里两个值都进了寄存器
（`mv s3,a0` / `lhu s5,0(s3)`，尾部 `sh a2,0(s3)` 直接写），帧从"6 save + 2 spill"变成
"8 save"，函数体少 4 条。

结果：整份 coremark 指令 9416 → 9457（+41，多出来的 save/restore 摊到所有带调用的函数上），
真板交替 A/B `t56` 5699/5700 vs `t58` **5832/5832（+133 ticks，+2.3%）**，CRC 一致。

结论：**单次使用的值不该占 callee-saved 寄存器** —— 一次 save+restore 正好抵掉一次
store+load，而"多保存的寄存器"要付在每个调用上，`calc_func` 这种一进一出就被调上万次的
函数立刻亏。两个门限已回退，工作树未留改动。若要再动分配器，判据必须是"值的使用次数 ×
循环权重 > save/restore + 溢出差"，而不是"有空闲寄存器就放行"。
拆半 A/B（只放宽 SSA / 只放宽参数）没跑完：板子的 USB CDC 口在这一轮中途掉线
（`COM26` 消失，系统只剩蓝牙 COM5/COM6），需要重新插拔后再补。

## §84 死代码清扫跑到不动点、以及"跨 TU 外部函数就地内联"：两条都是真板负结果（第 59 轮）

1. **`rv32DropDeadAlu` 跑到不动点**（`TOSCC` 内部改动，未留代码）。单趟扫描留下成对的死链：
   `slli a2,s0,16` / `srai a2,a2,16` 里第一行的结果被第二行读，所以第一趟判它"活"；第二行被删
   之后第一行才死，但循环已经走过。改成最多 4 轮直到文本不再变短（删一个死写只会减少读，收敛
   性没问题）。整份 coremark 指令 9416 → **9410**，`calc_func` 那条尾巴上的 `slli a2,s0,16`
   确实没了。真板交替 A/B：`t56` 5699/5699 vs `t59` **5737/5737（+38 ticks）**，CRC 逐位相同。
   **少 6 条指令、慢 38 ticks**，回退。
2. **跨 TU（非 `static`）外部函数就地内联**（`TOSCC_INLINE_EXT` 实验，`TOSCC_INLINE_LIMIT`
   覆盖预算；`inline.go` 的门禁 `!callee.Private` 放宽成"允许但保留外置副本"）。动机是
   `calc_func` 在 coremark 里**不是 static**（`core_list_join.h` 声明 `ee_s16 calc_func(...)`），
   所以现有的单调用点内联永远碰不到它，而 `cmp_complex` 每次比较调它两次。预算 240、只内联
   "本模块被调 ≥2 次"的外部函数：`cmp_complex` 17 → 101 条（内联了一份 `calc_func`），
   整镜像 9416 → 9745。真板 `t56` 5699/5699 vs `em240` **7303/7303（+1604 ticks，+28%）**，
   CRC 一致。原因：内联后 `cmp_complex` 里两份 16 位值同时活着，槽分配把它们又撒回栈上，
   每次比较多付几次 `lw/sw`；`calc_func` 的 80 B 帧换成了调用者的帧增长，没有净收益。
   回退，`TOSCC_INLINE_LIMIT` 这个环境变量覆盖保留（默认不设 = 老行为）。

对照：clang -O2 的 `cmp_complex` 也只有 16 条、同样**不**内联 `calc_func`，它的优势全在
`calc_func` 体内（55 条 vs 我们 85 条）。所以"内联"不是这条路的答案，得让 `calc_func`
自己变短——第 59 轮因此改为收拾 u16 形状（`rv32FixU16Shapes`，见验收卡
`2026-12-23-toscc-rv32-u16-shapes-73e39c7.md`）。
## §85 "窄返回在 ret 处规范化"这条 ABI 约定：前提成立，但静态代价大于收益（第 61 轮）

想法来自第 60 轮末尾：`calc_func` 里 `call core_bench_state` 之后的
`slli s0,a0,16` / `srli s0,s0,16` 是对 `u16` 返回值的零扩展，只要全镜像都由 toscc 编译，
就可以把"1/2 字节返回在 `ret` 前已规范化"定为编译器的 ABI 承诺，调用点整套删掉。

实的做法有两半：

1. 在 emitter 的 `ret` 路径，对返回类型 1/2 字节的函数加 `slli a0,a0,32-8n` + `srli a0,a0,…`；
2. 新增 IR 遍 `dropNarrowCallZexts`，把"call 结果（Ty 为 1/2 字节）→ zext"这一步删掉。

结果：整份 coremark 指令 9405 → **9413（+8）**，`calc_func` 83 → 85。原因是第 2 半**一处也没命中**：
asm 里那两对 `slli/srli` 并不来自 IR 的 `zext`，而是 `store` 到一个**寄存器变量**（`regVar`）时
的截断（`rv32.go` 的 store 分支 `case 2:`），所以 IR 层看不到 `zext`，而第 1 半照付成本。
窄返回函数（多个 `ret`）比"被零扩展的调用点"多，静态上净亏。

进一步看：就算把第 2 半改成在 `store` 分支里"值是窄 call 结果就跳过截断"，`calc_func`
自身两个 `ret` 也要各付 2 条，仍然是零和；跨文件又无法只给"被这样用的函数"加规范化。

结论：**不做**，代码与工作树均未留改动（`narrowret.go` 已删）。`calc_func` 里那两对零扩展
留着；要继续压它，只能改 `calc_func` 自己的形状（帧、`li 65535` 掩码、`mv` 链），而不是靠跨函数的约定。
## §86 已知零位（KnownBits）掩码分析：更细的事实能删得更多，但删了就变慢；扩展掩码那一版还会算错（第 62 轮）

`rv32_zbits.go` 原来的事实只有三档（未知 / 8 位 / 16 位），所以
`(u16)((v & 15) | (v & 15) << 4)` 这种"两个都不是 8 位值、但 `or` 之后高 24 位必然为 0"
的形状永远认不出来，`li a5,65535` + `and` 就留在 `calc_func` 的热路径上。本轮把它换成
每寄存器一个 32 位"已知为零的位"掩码，外加 `li` 的常量事实，并加两条新规则：

1. `andi d,s,K` / `and d,s,m`（`m` 由 `li` 得到常量）在 `~K` 全部落在已知零位里时删掉（仅限 `d==s`）；
2. `slli d,s,k` + `srai d,d,k`：当 `s` 的最高 k 位已知为零时，符号扩展是恒等，两行全删。

静态结果确实更好：整份 coremark 9405 → **9388**（开启 `d!=s` 时改写为 `mv` 的那版），
`calc_func` 83 → 81，`calc_func` 里 `andi a4,a4,15` 直接把 `mv a4,s1` 吃掉了。

但**三处都上板验证不通过**：

| 版本 | 整镜像 | 真板 2000 迭代 | 结论 |
|---|---|---|---|
| HEAD `076ce35`（对照） | 9405 | 5690 / 5690 | — |
| 全开（含 `d!=s`→`mv`） | 9388 | 2229，CRC `d79d,cecc,36fa,b381` | **算错** |
| 只删 `d==s`、掩码限 255/65535 | 9401 | **5714 / 5715** | 正确但更慢 |
| 只删 `d==s`、掩码放开（15 等） | 9390 | 2229，CRC 同上 | **算错** |
| 关掉 `or/xor/slli/srli` 事实、保留寄存器形式 | 9405 | 5690 | 与对照完全一致（等于没生效） |

两个独立的结论：

- **扩展掩码那版是错的**，错在删除 `andi a2,a2,15`（`~15` 落在已知零位里的判断本身没错，
  按道理删掉是恒等变换），但删完之后下游的拷贝折叠 / 溢出槽传递把同一段代码重排成
  `and a2,a3,a5` + `andi s4,a2,15`，状态测试的 CRC 就变了。也就是说：**这个后端对
  "语义等价但少一条指令"的输入并不稳**，§72（`mv` 折进唯一消费者导致 CRC 全错）很可能是同一类问题，
  值得单独查一次，但现在不能带着它发布。
- 能通过正确性校验的那一档（9401，删 4 条）真板反而 **+25 ticks（5714/5715 vs 5690/5690）**，
  两条结果重复出现。这三条删除全在 `core_init_state` / `core_list_init` 的冷路径上，
  差别只能来自代码排布/对齐，不是指令数。按"每轮必须真板变快"的规矩，不采纳。

代码与测试全部回退（工作树干净）。**结论：不要再从"删掩码"这条路上找收益**；
`calc_func` 那 3 条（`li 65535`+`and`+`mv`）如果要动，得和"下游 pass 的稳定性"一起改。
## §87 把比较链的 default 分支提到链后（块搬移）：省 1 条 taken 跳转，但真板更慢，且和 sink/jdup 互斥（第 63 轮）

`calc_func` 的 switch 是 `beqz case0` / `beq case1` / `j default`，default 占 6/8 的调用，
却排在布局最末，每次调用都付一条 taken `j`。第 63 轮写了 `rv32PullDefaultArms`
（`rv32_layout2.go`）：若某块以无条件 `j T` 结尾、且块内含条件分支（即比较链末跳），
把 `T` 连同它的 fall-through 链（要求链尾是硬转移: `j`/`ret`/`jr`/`tail`）整体搬到
`j` 原来的位置并删掉这条 `j`。`calc_func` 83 → 82，整镜像 9405 → 9399。

踩到的两个建模错误（都已修，但记录在这里）：
1. `rv32BlockEndsFlow` 把 `call`、以及**条件分支**都算成"没有 fall-through"。用它的第一版
   把"以 `call` 结尾"和"以 `bnez` 结尾"的块当成链尾，链外的 fall-through 块被落在后面 →
   镜像上板直接复位循环（`t72/t73/t74` 全是这个现象）。正确判据只能是 `j/ret/jr/tail`。
2. 修好①之后仍然复位，是 `sink`/`jdup` 三个布局 pass 同时开启才复现（见下表）。

真板 A/B（2000 迭代，同一晚，CRC 全为 `e9f5,e714,1fd7,8e3a,4983` 除非注明）：

| 版本 | 整镜像 | 真板 ticks | 说明 |
|---|---|---|---|
| HEAD（sink + jdup 全开） | 9405 | **5690** | 对照 |
| 关 sink + 关 jdup | 14299 B | 5710 | 说明这两个 pass 本身值 −20 |
| 本 pass 开、关 sink + 关 jdup | 14338 B | **5737** | 比同条件的 5710 还慢 27 |
| 本 pass 开 + jdup | 14308 B | 5727 | 慢 |
| 本 pass 开 + sink | 14355 B | 5915 | 明显慢 |
| 本 pass 全开 | 14374 B | **复位循环** | sink/jdup 假设了旧布局 |

结论：**default 提前并不是收益**。`calc_func` 省下的那条 taken `j` 抵不过布局扰动对
`core_list_mergesort` 热循环的影响（这几轮反复看到：踩到 16 字节边界就是 ±50~200 ticks）。
代码已全部回退。

遗留（值得单独立项）：`rv32SinkColdArms` / `rv32DupJumpTail` / （新）块搬移三者
**假设互斥**：任何一个改变了块顺序，另两个就会生成错误代码（本轮是无限复位）。这两个 pass
目前都没有"输入布局已变"的自检，属于潜在缺陷，不只是性能问题。
## §88 跨基本块转发溢出槽：中性，删 store 反而 +25（第 64 轮）

`rv32ForwardSpillSlots` 只在直线区内转发，`calc_func` 里 `lh s3, 0(a0); sw s3, 24(sp)` 与其后
`.Lcalc_func_L7` 的 `lw s0, 24(sp)` 隔着 label，从不命中。第 64 轮写了
`rv32ForwardSpillsAcrossBlocks`：跨 label 记住 `slot -> reg`，把 `lw d, off(sp)` 改成
`mv d, src`；当该槽再无读者时删掉 `sw`。许可证是"搬运寄存器为 callee-saved 且整函数只写一次"，
调用不会改它，所以任何路径上它都还拿着那个值。

真板 A/B（2000 迭代，CRC 全为 `e9f5,e714,1fd7,8e3a,4983`，同一晚交替跑）：

| 版本 | 整镜像 | `calc_func` | 真板 ticks |
|---|---|---|---|
| HEAD `c404556`（对照） | 9405 | 83 | **5690 / 5690** |
| 转发 + 删 store（`t78`，14345 B） | 9393 | 82 | **5715 / 5715** |
| 只转发、保留 store（`t79`，14344 B） | 9393 | 82 | 5689 / 5689 / 5690 |

**结论：只转发是中性（±1），删掉那条 store 反而稳定 +25**，与 §86 完全同型——`calc_func`
少两条指令换来的只是布局位移。代码与测试全部回退，工作树干净。

这一轮真正的收获是三条正确性规则，任何"跨块转发/删除溢出槽"的实现都必须有：

1. **只有真被转发过的槽才允许删 store。** 第一版在"整函数该槽再无读者"时直接删 store，
   把 `main` 里 `sw a0, 28(sp)` 删了——紧接着 `addi a1, sp, 28` 把**内指针**传给
   `portable_init`，它在槽里写值。上板 `load access fault at 0x2002467c`。
2. **帧地址逃逸要按数据槽判。** `rv32EscapedFrame` 会把序言 `addi sp, sp, -N` 也当成
   "内指针外泄"（`ops[1]==sp`），整帧被判逃逸；需要一个跳过 `ops[0]==sp` 的变体。
   但反过来，`addi a1, sp, 28` 这种**真内指针**必须让该槽作废。
3. **跨 label 需要"入口边"检查，而不只是"寄存器只写一次"。** 逐条线性推进时，若某个
   label 有**落在 store 之前**的跳入边，该槽就不能带着走（那条路径上寄存器未必有值）；
   同一个槽在别的块里被**另一个**寄存器再写一次，也必须整函数作废（跳过后一次 store 的路径
   会读到前一个寄存器的值）。第一版缺这两条，CRC 算错（5715 以外还出现过 17144 ticks）。
4. 序言保存的寄存器在尾声被 `lw` 恢复，这条 `lw` 不是重新定义，否则 `stable()` 永远为假
   （`writes[s3]==2`，pass 一条也不生效）。判据：只跳过函数尾部那段纯结束序列里的 restores。

## §89 把 `addi base,K` 折进访问（末尾再折一次）：省 3 条热路径指令，真板仍 +18（第 65 轮）

`calc_func` 里有 `addi s11, s2, 56` … `call crcu16` … `sh a0, 0(s11)`，本该是
`sh a0, 56(s2)`。`rv32FoldAllocaAddrs` 在第 291 行就跑了，但**它折掉的东西被后面的
loop pointerisation 重新拆开**（实测：第 291 行的调试输出 `folds=1`、无 abort，最终 asm
里 `addi s11, s2, 56` 又回来了）。原因是那个 pass 只接受 caller-saved 指针（跨 `call` 会失效），
而这里 `s11` 是 callee-saved。

第 65 轮做了两件事：

1. 放宽该 pass：允许 **callee-saved 指针**（要求 base 是 `sp` 或 callee-saved），run 可以跨
   `call`，并用"整函数不再有别的读"作为交换条件；`sw p,off(sp)` / `lw p,off(sp)` 这种自身
   存/取不算"别的读"。
2. 在流水线**末尾**（对齐之前）再跑一次 `rv32FoldAllocaAddrs`，并在其后重跑一次
   `rv32DropUnusedSaves`。

真板 A/B（2000 迭代，CRC 全为 `e9f5,e714,1fd7,8e3a,4983`）：

| 版本 | 整镜像 | `calc_func` | 真板 ticks |
|---|---|---|---|
| HEAD `236e106`（对照） | 9405 | 83 | **5690 / 5690** |
| 末尾再折（`t81`，14341 B） | 9392 | 82 | **5725** |
| 再折 + 重跑 DropUnusedSaves（`t82`，14327 B） | 9390 | 80 | **5708 / 5709** |

**结论：`calc_func` 少 1~3 条（其中一条是热路径上的 `addi`，还省掉一对 save/restore）
换来 +18~35 ticks。** 与前几轮同型：这个 coremark 的 tik 不跟指令数走。代码全部回退。

遗留的有用事实（写给下一个改这些 pass 的人）：**`rv32FoldAllocaAddrs` 在第 291 行的结果
不可信** —— 后面的指针化会把它拆回去；要看它的真实效果，必须在流水线末尾再跑一次。

## §90 把跨调用槽搬进空闲 callee-saved 寄存器：单条 store/load 不值得（第 66 轮）

动机：`calc_func` 的 `val` / 字节值因为跨块（`cross`）永远拿不到寄存器，只能落槽
（`sw a0,20(sp)` / `sw s3,24(sp)`），而 clang 把同样的值放在 `s0`/`s1`。查过分配器侧：
`planBlockAllocCallSafe`（`ssa_alloc.go`）只在**块内**工作，`cross[name]` 直接被排除，
`slots.go` 给它们分配永久槽——这条线要动就得改槽布局 + 发射器两处，不是 peephole 能补的。

于是先做 asm 级替代：`rv32SlotToReg`，把"整函数只写一次、有 ≥2 个读者、未被窄访问/未逃逸、
且搬运路径上无外部入口"的槽搬进一个**整函数从未出现过的** callee-saved 寄存器，
槽本身复用为它的 save/restore（帧不长大）。

实测（`t83`，14362 B）：整镜像 **9405 → 9443（+38）**，`calc_func` 仍 83 —— 因为 `calc_func`
那两条槽各只有 1 个读者，达不到门槛，被提升的全是别的函数，纯亏 +2/函数。
`calc_func` 的两处 frame 往返本来就只有 1 store + 1 load（2 条），换成
`mv` + save + restore（4 条）账不划算。**代码已回退，不再走这条路。**

另外记一笔，避免下次重复劳动：`rv32_callarg.go` 里已经写明了**`lw a5,MEM` + `mv a1,a5`
折成 `lw a1,MEM` 是实测亏 26 ticks（5970 vs 5944）**，而我在 `core_list_mergesort`
里看到的"每元素多 2 条 `mv`"正是这个形状。也就是说：**归并热循环的每条指令都已经被
A/B 过，没有剩下的免费收益**；剩余差距不在这些形状里。

## §91 内联：抬 `TOSCC_INLINE_LIMIT` 中性，放行外部符号直接跑崩（第 67 轮）

用户提出"试一下内联"。内联框架本来就有：`inline.go` 的 `InlineSmall(m, limit)`，
`hotInlineLimit=240`，多调用点按 `size*n` 做预算；`main.go:627 inlineLimit()` 对 rv32
默认 **40**（`TOSCC_INLINE_LIMIT` 可覆盖）。

**实验 A（只抬门槛，不改代码）**：`TOSCC_INLINE_LIMIT=200` → `t84`，整镜像
9405 → **9291**，`calc_func` 仍在（它是外部符号，被闸门挡住）。真板
`t84 2000` = **5689 / 5689**（对照 `t63` 5689/5689）——**完全中性**：被多内联进去的
全是冷函数，热路径没变。

**实验 B（放行非 Private 被调函数）**：把 `step()` 里的闸门改成
`if !callee.Private && os.Getenv("TOSCC_INLINE_EXTERNAL") == "" { continue }`，
`removeInlinedAway` 仍只丢 Private，所以 out-of-line 副本保留、语义上安全。
用 `TOSCC_INLINE_EXTERNAL=1 TOSCC_INLINE_LIMIT=200` 编出 `t85`：
- `cmp_complex` 19 → **168**（`calc_func` 被内联两次），整镜像 **10500**（+1095），
  `calc_func` 符号仍在。
- 真板 `t85 2000`：**连续两次都没有 RESULT**，只吐一串乱码
  `[[[CTTIE[ICCMs[[[[E` 就回到提示符 —— 进程崩了（CDC 也被拖到
  `PermissionError(13,'连到系统上的设备没有发挥作用')`，需要等设备自己恢复/重开）。
  即"外部符号内联"这条路径本身有正确性缺陷，不只是一次跑慢。

**结论**：内联不是这个差距的来源，也和 clang 的做法不同 —— clang -O2 的
`cmp_complex` 只有 20 条、`calc_func` 61 条，**它压根没内联 `calc_func`**。
`inline.go` 的改动已回退，`TOSCC_INLINE_LIMIT` 默认仍 40。
留一条待办：外部符号内联的崩因没定位（闸门放开后 `cmp_complex` 里两份内联副本
与保留的 `calc_func` 之间有 ABI/分支标签问题？），要做得先有 asm 级 diff 和单测。

**判据备忘（写给下一次）**：`t85` 这次崩之前，整镜像 10500 条已明显比基线大；
这个 coremark 上"更大的代码"从未赢过，只有"热循环少一条 taken 分支"才稳定见效。

## §92 把 CRC 表的包装函数展成直排字节步（第 68 轮，收益 −111 ticks）

`§` 之前 `rv32CrcTableIdiom` 已经把 coremark 的位串 CRC 循环换成了查表（`crcu8`，10 条）。
但它的两个包装函数还在"调用它"：

| 函数 | 结构 | 静态 | 每次调用动态 |
|---|---|---|---|
| `crcu8` | 表查（叶子） | 10 | 10 |
| `crcu16` | 帧 + 池槽 + `call crcu8` + `j crcu8` | 15 | 15+10 = 25（+2 call/ret） |
| `crcu32` | 帧 + 2×`call crc16`（`crc16` 是 `j crcu16`） | 17 | 17+2×25 = 67 |
| clang -O2 | | 12 / 22 / 38 | |

`crcu16` 在 `calc_func` 里每次比较调一次，是热路径；`crcu32` 在 state 子基准的内循环里。
既然表查的每一步只碰 `a0-a3`、不读写内存，包装函数就是"N 个字节步直排"，没有理由留帧和调用。

新增 `rv32CrcUnrollWrappers`（`rv32_crc.go`），在表改造之后立刻跑：

- **结构识别**，不认函数名：函数体里所有 `call`/`j` 的目标都要能递归落到叶子上；没有分支；
  操作码只允许 `andi/or/xor/slli/srli/srai/add/addi/sub/and/sll/srl/mv/li/sw/lw`；
  `sw`/`lw` 必须是 `(sp)` 基址（重写会删掉它们，别处的 store 会丢副作用）；第一次调用前
  不许单方面覆盖 `a0`/`a1`（`andi a0,a0,255` 这种读-改-写可以）。
- **步数递归**：叶子 1 步，`crc16: j crcu16` 2 步，`crcu32` 两次 `call crc16` → 4 步；
  只有尾部 `j` 的纯转发函数（`crc16`）不重写。
- **重写**：整个函数体换成 N 段 `xor/andi 255/slli 1/add a2/lhu/srli 8/xor`，寄存器 `a4`
  保存入参、`a1` 累 crc、`a0` 出结果，进出各一条 `mv`，`ret` 结束。crc 进来先
  `slli 16/srli 16` 截成 16 位——和原来 `crcu8` 里那对移位等价。

真板（2000 迭代，交替 A/B，CRC 全为 `e9f5,e714,1fd7,8e3a,4983`）：

| 版本 | 整镜像 | `crcu16` | `crcu32` | 真板 ticks |
|---|---|---|---|---|
| `t63`（HEAD 对照） | 9405 | 15 | 17 | **5690 / 5690** |
| `t86`（本轮） | 9431（+26） | 21（动态 −6） | 37（动态 −30） | **5579 / 5579** |

**−111 ticks（−1.95%），对 clang -O2 从 1.266× 到 1.241×。** 这是第 60 轮以来第一条
真正见效的改动，而且它和 §85–§90 那些"静态指令数更少反而更慢"的实验不同：
这次省的动态指令在**内层**（每次比较、每个 state 元素），不是靠排布。

两条踩坑记录（写给下一个改这个 pass 的人）：
1. 操作码白名单漏了 `and`，`crcu32` 的 `and a0, a0, a5` 直接让识别失败——**白名单要走
   真实 asm 全覆盖**，别凭源码想象。
2. 识别函数的返回值一开始把"是否出现过 `call`"当成 ok 用，于是纯转发者
   `crc16: j crcu16` 永远进不了步数表，`crcu32` 一直数不到 4 步。**"形状认得"和
   "值不值得重写"是两件事，要分开返回。**

单测：`TestCrcUnrollWrappers`（识别 + 帧/调用必须消失）、`TestCrcUnrolledBodyMatchesSteps`
（用一个只认 mv/la/slli/srli/xor/add/andi/lhu 的小寄存器机跑生成的 body，与"链式表步"
逐值比对；这一步能把任何寄存器/移位错误抓在编译期，不用上板）。

## §93 末尾补一次死 ALU 清扫不值得；叶子函数返回不再跳到共享尾声；`-Oz`/`-Os` 都不是杠杆（第 69–70 轮）

三件事，一负两中性，一行是真的：

### 1. 末尾重跑 `rv32DropDeadAlu`（负结果，已回退）

动机：`calc_func` 尾部有一条死 `slli a2, s0, 16`（`a2` 紧接着被 `and a2, s3, a5` 覆盖）。
既有 `rv32DropDeadAlu` 在流水线中段跑，可它后面的
`rv32FoldHalfwordSwap` / `rv32FoldReloadAfterBranch` / `rv32ThreadCondJumps` /
`rv32SinkColdArms` / `rv32DupJumpTail` 又会把复制、下沉出来的死指令带回来。于是在
`rv32DupJumpTail` 之后再补一次清扫。

- 只补 `rv32DropDeadAlu`：`TestPeepholeKeepsZeroReadByLaterInstruction`、
  `TestPeepholeKeepsImmediateUsedTwice` 失败——**第二次 `rv32DropDeadLi` 会级联**：
  DeadAlu 把 `add t0,t0,t1` 判死删掉之后，`li t1, 4` 才变成死码，`TOSCC_DBG_DEADALU`
  直接打出 `deadalu: drop [add t0,t0,t1] / deadli: drop [li t1,4]`。改成只重跑 DeadAlu 后全绿，
  而那条 `slli` 照样被删（`t87` 9428 条，−3）。
- 真板 `t87` = **5605 / 5789** vs `t86` 5579：**不回本，第二档还慢 210 ticks**。回退。

### 2. 叶子函数返回：`j .Lret_fn` → `ret`（第 70 轮，−6 ticks）

发射器给每个函数一个共享尾声，返回是 `j .Lret_<fn>`。尾声只有一条 `ret` 时（无帧、
无 save），这条跳转什么也没买到：每次调用多一条 taken 分支、多一条指令，而且该函数
所有返回点最后都落到同一个 `ret` 地址。

新增 `rv32InlineLeafRet`（`rv32_leaflen.go`），挂在 `rv32DupJumpTail` 之后：

- 只认"标号 + 可选 `.balign` + `ret`"的三行尾声，**带帧 teardown 的一律不动**——把
  N 条 restore 复制到返回点等于用一条跳转换 N 条指令，动态更亏。
- `j .Lret_x` → `ret`；若该 `j` 正好落在尾声前（fall-through），整条删掉。
- 尾声只在两件事同时成立时删除：没有别的指令再引用它（条件分支不行），且**重写后的**
  流里它前面最后一条指令是无条件跳转或 return（不能用原始流判——被删掉的 fall-through
  `j` 恰恰会把块打开，这一版第一稿就在这上面写错了，单测 `TestInlineLeafRetKeepsFallThrough`
  抓出来的）。
- 顺带把要删的标号前面的 `.balign` 一起删掉。

命中面：整镜像 `j .Lret_` 97 → 90，`core_list_find` 两处（它是无帧叶子，每节点调一次）。
真板交替 A/B 三轮：`t86` 5580/5579/5579 → **`t90` 5573/5573/5572（−6~7 ticks）**，CRC 逐位相同。
静态条数不变（`j`→`ret` 是一比一），省的是动态那条 taken 分支。

顺带修正一条观测习惯：**紧跟 `tosput` 的第一次运行会偏快**（`t90` 首跑 5573，之后出现过
5757；`t87` 首跑 5605 之后 5789），所以 A/B 必须"同一会话内交替、各跑 3 次"，否则会
把刷机后的第一跑当成稳态。`t86` 三轮 5580/5579/5579 是本轮基准。

### 3. 代码体积不是差距来源（`-Oz` / `-Os` 实测）

曾怀疑 22% 的均匀差距来自 XIP 取指：toscc 的 asm 文本 336 KB vs clang 282 KB（+19%），
且我们把 `matrix_mul_matrix` 展开 4×、`core_init_state` 展开 16×。实测否定：

| 版本 | 展开 | 镜像 | 真板 ticks |
|---|---|---|---|
| `t86` | 16× | 14351 B | 5579 |
| `t88`（`-Oz`，不展开） | 1× | 13969 B | 5746 / 5746（慢 167） |
| `t89`（`-Os`，≤4×） | 4× | 14254 B | 5589（慢 10） |

**展开是净收益**：不展开省下 382 B 静态代码，换来 +167 ticks，说明这里的瓶颈是循环
开销而不是取指带宽/流水线填充。`-Os` 与 `-Oz` 都不是杠杆，默认 `-O2` 保持 16× 展开。

## §94 为什么 `copy_info` 从来不被内联：不是尺寸，是 `private=false`；放行外部符号仍有崩溃（第 71 轮）

动机：`core_list_insert_new` 是我们 47 条、clang 24 条的函数，每迭代调 1000 次。
差在它调用 `copy_info`（一个 5 条的两 store 辅助函数）：因为那次调用，整个函数要
存 `ra`、要 64 B 帧、要把 `a0/a1/a4/a5` 四个入口参数各存一次再读回来。
把 `copy_info` 内联进来，这个函数就变成叶子——`ra` 不存、帧缩到 48 B，47+6 → 39 条动态。

**但内联器从来没考虑它。** 为了不靠猜，给 `InlineSmall` 的 step() 加了一条 gated 打印
（`TOSCC_DBG_INLINE=<callee>`）：

```
inline copy_info in core_list_insert_new: private=false variadic=false n=1 size=7
  hot=false recursion=false ret=void ops=2 params=2
```

`size=7`、`n=1`、不是递归、不是可变参——唯一原因就是 **`private=false`**。
`user/coremark/core_list_join.c:145` 的 `void copy_info(...)` 没有 `static`，goc32 按
外部链接标记，而内联器对非 static 一律 `continue`（外部符号可能被别的目标文件引用，
删掉不安全）。

正确的做法不是"禁用"，而是**只复制、不删除**：定义留在模块里，别的目标文件照样能链。
于是加了一条极窄的规则 `externalCopyOK`（`inline.go`）：单个调用点、≤12 条 IR、
地址从未被取。落在 `removeInlinedAway` 之外，定义一定保留。

结果（`TOSCC_EXTINLINE_ONLY=copy_info`，镜像 `t93`）：

- `core_list_insert_new`：64 B 帧 → 48 B，`ra` 不再存，`call copy_info` 消失，
  47 → 39 条；`call copy_info` 只剩定义处一个。
- IR 克隆本身是对的（`TOSCC_DBG_INLINE_CALLER=core_list_insert_new` 打的
  `inl1.entry/inl1.cont` 与手工推演一致，参数 `%p1` 绑定正确）。
- 真板：**`t90` 5573 / 5756 / 5574 vs `t93` 5573 / 5574 / 5574 —— 中性**。
  每迭代省 14 条、1000 次调用，真板零收益。这是"指令数不是判据"的又一例，
  也说明 init 阶段不是热点（`core_bench_list` 分项里 listinit 只占 131/5733）。

**但把规则放开到所有外部符号就会崩**（`TOSCC_EXTINLINE_ONLY='*'`，镜像 `t92`）：
真板上 CoreMark 打完横幅就不再出数，串口开始无限吐 `0xEF` 字节，和 §67 的
`[[[CTTIE[ICCMs[[[[E` 是同一类故障（进程跑飞、CDC 被拖挂，重插/重开端口才恢复）。
本轮命中的三个复制点是 `copy_info`（core_list_join）、`crcu16 → crc16`（core_util）、
`strnlen → ee_vsprintf`（ee_printf）。只开 `copy_info` 正常，全开崩，所以缺陷在那两个
复制点里，还没定位。

因此这条规则**默认关闭**，只留一个按名字打开的探针：

```
TOSCC_EXTINLINE_ONLY=copy_info toscc.exe -target rv32 -no-rvc -tos . -o out.tos user\coremark
TOSCC_EXTINLINE_ONLY='*'                    # 复现崩溃
```

关闭状态下镜像与 `t90` 逐字节相同（`t95` 与 `t90` SHA-256 相等），默认路径不受影响。
新增单测：`TestInlineSkipsExternalByDefault`、`TestInlineCopiesSmallExternal`、
`TestInlineSkipsLargeExternal`、`TestInlineSkipsMultiSiteExternal`。

下一步的入口很清楚：`crc16` 里那条被复制的 body 出现了 `sw a0, 0(sp) # goc32pool`
——**池槽**。`crcu16` 被复制进 `crc16` 后，帧里同时要放"池常量"和普通 spill，
怀疑是池槽与帧布局在"函数体在池扫描之后被改写"时的时序问题；`strnlen` 那条则
形如 `mv s11, s4` + `lw s6, 120(sp)`，像是同一个根因（参数/池槽取值落在错误位置）。

## 95. ARM（Cortex-M33/Thumb-2）后端起步：宽 PUSH/POP 序言（真板数字 NOT RUN）

RV32 的边际收益已经到 1.240×，第 72 轮起转向 ARM 后端。先把"和 clang 的结构差"
量出来（同一次 `-O2`、同一份 coremark 源码，函数体指令数）：

| 函数 | toscc | clang | 差 |
|---|---|---|---|
| `calc_func` | 110 | 52 | +58 |
| `core_init_state` | 197 | 99 | +98 |
| `core_list_mergesort` | 194 | 104 | +90 |
| `crcu8` | 65 | 7 | +58 |
| `core_list_insert_new` | 55 | 25 | +30 |
| `cmp_idx` | 30 | 9 | +21 |
| `core_bench_list` | 187 | 442 | −255 |
| `matrix_test` | 88 | 1551 | −1463 |

`core_bench_list` / `matrix_test` 反而比 clang 小得多（clang 把后者整个展开到 1551 条），
所以 ARM 这边的静态指令数和 RV32 一样不能当判据。真正的结构差是**序言/尾声**：
`calc_func` 开头是 7 条 `str r5..r11` + `mov r3, lr` + `str r3`，结尾 7 条 `ldr`，
clang 是 `push.w {r4-r8, lr}` / `pop.w {...}` 两条。

**根因**：`arm.go` 的 PUSH 路径（`e.pushRegs`）原来只认 r4-r7（那段判断用字符串比较
`r < "r4" || r > "r7"`，`r10 < r4` 因此必然 miss），一旦分配器用到 r8+ 就退回"一寄存器
一条 STR/LDR"。**改动**：`armPushReg` 放行 r4-r11（r12 仍然不行，它是调用者保存、
调用后重载），列表按 r4..r11 升序拼，`lr` 收尾；寄存器清单里出现 r8-r11 时由汇编器
自动选 32 位编码，文本层仍是 `push {…}`/`pop {…}`，所以 `arm_frame`、`arm_shrinkwrap`
等按文本解析的 pass 不受影响。

`goc32/internal/as/thumb.go` 原来只实现 T1 编码（r0-r7 + lr/pc），遇到 r8 就报
`push cannot move r8`（`user/lib.c:637` 先撞上）。补 T2：
`push` = `0xE92D | lr<<14`，`pop` = `0xE8BD | pc<<15`，16 位清单字段使用 `1<<n`；
非 Thumb2 架构仍报错。字节与 clang 对照（`pushchk.o` 的 `.text`）：
`2d e9 f0 4f` / `bd e8 f0 8f` / 16 位 `f0 b5` / `f0 bd` 全部一致。
新增单测在 `TestThumb2Encodings`（7 条：16 位、宽、只含高位寄存器、`pop` 变体）。

效果（静态、coremark ARM）：`calc_func` 110 → 94，`core_list_mergesort` 194 → 176，
`core_bench_list` 187 → 169，`matrix_test` 88 → 76，`crcu8` 65 → 57；
镜像 `a1` 13283 B → `a2` 12685 B。`calc_func` 现在是
`push {r5-r11, lr}` / `sub sp, #48` … `add sp, #48` / `pop {r5-r11, pc}`。

**真板数字 `NOT RUN`**：ARM 性能只能用 ARM 镜像量，而当前板子跑的是 RV32 镜像；
RP2350 换镜像必须 BOOTSEL（固件没有 1200-baud、也没有 bootsel 命令，板上没有 SWD 探针），
本轮这一侧拿不到授权路径，所以 T1/T2/T3 全部 `NOT RUN`。镜像 `build/tinyos-atk-dnr2350am-smp.uf2`
（用户程序 clang `-O2`，即 `/bin/coremark` 为 clang 基线）与 `build/opt/a2.tos`
（toscc，推 `/tests/a2`）已就绪，等板子进 ARM 后第一件事就是交替 A/B。

**ARM 的正确性可以不上板就验（本轮发现，以后每轮都先用它）**：`qemu-mps2`
（Cortex-M3）跑得动 toscc 的 `thumbv8m.main` 目标码，而且
`files.local/bin/<name>` 会被 `collectFiles` 装进 ramdisk，所以：

```
copy build\opt\a2.tos files.local\bin\aimark
go run ./cmd/tos build -target arm          # 必须显式 build，见下
go run ./cmd/tostest smoke -target arm -commands "aimark 100"
python scripts\toscc-behavior.py --arch arm
```

`aimark 100` 的 `seedcrc/crclist/crcmatrix/crcstate/crcfinal` 与同镜像里 clang 编的
`coremark` 逐位相同（`0xe9f5 / 0xe714 / 0x1fd7 / 0x8e3a / 0x988c`），
`toscc-behavior.py --arch arm` 全绿（csc/rvm/rcc、coremark、floattest、mbench、smp、csa/pvm）。
**注意 `tostest smoke -target arm` 不会自己重建镜像**：它直接开
`build/kernel-arm.elf`，不先跑 `tos build` 就会用到几天前的旧镜像（本轮第一次就踩了，
表现为 `unknown applet aimark`）。QEMU 的 `ticks`/`iterations/sec` 一律不作性能判据。

下一步候选（都还没做）：`uxth`/`sxth` 冗余消除（`ands r0, r8, #7` 后面还跟 `uxth`，
整镜像 6 处 `ands` 前驱）、`asrs`+`ands` → `ubfx`（5 处）、矩阵内层循环的展开度
（clang 把 `matrix_mul_matrix` 展到 225 条、`matrix_test` 1551 条，我们 67/88 —— 这是
ARM 侧**最大的一处结构差**，但展开度必须在真板 A/B 上选，QEMU 定不了）。

## 96. ARM：CRC-16 位循环 → 字节查表（`crcu8` 57 → 8 条）

clang 在 ARM 上把 CoreMark 的 `crcu8` 编成 8 条查表指令（`movw/movt :lower16:.L.crctable` +
`ldrh.w`），我们是 57 条的位循环、每比特三条分支。RV32 早就有这个变换
（`rv32_crc.go`，`TOSCC_NO_CRCTABLE` 关），但那是针对 RV32 文本形状写的，ARM 侧没有。

恒等式和表都是同一份（同一段 C 源码、同一个 0x4002 反射多项式，见 `rv32_crc.go` 开头的
推导，`TestCrcTableMatchesBitLoop` 已在 RV32 侧逐值证明），所以只补一个 ARM 形状的识别器
`arm_crc.go:armCrcTableIdiom`，复用 `rv32EmitCrcTable()` 的 256 项半字表：

```
eors r2, r0, r1 / uxtb r2, r2 / ldr r3, =__toscc_crc16_tbl
ldrh r2, [r3, r2, lsl #1] / lsrs r1, r1, #8 / uxtb r1, r1 / eors r0, r2, r1 / bx lr
```

`uxtb r1, r1` 是 RV32 版 `slli 16 / srli 24` 的对应物：调用者传进来的 `crc` 高位可能是脏的，
截成 16 位再取高字节。

**门禁**（都是必须项，缺一不动）：函数体里没有 `bl`/`blx`（否则 `bx lr` 回不到调用者）、
序言没有把 `lr` 推进栈、尾声没有 `pop {..., pc}`；并且命中位循环的常量
`#16386`(0x4002) + `#32767`(0x7FFF) + `cmp ..., #8`。只重写整个函数体（保留 `.type`/
`.globl`/标签/`.size`），只用调用者保存的 r2/r3。

本轮位置在 `emitFunc` 的所有 peephole **之前**：后面的展开/指针化会把这个循环改形状。
表在文件级只发一次（`e.crcTable` + 文本里已有标签的判断）。

效果（ARM coremark）：`crcu8` 57 → 8 条，整镜像 11938 → 11889 条，镜像 12685 → 13104 B
（多出的 419 B 是 512 字节表被 LZ4 压过之后）。单测 5 条（重写、非叶子跳过、存了 lr 跳过、
无位循环跳过、`TOSCC_NO_CRCTABLE` 关）。QEMU(mps2) 侧 CRC 与 clang 版逐位相同，
`toscc-behavior.py --arch arm` 全绿。真板数字见 §97：**10812 → 8229 ticks（−23.9%）**。

## §97 toscc ARM 真板基线（2026-12-24 首次可信数字）

板子 ATK-DNRP2350AM，Cortex-M33×2，ARM SMP 镜像
`build/tinyos-atk-dnr2350am-smp.uf2`（用户程序 clang `-O2`，`/bin/coremark` 即基线），
串口 COM26。CoreMark 2000 迭代，tick 1 kHz，同会话交替各 3 轮，波动 ≤2 ticks：

| 版本 | ticks | vs clang -O2 |
|---|---|---|
| clang -O2 | 4086 | 1.000× |
| `a1` 第 72 轮宽 PUSH/POP 之前 | 10846 | 2.654× |
| `a2` 宽 PUSH/POP | 10812 | 2.646× |
| `a3` + CRC 查表（§96） | 8229 | **2.014×** |

三点结论：

1. **ARM 的差距远大于 RV32**：RV32 在同一晚是 5573 vs 4495 = 1.240×，ARM 现在是 2.014×。
   说明 ARM 后端缺的不只是零星 peephole，而是 RV32 已经积累的那一批循环级变换
   （指针化/展开/帧收缩）在 ARM 侧要么没开、要么没命中。
2. **序言/尾声基本不值钱**：宽 PUSH/POP 把 14 条 `str`/`ldr` 压成一条，静态看起来很大，
   真板只有 −0.31%。ARM 上"少一条指令"和"少一次内存往返"必须分开算。
3. **一个热函数的算法级替换能吃掉 24%**：`crcu8` 位循环→查表。ARM 上每比特三条分支的
   代价比 RV32 更贵（Thumb-2 分支 + 流水线），所以同一个变换在 ARM 的收益比 RV32 大
   （RV32 侧当时是 −111/5579 ≈ 2%…… 这提示 ARM 还有别的"算法级"机会）。

刷机与取数流程（含"不要 kill 持 COM26 的进程"这条坑）见
`docs/acceptance/2026-12-24-toscc-arm-wide-push.md` 末节。





## §98 ^C 杀掉内核线程 `usbpump`（已修）

**症状**：提示符下按 ^C，板子的 USB CDC 立刻死，主机侧 COM26 从此 `Access denied`，
只有断电重插才好；`/proc/ktask` 里 `usbpump` 消失。

**根因**：`process_ctrl_target()` 第三级回退挑"优先级最高的可运行任务"作为 ^C 目标，
`usbpump`（内核线程，`process_ktask_create("usbpump", usb_pump_task, ...)`，
在 `board/rp2350-generic/platform.c`）优先级高于 shell，于是提示符 ^C 就打在它身上；
`process_signal()` 当时只拒绝内核线程的 SIGSTOP/SIGCONT，SIGKILL 放行。

**修法**：`process_ctrl_target()` 新增 `ctrl_user_target()`（只认 `proc != NULL` 且非
`init_proc`），三条来源全部过滤、回退循环加 `!p->proc`；`process_signal()` 在解析出
victim 后立刻拒绝 `!victim->proc`（纵深防御，`kill(2)` 同一入口）。

**副作用纠正**：本轮早前把"串口 Access denied"归因为"kill 掉持有 COM26 的主机进程"，
是错的——那些 ^C 是 `runline.py` 超时自己发的。以后跑板子 A/B 的 runner 不要在超时后
补发 `0x03`（`%TEMP%\runq.py` 就不发）。

**没做**：T4 soak 没跑（改动只碰信号目标选择）；RP2040 的 `scripts/rp2040/accept.py`
本轮无板可跑，记 `NOT RUN`。卡片见 `docs/acceptance/2026-12-24-ctrl-c-kernel-thread.md`。

## §99 ARM 帧地址临时折叠与 slot 转发逃逸漏洞（已修）

**做了什么**：`armSpAddrFold` 把 `add rT, sp, #K` + `ldr/str [rT]` 折成 `[sp, #K]`；
`armSlotForward` 的死存储判据补上"地址逃逸"——以前只统计本函数内的 load，`add r1, sp, #4`
把槽地址交给被调函数时那次读是看不见的，折叠后 store 被整条删除，`crcfinal` 从 0x4983
变 0xcc42。现在凡 `add rX, sp, #off`（非 r4）出现即标 `used[off]`，r4 窗口里的非访问性
r4 引用同样处理。

**真板**：a3 8226 → a8 8199（只折 load）→ a9 8197（含 store）。收益很小，但那是**正确的
起点**：store 侧此前是被一个 miscompile 挡住的。

**否掉的实验**：回边复制 header 测试（`.Lhdr: ldr/ldrb/cbz` + `b .Lhdr` → 回边放 `cbnz`）
在测试是访存时净打平，真板反而 +2.4%（8396），整段回退不留代码。寄存器 `cmp` 的形状
`armRotateLoops` 已经覆盖。

**下轮落点**：热循环 14 条 vs clang 11 条，差在两处——帧内数组基址每迭代重算
（`add r0, sp, #48` + `adds r4, r0, r10, lsl #2` vs clang 的 `ldr.w r2, [r7, r0, lsl #2]`）、
以及调用结果先 `mov` 到变量寄存器再用。根因是 8 个被调保存寄存器被变量占满，没有余量放
一个帧基址：要么让 r0-r3 参与"不跨调用"的短活区间，要么让帧内数组基址参与 hoist 竞争。

**没做**：`armFoldAddrBases` 仍显式跳过 `base=="sp"`，与新 pass 职责相邻，边界待合并。

## 100. toscc/ARM：叶子函数免序言（第 75 轮，`ARM_LEAFREG`）

无 `bl`/`blx` 的函数不再保存任何被调保存寄存器、也不再有栈帧：`push`/`pop`
列表整体改名到 body 未提及的调用者保存寄存器，`push`/`pop` 与 `sub sp`/`add sp`
对齐对一起删除，`pop {..,pc}` 换成 `bx lr`。三个硬条件——改名必须全部成立
（部分改名会改 push 尺寸，破坏已算好的 `[sp,#k]` 与 8 字节中断对齐）、body
不得访问任何 `[sp`、目标寄存器必须是低位（`r12` 会被 `movs`/`cbz` 拒绝，
所以候选池是 `r3/r2/r1`）。开关 `TOSCC_NO_ARMLEAFREG`。

真板：8197 → 8184（−13 ticks，CRC 0x4983 不变），push 计数 230→224，
`core_list_reverse` 完全无序言。同轮放开 alloca 基址参与 GEP 融合（值 ~6 ticks）。

**负结果（已整段删除）**：`armInvertBranches`——把 `b<cond> .Lthen` + `b .Lelse`
+ `.Lthen:` 反转成 `b<!cond> .Lelse` + `.Lthen:`，CoreMark 里 25 处。文本只缩
19492→19332 B（反转后的条件跳转超出 ±127 窄编码被汇编器放宽成 32 位），真板
a16 8198/8198 对 a15 8184/8185，**稳定慢 14 ticks**。结论：在这个目标上做分支
反转必须保住窄编码，且即便保住也不便宜。

**下轮落点（未变）**：`core_bench_state` 热循环仍是 14 条 vs clang 11 条，
差在"帧内数组基址每迭代重算"与"调用结果先 mov 到变量寄存器"；根因是 8 个
被调保存寄存器被变量占满。下一个可试的方向是让 r0-r3 参与不跨调用的短活区间。
`core_state_transition`（每字节调用一次）仍有 `str r0,[sp,#16]` / 紧随
`ldr r0,[sp,#16]` 的参数落栈-重载，说明入口块的 SSA 全局寄存器分配没有覆盖到，
是比比较链更值得动的一处。

## 101. toscc/ARM：循环不变量外提（第 76 轮，`ARM_LOOPHOIST`）

按回边识别最内层循环，把 `mul` / `adds` 形式的循环不变量提到循环外。守卫是
"循环内该目的寄存器的写只有这一条、源寄存器循环内不被写、无外部侧入口、无调用"，
`adds` 另需在插入点与首个条件跳转之间有置标志指令。真板 8185 → 8171（−13 ticks）。

**负结果（均已删除，代码零残留）**：分支反转（25 处，条件跳转被迫放宽成 32 位，
+14 ticks）、参数寄存器阈值 3→2（`core_state_transition` 的参数进 r9，省掉两条
`[sp,#16]` 访问，但多一对 callee-saved push/pop，+12 ticks）、
`adds rT, rB, rI, lsl #k` 折进寻址模式（热点处三个操作数互相覆盖，零命中）。

**下轮落点**：`matrix_mul_matrix` 内层循环 13 条 vs clang 的 9 条量级，差在
寄存器不够用——`i*N`、`&C[i*N+j]`、`k*N+j` 三个中间量加上累加器把 r0-r4 占满，
外提不动；真正要做的是归纳变量强度削减（把 `mul`/`add` 链换成指针自增），
现有 `armPointerizeLoops` 认不出这个形状。`core_state_transition` 的 7 路比较链
（每字节一次）也需要 switch 跳转表才能压下去。

## 102. toscc/ARM：冗余零/符号扩展消除（第 77 轮，`ARM_EXTEND`）

`trunc` 到 i16/i8 与符号扩展都由发射器显式生成，于是"上一条指令已经保证范围"
的值会被再扩展一次（`ands r0, r0, #127` + `uxth r0, r0`）。`armDropRedundantExtend`
在同一基本块内回看至多 8 条找定义：`ands` 掩码够窄、`uxtb` 之后再来 `uxth`、
`ldrb/ldrh/ldrsb/ldrsh` 之后的扩展都删。16 位 UXTB/UXTH 不置标志，ARMv7-M
也没有置标志形式，删掉不会影响后续条件跳转。真板 8171 → 8166（−5 ticks）。

**负结果（已删除，代码零残留）**：标签透明槽转发——`armSlotForward` 遇到
"没有分支能跳到"的标签时不清缓存，本可省掉函数入口 `str r0,[sp,#36]` /
`ldr r0,[sp,#36]` 这类成对访问（静态少 367 条指令、84 字节），但真板
a24 = 8186/8188 对 a25 = 8166/8168（各跑两次），**+19 ticks**。

**下轮落点**：`ldr rT, [sp, #K]` 在循环体内重复出现、而该槽在循环内不被写
（CoreMark 里 349 处，`core_matrix` 19、`core_list_join` 24、`core_state` 6），
最热的 `matrix_mul_matrix_bitextract` 内层每轮都 `ldr r3, [sp, #36]` 重新载入
B 指针——可以把这类载入提到回边区域之前，条件是目标寄存器在区域内除这些载入外
不被写、槽不被写、区域内无调用。再往后才是归纳变量强度削减与 switch 跳转表。

## 103. toscc/ARM：循环内帧重载外提（第 78 轮，`ARM_SPHOIST`）

发射器把放不下的值存进帧槽，再在循环体里每次重载。最热的
`matrix_mul_matrix_bitextract` 内层每轮都 `ldr r3, [sp, #36]` 重新取 B 指针，
`armHoistLoopSlotLoads` 在回边区域内确认"槽不被写、rT 的写只有这些载入、
首个载入前无人读 rT、无逃逸/调用/外部侧入口"后，把它提到回边目标之上。
真板 8167 → 8145（−22 ticks）。全程序只命中这一处——**这个循环一条指令
约值 11 ticks**，是后续所有优化的基准。

**下轮落点**：该内层每轮 21 条（unroll×2），clang 同量级 9 条。可直接拿下的
还有三处形体冗余：`mul r0, r4, r12` + `mov r10, r0`（结果改名）、
`mov r1, r0` + `ldrsh r12, [r3, r1, lsl #1]`（寻址索引）、
`mov r1, r0` + `mla r0, r4, r1, r12`（三操作数重叠）。再往后是 `mul r2, r7, r6`
折进 `mla`，以及归纳变量强度削减。

## 104. toscc/ARM：`mov` 拷贝前送与生产者改名（第 79 轮，`ARM_MOVPROP`）

发射器习惯"算到固定 scratch 再搬到分配器指定的家"，于是 `mov` 泛滥。
`armPropagateMoves` 认两种形体：`mov rD,rS` 的唯一消费者把 rD 用作寻址索引
或 `mla` 的乘数/累加槽、且 rD 之后已死 → 消费者直接读 rS；`mul/mla/mls rS,...`
紧跟 `mov dst,rS` 且 rS 之后已死 → 生产者目的改成 dst。死性判定
`armDeadAfter`：块内见到对该寄存器的写即死，走到标签/分支时只有易失寄存器
（r0-r3/r12）算死，callee-saved 必须显式写（循环回边可能跨迭代读）。
真板 8145 → 8028 → 7986（−117、−42），热循环 18→15 条/副本。

**下轮落点**：热循环剩下的冗余是 `(x>>k)&m` 这种位域提取
（`asrs` + `ands`），已由第 80 轮拿下；之后 `mul r2,r7,r6` 在 unroll 的每个
副本里重算（回边扩成 pair 后不再是"区域内唯一写"），以及归纳变量强度削减。

## 105. toscc/ARM：`shift`+`and` → `ubfx`（第 80 轮，`ARM_BITFIELD`）

`asrs/lsrs rT,rS,#k` + `ands rD,rT,#m`（m = 2^w−1、k+w≤32）是位域提取。
`armShrinkBitfields` 折成 `ubfx rD,rS,#k,#w`，守卫：rT 已死或就是 rD；
`ands` 之后到下一个置标志指令之前没有标志消费者（`UBFX` 不置标志）。
汇编器补上 `ubfx/sbfx`（Thumb-2），编码全部取自 clang 并进了 as 单测。
真板 7986 → 7948（−38），热循环一对 4 条变 2 条 × 双副本。

**下轮落点**：`matrix_mul_matrix` 内层我们 13 条/迭代 vs clang 9 条，根因是
r0-r3 从不参与跨块分配（`loadValTo` 硬编码 scratch 契约）；要压下去得做一次
"不跨调用短活区间允许 r0-r3 驻留"的发射器契约审计，改动面大，需先拍板。
`core_state_transition` 的 7 路线性 `cmp/beq` 链要换成 `tbb` 跳转表（未实现，
汇编器已有 `.word 符号` reloc）。

## 106. toscc/ARM：入口参数溢出消除（第 81 轮，`ARM_ARGSPILL`）

所有带参数的函数都在序言把 r0-r3 存进帧槽，再在 `.L<fn>_entry:` 之后立刻
`ldr` 回来——这个标签是发射器不敢证明"单入口"的汇合点。`crcu32 → crc16 →
crcu16 → crcu8` 这条链每个状态字节走一遍，每条包装函数为此付 4 条指令。
`armDropDeadArgSpills` 在"标签无人跳入、槽无 sized 访问、帧地址不逃逸、
寄存器期间未被改写"时删掉重载，槽只读一次时连 store 一起删。真板 7947 →
7907（−40），全镜像帧引用 3091→2830。

**注意**：这比第 77 轮整段删除的"标签透明槽转发"（+19 ticks）窄得多——那个
是把槽缓存整体在标签处清空，导致别处的活跃槽也被反复重载。

**下轮落点**：`crc16` 现在剩 `push {lr}; sub sp, #4; bl crcu16; add sp, #4;
pop {pc}`，帧大小为 0 时 `sub sp,#4`/`add sp,#4` 这对可以整对删掉（对齐用的
假保留）；同理任何"帧 0 字节"的函数。再往后是尾调用 `b` 化（`crc16` 的全部
工作就是转手调用）与矩阵内层的归纳变量强度削减。

## 107. toscc/ARM：纯转发函数变尾分支（第 82 轮，`ARM_TAILCALL`）

整函数只做一件事——把参数原样交给一个被调者、再把它的返回值返回——的函数，
原来要付 `push {lr}` + `sub sp,#N` + `bl` + `add sp,#N` + `pop {pc}`。
`armForwardTailCalls` 在结构完全匹配（唯一一个 `bl`、其余只有序言/尾声、帧未被
访问、无其它标签或分支、入口与返回标签无别处引用）时把它折成一条 `b.w 目标`；
因为它不搬运也不重排任何寄存器，被调者收到的参数就是本函数收到的参数。
该 pass 放在 `armDropDeadArgSpills` 之后——正是那一轮把参数槽清掉，才让帧变空、
形体才匹配。全程序命中 28 处（`crc16`、aeabi/libgcc 转发垫片、`memcpy` 别名、
printf 浮点转发）。真板 7908 → 7864（−44）。

汇编器/链接器补的东西：`b` 到本段解析不了的符号会被拒，所以新增伪指令
`goc32jmp <sym>`（编码 `f000 9000` + 重定位）、`obj.ARMB` 重定位类型，链接器按
BL 的立即数拆分打补丁，只把第二半字基址从 `11 J1 1 J2` 换成 `10 J1 1 J2`
（`b &^= 0x4000`）。

**验证债务（重要）**：本轮的 ARM 行为闸门**没跑完**——脚本自己的 `go build`
600 s 超时（`subprocess.TimeoutExpired`，日志 `%TEMP%\beh_arm_a33.log`），不是用例
失败。T0（两包 vet/单测）与 T3（真板 a33 7864/7866，crcfinal 0x4983）都过。
**下一轮第一件事就是重跑 `scripts/toscc-behavior.py --arch arm`**，因为
`obj.ARMB` 是新的重定位通路，整个镜像的转发垫片现在都走它，只有这个闸门能覆盖。

**下轮落点**：矩阵内层（`matrix_mul_matrix_bitextract` 15 条/副本，clang 同量级
9 条）的地址计算还是 `mul` + `adds` 展开，需要归纳变量强度削减；
`core_state_transition` 每字节一次 7 路线性 `cmp/beq` 链要换成 `tbb` 跳转表
（汇编器已有 `.word 符号` reloc，缺 `tbb` 编码与表 colocate）。

## 108. toscc/ARM：循环不变量 `mul` / 地址链外提（第 83 轮，`f04e660`）

`matrix_mul_matrix_bitextract` 内层循环（unroll×2）的 12 个可用寄存器被占满，
`mul r2,r7,r6`（`i*N`）与 `adds r12,r2,r5` / `adds r2,r9,r12,lsl #2`
（`&C[i*N+j]`）每个元素都重算；旧的 `armHoistLoopInvariants` 由于目标寄存器在
循环内还有其他写，拒绝外提。

新增 `goc32/internal/native32/arm_loopinv.go`（放在 `emitFunc` 最末，所有既有
peephole/fold pass 之后，因为它故意让易失寄存器跨循环标签存活）：

- `armHoistLoopMulScratchRet`：把重复的 `mul rD,rA,rB` 提到循环头之前，写进
  循环内未出现且函数首个 `.L` 标签之外也不再引用的易失暂存寄存器；`rD` 在
  下一次写之前的所有读改写为暂存寄存器，删除循环内的 mul。64 位返回值函数
  不使用 `r1` 作暂存。
- `armHoistLoopAddrSeq`：把相邻的 `adds rT,rA,rB` / `adds rD,rC,rT,lsl #S`
  提到循环头之前；`rD` 改为跨循环携带值。守卫：源寄存器不被改写、`rD` 只有
  该对的写、`rT` 在循环内先写后读且之前无分支、`rD/rT` 非 r0/r1 返回寄存器、
  循环外入口拒绝、无调用/多寄存器访问、入口与删除对后的标志都先被覆盖。
- 顺带补上旧 `armHoistLoopInvariants` 的 `adds` 标志消费者守卫（此前可能把
  后随分支还要读标志的 `adds` 提前删掉）。开关：`TOSCC_NO_ARMLOOPMUL` /
  `TOSCC_NO_ARMLOOPADDR`。

效果：`matrix_mul_matrix_bitextract` 每元素 15 → 12 条指令，镜像 12876 → 12880 B
（+4 B 外提序言），其它 CoreMark 函数 `-S` 对比不变。Pico 2 ARM SMP（COM10，
16 KiB 堆镜像）交替 A/B CoreMark 2000：base `8020/8021/8022` → **`7854/7855/7854`**
（−167 ticks，−2.08%），CRC 均 `0x4983`；同板 clang `-O2` 4158，比值
1.929× → **1.889×**。

**本轮补齐的验证/审查结论**：

- 父提交 `7f62c419` 的 `gofmt -l` 有 40 个已跟踪 `.go` 不符合（缺尾行、尾空行、
  `as/thumb.go` 一行合并），已单独用 `ee6aac5` 规范化；未改语义。
- 第 82 轮欠的 `scripts/toscc-behavior.py --arch arm` 已重跑：ALL TESTS PASS。
- `scripts/toscc-diff.py --arch arm` **全量仍因既有 `tests/toscc_diff/funcs.c`
  (`main: unknown local %t80`) 失败**；在 `ee6aac5` 基线（本轮改动 stash）复现
  同样失败。排除 `funcs` 后其余 32 样例 / 128 产物 / 64 对 PASS。这是独立于
  本轮的前端缺陷，下一步另修，不计本轮 PASS。
- **潜在 pass 顺序缺陷（未修，已定位）**：`armFoldMovesRet` 的 `mul+adds -> mla`
  折叠依赖 `armReadBeforeWrite` 把标签处的易失寄存器当作已死；若在跨标签外提
  之后运行，会把仍被循环后部读取的 `mul` 删掉（本轮初版曾在 `armPeepholeRet`
  后立即挂新 pass 时命中，已改为放到 `emitFunc` 最末，产物/板测均修复）。
  旧 `armHoistLoopInvariants` 仍位于 `armPeepholeRet` 内，若函数带 literal pool
  触发 `armFoldToFixpointRet` 二次折叠仍可能踩到；后续需要把该折叠加跨标签
  活跃性守卫或把全部外提统一移到折叠后。
- 更多门禁：`toscc-compile-all.py --arch arm` 53/53 顶层 + 11/11 目录；
  `toscc-regress.py`（rv32 8 + arm 3）；`toscc-user.py --arch arm`；native32
  全包 + 12 例新单测 PASS。
- 未跑：T1 镜像矩阵、T2 内核 smoke/soak、T4 soak、RP2040 / ATK / ESP32-C6 /
  RP2350-RV32 真板。

## 109. toscc/ARM：栈槽往返与循环头重复 load 消除（第 84 轮，`4d0b236`）

- `arm_slotrt.go`（`armEliminateSlotRoundtrip`）：识别
  `ldr rT, [src]; str rT, [sp,#K]; ...; ldr rD, [sp,#K]`，当该槽在本函数中
  只被这一对访问、源/目标窗口内无分支/调用、rD 未被触碰、帧地址未逃逸
  （任何 `add rX,sp,#` / `add r4,sp,#` / `mov rX,sp` 即拒绝）且没有未建模的
  `[sp` 访问时，改成在第一条 load 直接写 rD 并删掉 store 与 reload。对
  `core_list_mergesort` 的比较器调用省 2 条（`ldr r0,[r7,#4]; ldr r1,[r5,#4]`），
  中间态 r86 真板约 7843–7849 ticks（对 r83 7854 约 −7～−11）。
- `arm_reload.go`（`armEliminateRedundantLoad`）：识别循环头
  `ldrb rA,[rB]; cbnz rA,L1; b Lexit; L1: ...; L2: ldrb rD,[rB]`（L1 仅一个
  入边、路径无访存/调用/写 rB/读 rD、Lexit/L2 块是直线到返回且不读 rA/rD），
  改成头部直接 `ldrb rD,[rB]; cbnz rD,L1` 并删掉重复 load。
  `core_state_transition` 每字符少一次 load；中间态 r87 真板 7672–7674 ticks。
  **关键坑**：镜像/目录构建会把同 TU 的 `ee_isdigit` 内联，函数尾声变成
  `pop {r5-r8}` + `bx lr`（不是 `pop {…,pc}`）；exit 检查最初把无 pc 的 pop
  当失败，导致目录构建实际没应用这个 pass（`-S` 单文件 inline=0 看不出），
  已修复并加单测。新 pass 均放在所有 peephole/hoist 之后。
- 最终真板 A/B（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）：CoreMark
  2000 交替 `f04e660 7853/7855/7854` → **`4d0b236 7675/7677/7676`**
  （均 −178 ticks，−2.27%，CRC 均 `0x4983`）；同板 clang `-O2` 4158，
  比值 1.889× → **1.846×**；镜像 12880→12869 B。
- 被否并把整段代码回退（零残留）：
  1. **`tbh` 跳转表**：给汇编器加 `tbb/tbh` 编码、`.tbhword` 内联表指令、
     Thumb `.balign` 的 NOP 填充，并在 `core_state_transition` 把 7 路线性
     compare 链换 `cmp/bhi/tbh`。CRC 正确但真板 7970/7968/7969 vs r83
     7853–7856，**慢 116 ticks**（表 load 延迟/控制流安排不如现有链）。
  2. **冷块下沉**（`armSinkColdBlocks`）：把 mergesort merge 循环里的
     `.L36`/`.L33` 冷臂搬到函数末尾，让热臂直落 join。CRC 正确但真板
     7913/7911/7915 vs r83 7854，**慢 59 ticks**；实验中途还撞到
     `aeabi.c` 的 `cbz` 越界（短分支无宽形式），加守卫后依然负收益，整段删除。
- 门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l`
  空；compile-all arm 53/53+11/11；regress rv32 8 + arm 3；user arm；
  behavior arm ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/
  64 对 PASS。T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32
  真板 `NOT RUN`。

## 110. toscc/ARM：矩阵内层后变址 load 与 B 索引导数（第 85 轮，`de601ee`）

第 83 轮把矩阵不变量外提到循环头后，`matrix_mul_matrix_bitextract` 内层每元素
仍是 13 条（含尾分支）：

- `arm_postidx.go`（`armPostIncArrayLoads`，开关 `TOSCC_NO_ARMPOSTIDX`）：
  把 `adds r12,r1,r8; ldrsh r4,[r11,r12,lsl #1]` 折成
  `ldrsh r4,[r11],#2`；在回边出口标签后插 `subs r11,r11,r6,lsl #1` 恢复当前行
  起点，在外层继续标签后插 `adds r11,r11,r6,lsl #1` 走下一行。守卫：k 计数器
  有 `movw/movs #0`、header `cmp k,N; b<cond> Lexit`（Lexit 紧随回边）、setup
  直线且不写 k、每副本恰好一组 `adds k,#1; cmp k,N; b<cc>`、被删索引临时在
  下一次提及前已死、base 在序言/`push`/`pop` 之外无其它使用、外层标签后首条
  指令置标志。汇编器 `as/thumb.go` 新增 Thumb-2 后变址立即数寻址
  （`ldrsh r4,[r11],#2` 等 8 种编码用 clang 核对并单测，Thumb-1 拒绝）。
- `arm_countdown.go`（`armCountdownLoops`，开关 `TOSCC_NO_ARMCOUNTDOWN`）：
  用循环内未提及的易失寄存器（本轮命中 `r1`）持有 B 索引，入口 `mov r1,r5`
  （`j`）、每元素 `ldrsh r12,[r3,r1,lsl #1]; adds r1,r1,r6` 替代
  `mla r0,r8,r6,r5; ldrsh ...`；计数器改为倒计数（`mov r8,r6`、guard
  `cmp r8,#0; beq exit`、尾 `subs r8,r8,#1; beq/bne`）。守卫只接受完整嵌套
  循环形体、`bhs`/`blo` 尾条件、旧 mla 目的寄存器为易失且在下一次写前无读、
  无额外 k 使用。
- 内层 13→11 条/元素（含分支），2 条/副本消失；镜像 12869→12872 B。
  单测：`arm_postidx_test.go` 5 例 + `as_test.go` 后变址编码 1 例。
- 真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
  `4d0b236 7678/7677/7677` → **`de601ee 7567/7567/7568`**（均 −110 ticks，
  −1.43%，CRC 均 `0x4983`）；同板 clang `-O2` 4158，比值 1.843×→**1.820×**。
  中间态 r89（仅后变址）为 7637/7638/7637（对 4d0b236 −40）。
- 被否并整段删除：`arm_callcache.go` 把 mergesort 比较器函数指针在 merge 标签
  处缓存到 `r4`，每次比较少一次栈 load；CRC 正确、镜像更小，但真板
  7574/7574 vs r90 7568/7571（**慢 4~6 ticks**），整段回退零残留。
- 门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
  compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
  ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
  T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 111. toscc/ARM：归并 append 改 IT 无分支存储 + IT 掩码编码修正（第 86 轮，`8ea4570`）

`core_list_mergesort` 每个输出元素都走：

```
cmp  r10, #0
beq  .L36
.L34: str r9, [r10]
      b   .L35
.L36: str r9, [sp, #4]
.L35:
```

`arm_itstore.go`（`armIfThenStores`，开关 `TOSCC_NO_ARMITSEL`）在热/冷标签
引用数满足（hot 0、cold 1）、两次 store 同值且热 store 基址就是被比较寄存器、
join 紧随其后时改成：

```
cmp  r10, #0
ite  eq
streq r9, [sp, #4]
strne r9, [r10]
.L35:
```

去掉每个元素的 taken 分支。汇编器 `as/thumb.go` 支持 IT 谓词后缀
（`streq`/`strne` 等编码同无条件形式，由 ITSTATE 控制），并修正 IT 掩码位：
此前把 T 固定编码为 1，实际每个后续条件的低比特为
`firstcond<0> XOR letter(E)`；用 clang 对拍 `it/itt/ite` 的 eq/ne/混合块，
新增 `TestThumb2ITBlockPredication`（`baf1000f 0cbf cdf80490 caf80090 7047`）。
新增 `arm_itstore_test.go` 3 例。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`de601ee 7569/7566/7565` → **`8ea4570 7560/7558/7557`**（均 −8.3 ticks，
CRC 均 `0x4983`）；同板 clang `-O2` 4158，比值 1.821×→**1.818×**；
镜像 12872→12865 B。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 112. toscc/ARM：归并循环 CFG 收紧与矩阵内层重写（第 87 轮，`b8b584f`）

1. **`arm_mergeloop.go`**（`armOptimizeMergeLoops`，开关
   `TOSCC_NO_ARMMERGELOOP`）：把归并循环的重复条件链改写成：
   - 比较环：仅当 `psize>0`、`qsize>0`、`qptr!=0` 时进入；取 p 后若
     `psize` 归零直接转取 q，否则直回比较环；取 q 后只检查 q 剩余；
   - p 排空环：q 无效时连续输出 p，不再每次做三个零测试；
   - `psize==0` 的 q 专用路径。
   守卫：精确发射形体、数据寄存器两两不同且为被调保存寄存器、退出标签
   后必须紧跟 `mov pptr, qptr; b ...`（退出标志已死）、外部不得跳入被替换
   标签或退出标签。4 例单测。仅此步真板 `7559/7558/7559 → 7530/7530/7534`
   （约 −27 ticks）。
2. **`arm_matrixopt.go`**（`armOptimizeMatrixSum`，开关
   `TOSCC_NO_ARMMATRIXSUM`）：`matrix_sum` 内层由 28 条骨架指令（每次
   重载并符号扩展 `clipval` 两次栈访问、栈上布尔三元表达式、顶部条件 +
   底部无条件分支）改为每元素 12 条：`clipval` 的 `ldr+sxth` 外提到外层
   循环前、`C` 改后变址 `ldr r8,[r3],#4` 线性扫描、`ret` 保持零扩展 16 位
   并用 `cmp r8,r11; it gt; addgt r6,r6,#1; uxth r6,r6` 替代布尔栈槽，
   内层为底部 `blo` 自环。守卫：精确形体、槽位不被循环写入、退出后
   `C` 基址不再使用、外部不得跳入标签。4 例单测。此步累计
   `7530/7530/7534 → 7337/7337/7335`（约 −195 ticks）。
3. **`arm_matrixmul.go`**（`armOptimizeMatrixMul`，开关
   `TOSCC_NO_ARMMATRIXMUL`）：`matrix_mul_matrix` 去掉每个 k 的
   `mul`/`mla` 重算与二倍展开副本：C 指针每个输出单元 +4，A 行指针每个 i
   +2N 并在每个 j 复制为扫描指针后 `ldrsh r1,[r4],#2`，B 扫描指针从
   `B+2j` 起每个 k +2N，k 倒计数实现底部单分支内层；C 的 load/store
   仍留在 k 循环内并保持先 load 后 store 的顺序（保留别名语义）。内层
   每 k 13→8 条（含分支）。4 例单测。此步累计
   `7337/7337/7335 → 7075/7072/7073`（约 −263 ticks）。

全部 pass 仍在 `emitFunc` 所有既有 peephole/layout/IT pass 之后运行。
真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`8ea4570 7559/7558/7559` → **`b8b584f 7075/7072/7073`**（均 −485.3 ticks，
−6.42%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a`）；同板 clang `-O2` 4158，比值 1.818×→**1.701×**；
镜像 12865→12849 B（−16 B）。新增 12 例单测，`gofmt -l` 空。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；compile-all
arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm ALL PASS；
toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 113. toscc/ARM：分支越过分支折叠与状态机热路径重写（第 88 轮，`d144c1a`）

1. **`arm_brfold.go`**（`armFoldBranchPairs`，开关 `TOSCC_NO_ARMBRFOLD`）：
   把 `b<cc> Lskip; b Ltarget; Lskip:` 折成 `b<!cc> Ltarget; Lskip:`；
   标志位与 `Lskip` 标签不变。`cbz`/`cbnz` 不折（没有宽编码，反转后跳到远处
   会超出 16 位范围；初版曾在 `lib.c:1470` 触发 `cbz target out of range`）。
   4 例单测。单步真板 `7074/7075/7075 → 6892/6892/6895`（约 −181 ticks）。
2. **`arm_statedispatch.go`**（`armOptimizeStateDispatch`，开关
   `TOSCC_NO_ARMSTATEDISPATCH`）：状态比较链由 `2,4,5,3,6,7` 重排为
   `4,5,7,2,3,6`；要求每个目标块首条为 `cmp`/`subs` 以覆盖到达时的标志。
   3 例单测。单步约 −18 ticks。
3. **`arm_statecases.go`**（`armOptimizeStateCases`，开关
   `TOSCC_NO_ARMSTATECASES`）：内联后的 CORE_INT/CORE_FLOAT case 先测
   数字区间，热路径落到复制的两指令 latch；dot/exponent/invalid 处理块保留
   标签和计数更新；非内联（单文件调用 `ee_isdigit`）形体不匹配时不改。
   4 例单测。单步 `6875/6874/6875 → 6710/6709/6709`（约 −165 ticks）。
4. **`arm_stateheader.go`**（`armOptimizeStateHeader`，开关
   `TOSCC_NO_ARMSTATEHEADER`）：所有置 `state=1` 的转换在更新计数后自增
   `str` 并直接跳出口，删去每字符的 `cmp state,#1` 检查；头部 NUL 检查由
   `cbnz+b` 改为 `cmp #0; beq`，comma 处理移出 fallthrough；CORE_START 的
   invalid 路径同时更新 `transition_count[INVALID]` 与
   `transition_count[START]`。4 例单测。单步
   `6710/6709/6709 → 6377/6376/6378`（约 −332 ticks）。
5. **`arm_stateframe.go`**（`armOptimizeStateFrame`，开关
   `TOSCC_NO_ARMSTATEFRAME`）：无调用的内联 `core_state_transition` 用空闲
   调用者保存 `r2` 保存入口指针，删除 `sub sp,#24`/`add sp,#24` 及
   `[sp,#16]` 溢出/重载对；守卫要求无 `bl/blx`、无其它 `r2`/`sp` 引用、
   序言尾声精确匹配。3 例单测。单步
   `6377/6376/6378 → 6282/6284/6283`（约 −94 ticks）。

全部 5 个 pass 在 `emitFunc` 末尾运行，共 18 例新单测。真板（Pico 2 SMP
COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`b8b584f 7074/7075/7075` → **`d144c1a 6285/6284/6284`**（均 −790.3 ticks，
−11.17%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.701×→**1.511×**；
镜像 12849→12857 B（+8 B）。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 114. toscc/ARM：剩余矩阵循环指针化与 list_find/反向清理（第 89 轮，`7686226`）

1. **`arm_matrixwalks.go`**（`armOptimizeMatrixWalks`，开关
   `TOSCC_NO_ARMMATRIXWALK`）：
   - `matrix_mul_const`：A 每次后增 2、C 后增 4，`sxth` 提到外层前；
     4 倍展开+每次 `mla`/`sxth` 改成单分支倒计数内层。
   - `matrix_add_const`：`sxth r9,r9` 提到循环前，
     `ldrsh r3,[A]; adds; strh r0,[A],#2`，单分支倒计数内层。
   - `matrix_mul_vect`：C 行指针每行 +4，A 每项 +2，B 每行从基址重置并用
     后增指针，内层单分支倒计数。
   保持每元素 C/A/B 读写顺序；4 例单测。单步真板
   `6286/6284/6285 → 6226/6224/6228`（约 −59 ticks）。
2. **`arm_listfind.go`**（`armOptimizeListFind`，开关
   `TOSCC_NO_ARMLISTFIND`）：两条查找路径各把目标值 `ldrsh` 外提到循环前
   （`r12`），节点值直接载入 `r2`（省一次 load），空指针检查移到底部；
   每节点 9→7 条、1 次 taken 分支。3 例单测。
3. **`arm_movcmp.go`**（`armFoldMovCmpBranches`，开关
   `TOSCC_NO_ARMMOVCMP`）：`mov rD,rS; cmp rD,#0; beq/bne L` →
   `movs rD,rS; beq/bne L`，要求两条后继路径在消费标志前遇到写标志/调用/
   分支/返回（MOVS 的 N/Z 相同，C/V 差异已守卫）。命中
   `core_list_reverse` 与 `core_bench_list` 空指针判断。3 例单测。
   此两步合计 `6226/6224/6228 → 6186/6186/6185`（约 −40 ticks）。
4. **否决并删除**：把向后 `cmp rLow,#0; bne` 循环折成 `cbnz` 的 pass。
   Thumb `cbz/cbnz` 偏移只能向前，初版在 `user/lib.c:690` 触发
   `cbnz target out of range (-10)`，整段删除零残留。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`d144c1a 6286/6284/6285` → **`7686226 6186/6186/6185`**（均 −99.3 ticks，
−1.58%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.511×→**1.488×**；
镜像 12857→12773 B（−84 B）。新增 10 例单测，`gofmt -l` 空。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；compile-all
arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm ALL PASS；
toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 115. toscc/ARM：calc_func / cmp_complex / cmp_idx 缓存叶快速路径（第 90 轮，`66ef026`）

1. **`arm_calcfunc.go`**（`armOptimizeCalcFunc`，开关
   `TOSCC_NO_ARMCALCFUNC`）：在 `calc_func` 原序言前加叶快速路径
   `ldrh r2,[r0]; ands r3,r2,#128; bne fast`；命中时
   `ands r0,r2,#127; bx lr`，避免 8 寄存器 push、48 B 栈帧、重载 pdata
   与重复 bit7 测试。慢路径只被 r2/r3 触碰，r0/r1/r2 原样进入原函数体。
   3 例单测。单步真板 `6186/6186/6186 → 6109/6112/6112`（约 −75 ticks）。
2. **`arm_cmpcomplex.go`**（`armOptimizeCmpComplex`，开关
   `TOSCC_NO_ARMCOMPLEXCACHE`）：用
   `ldrh/ands #128/ands #128/ands/beq slow` 判定两侧缓存位；都缓存时直接
   返回 `(a->data16 & 0x7f) - (b->data16 & 0x7f)`，避免两次 `calc_func`
   调用和帧；慢路径保持原参数与原函数体。3 例单测。单步约 −56 ticks。
3. **`arm_cmpidx.go`**（`armOptimizeCmpIdx`，开关
   `TOSCC_NO_ARMIDXFAST`）：CoreMark 第二趟归并总以 `res==NULL` 调用
   `cmp_idx`。快速路径在 `r2==0` 时无栈叶执行
   `(hi<<8)|hi` 重建两侧 `data16`（去掉重复的 16 位 load）并返回 idx 差；
   原 `res!=NULL` 函数体保留。3 例单测。单步约 −41 ticks。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`7686226 6186/6186/6186` → **`66ef026 6015/6013/6011`**（均 −173.0 ticks，
−2.80%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.488×→**1.445×**；
镜像 12773→12885 B（+112 B）。新增 9 例单测，`gofmt -l` 空。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；compile-all
arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm ALL PASS；
toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 116. toscc/ARM：状态机头部/分派与 bench_state 循环清理（第 91 轮，`c63046c`）

- `arm_stateheader.go`：状态机头部 `cmp char,#0; beq exit` 改成
  `cbz char, .Lnear_exit`，trampoline `b exit` 放在 comma 处理块之后
  （在 cbz 前向范围内）；每个状态机字符省 1 条。既有 4 例单测更新。
  单步真板 `6012.3 → 5965.7`（约 −47 ticks）。
- `arm_statedispatch.go`：dispatch 链顺序由 `4,5,7,2,3,6` 改为
  `5,4,2,3,7,6`；依据 2K 状态缓冲的字符状态分布（FLOAT 207、INT 203、
  START 128、S1 54、S2 24、SCI 23、EXP 21）。单步约 −20 ticks。
- `arm_benchstate.go`（`armOptimizeBenchState`，开关
  `TOSCC_NO_ARMBENCHSTATE`）：把 final_counts(sp+48)/track_counts(sp+84)
  基址常驻被调保存 `r10`/`r11`，删掉入口 3 条死地址计算，并把每个 token
  的 `mov rX,r0; add r0,sp,#48; adds r4,r0,rX,lsl #2` 改为
  `adds r4,r10,r0,lsl #2`，每 token 省 2 条。3 例新单测。单步约 −29 ticks。
- 汇编器修复：`add rd,sp,#imm` 在 rd 为高寄存器时误选了 16 位 T1 编码
  （Rd 只有 3 位），加上 `low(rd)` 守卫后落到 Thumb-2 T3；新增 clang 核对例
  `add r10,sp,#48`=`0df1300a`、`add r11,sp,#84`=`0df1540b`（低寄存器
  `add r0,sp,#48`=`0ca8` 保留）。首个 bench_state 构建（r110）因这个 bug
  写坏基址、CRC `0x9ec6`，修复后 CRC 恢复 `0x4983`。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`66ef026 6011/6013/6013` → **`c63046c 5915/5918/5916`**（均 −96.0 ticks，
−1.60%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.446×→**1.423×**；
镜像 12885→12877 B（−8 B）。新增 3 例单测 + 汇编器 2 条编码用例。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 117. toscc/ARM：状态机循环后变址字节加载（第 92 轮，`9493acc`）

`arm_statepostinc.go`（`armOptimizeStatePostInc`，开关
`TOSCC_NO_ARMSTATEPOSTINC`）：状态循环头部
`ldrb r6,[r8]; cbz ...` 改为 `ldrb r6,[r8],#1; cbz ...`，并删除
`core_state_transition` 内所有 `adds r8,r8,#1`（正常转移、comma、无效退出、
各 case handler）。仅 NUL 路径不应消费终止符，故近距 trampoline 改成
`subs r8,r8,#1; b exit`；comma/无效路径原本就需要指向已消费字节之后，
语义一致。3 例单测。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`c63046c 5913/5915/5915` → **`9493acc 5759/5761/5759`**（均 −154.7 ticks，
−2.62%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.422×→**1.382×**；
镜像 12877→12859 B（−18 B）。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 118. toscc/ARM：matrix_sum 倒计数/返回截断与 mergesort 哑尾节点 append（第 93 轮，`e98dfc1`）

- `arm_matrixopt.go`（更新已有 `matrix_sum` 重写输出）：`ret` 在循环中保持普通
  32 位累加，去掉每元素 `uxth r6,r6`，返回前统一 `uxth r0,r0`（模 2^16 最终
  结果不变）；内层 j 改 `mov r5,r10; ...; subs r5,r5,#1; bne body`
  （12→10 条/元素）。更新对应单测。单步真板 `5759/5757/5761 → 5729/5729/5729`
  （约 −30 ticks）。
- `arm_mergeloop.go`（更新已有 merge 重写）：tail 初始化由 `movw r10,#0` 改为
  `add r10,sp,#4`（指向本地 list-head 槽的哑节点），append 全部改成无条件
  `str E,[tail]; mov tail,E`，删除每元素的
  `cmp tail,#0; ite eq; streq E,[sp,#4]; strne E,[tail]`；最终
  `tail->next=NULL` 仍指向最后节点。更新 4 例 merge 单测。
  单步约 −19 ticks。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`9493acc 5759/5757/5761` → **`e98dfc1 5710/5709/5710`**（均 −49.3 ticks，
−0.86%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.385×→**1.370×**；
镜像 12859→12828 B（−31 B）。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 119. toscc/ARM：状态机同状态数字紧循环（第 94 轮，`1b3ea81`）

`arm_statefastloop.go`（`armOptimizeStateFastLoops`，开关
`TOSCC_NO_ARMSTATEFAST`）：在 post-inc 状态循环之后，CORE_INT/FLOAT/SCI 的
数字分支原本每次返回通用头部（NUL/comma 检查 + 状态分派链）。改为同状态
紧循环：

```
fast:
  ldrb r6,[r8],#1
  cmp r6,#0; beq near_exit
  cmp r6,#44; beq comma
  subs r0,r6,#48; cmp r0,#9; bhi invalid_handler
  b fast
```

首数字仍走普通 case；NUL/comma/非数字从原 handler 退出。`cbz r6` 不能用于
向后的 near trampoline（Thumb cbz 只能前向，初版触发
`cbz target out of range (-120)`），故使用 `cmp r6,#0; beq near_exit`。
S1/EXPONENT 的数字分支会切换状态，保持不动。3 例单测。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`e98dfc1 5708/5708/5711` → **`1b3ea81 5560/5559/5558`**（均 −150.0 ticks，
−2.63%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.373×→**1.348×**；
镜像 12828→12879 B（+51 B）。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 120. toscc/ARM：状态机首字符拆分与紧循环前向 cbz 出口（第 95 轮，`4c1eb8e`）

- `arm_statefirst.go`（`armOptimizeStateFirstChar`，开关
  `TOSCC_NO_ARMSTATEFIRST`）：`core_state_transition` 每个 token 调用一次、
  state 初值恒为 START，因此仅首字符可能是状态 0。把首字符拆成入口块
  `ldrb; cbz NUL; cmp comma; b Lstart` 置于主循环前，主循环头删除
  `cbz r5,Lstart`，每个非首字符省 1 条。3 例新单测。
  单步真板 `5558.3 → 5522.0`（约 −36 ticks）。
- `arm_statefastloop.go`（更新）：同状态数字紧循环把
  `cmp r6,#0; beq near` 改为 `cbz r6,Lfast_near`，并在每个紧循环尾部加
  局部 trampoline `Lfast_near: subs r8,#1; b exit`（cbz 仅前向，不能跳回
  共享 near）；每个紧循环数字省 1 条。更新 fastloop 单测。
  单步约 −17 ticks。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`1b3ea81 5557/5561/5557` → **`4c1eb8e 5506/5504/5504`**（均 −53.7 ticks，
−0.97%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.337×→**1.324×**；
镜像 12879→12880 B（+1 B）。新增 3 例单测并更新 fastloop 单测。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 121. toscc/ARM：core_bench_list 预排序循环清理与 cmp_complex 判定收紧（第 96 轮，`a7f929c`）

- `arm_benchlist.go`（`armOptimizeBenchList`，开关
  `TOSCC_NO_ARMBENCHLIST`）：`core_bench_list` 预排序循环中 i 保持符号扩展
  （`cmp r9,r4`、`(i&0xff)` 直接 `ands r0,r9,#255`、尾部
  `adds r9,r9,#1; sxth r9,r9`）；`found/missed/retval` 循环内保持普通
  32 位整数（find_num 是 signed16，最多 32767 次，无 16 位回绕），去掉每
  次 `uxth` 双写，最后 `found*4-missed` 公式只截断一次；info.idx 直接访问
  `[sp,#38]` 去掉指针槽重载；删去 `ands r0,#1` 后多余 `cmp #0`。3 例新单测。
- `arm_cmpcomplex.go`：缓存判定改为
  `ands r3,r3,r12; ands r3,r3,#128`，复用 r12 里的 B 数据，快速路径只重载
  A（12→10 条）。单独真板测量中性（5504 vs 5505 ticks），保留以减少指令/
  重载；更新单测。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`4c1eb8e 5503/5507/5505` → **`a7f929c 5469/5469/5470`**（均 −35.7 ticks，
−0.65%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.324×→**1.315×**；
镜像 12880→12854 B（−26 B）。新增 3 例单测并更新 cmp_complex 单测。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 122. toscc/ARM：core_list_find 数据路径直接字节加载（第 97 轮，`e1eb6f8`）

`arm_listfind.go` 的数据查找路径节点值由
`ldrsh r0,[r0]; ands r2,r0,#255` 改成 `ldrb r2,[r0]`：源码比较
`(list->info->data16 & 0xff) != info->data16`，低字节加载等价；目标键仍
`ldrsh r12,[r6]` 外提，超出 0..255 的键比较结果不变。数据路径每节点省 2 条。
单测更新。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`a7f929c 5470/5468/5470` → **`e1eb6f8 5409/5411/5409`**（均 −59.7 ticks，
−1.09%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.315×→**1.301×**；
镜像 12854→12847 B（−7 B）。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。


## 123. toscc/ARM：CRC 表 wrapper 展开（第 98 轮，`ae83aac`）

`arm_crcwrap.go`（`armCrcUnrollWrappers`，在 `EmitARM` 末尾对 wide 目标运行）：
`armCrcTableIdiom` 把 `crcu8` 改成查表叶后，识别只围绕该叶（或 `crc16:
goc32jmp crcu16` 这种已解析转发器）做参数字节提取、CRC 结果搬运和自身栈槽
访问的 wrapper，将整个函数体替换为 2/4 段连续字节查表（只用 caller-saved
r0-r3，无 push/pop、无 bl），`crcu8` 与纯 `goc32jmp` 转发器保持原样。带抽象
解释器：追踪原始 r0 的字节窗口和 CRC 步数，只有每次 `bl` 的 r0 恰为下一个
字节窗口且 r1 为当前 CRC 结果时才接受；错误字节序、非栈内存副作用、额外保存
寄存器均拒绝。kill switch `TOSCC_NO_CRCUNROLL` / `TOSCC_NO_CRCTABLE`，6 例
新单测（含寄存器机对照 2–4 字节链式结果）。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`e1eb6f8 5408/5409/5411` → **`ae83aac 5288/5288/5285`**（均 −122.3 ticks，
−2.26%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.301×→**1.272×**；镜像
12847→12824 B（−23 B）。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。


## 124. toscc/ARM：循环内存累加器提升（第 99 轮，`ccbe6e1`）

`arm_loopacc.go`（`armPromoteLoopAccumulators`，kill switch
`TOSCC_NO_ARMLOOPACC`）：识别直线底测循环中固定基址/偏移的单一内存累加器
（`ldr tmp,[base,#off]` ... `mla acc,...tmp` ... `str acc,[base,#off]`），把
加载移到循环头之前、回写移到循环出口之后，并把循环内对 tmp 的读改名为
`acc`，从而每元素省 1 次 load 和 1 次 store；`matrix_mul_matrix` 与
`matrix_mul_vect` 内层循环均命中。若 preheader 直线区已有同寄存器、同地址的
store 且中间不改 `acc`/base/内存，则同时省去初始 store 与头前 load。校验：
单一标签仅由 fallthrough 与自身回边进入、无 call/内部分支、唯一 store 与匹配
word load、tmp 为易失寄存器且循环后死亡、`acc` 只被 update 写且只被 store
读、update 不读旧 `acc`；5 例新单测（含多类拒绝形状、preheader 回退和 kill
switch）。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`ae83aac 5286/5287/5287` → **`ccbe6e1 5167/5166/5166`**（均 −120.3 ticks，
−2.28%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.272×→**1.243×**；镜像
12824→12812 B（−12 B）。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。


## 125. toscc/ARM：展开循环的早退累加器提升（第 100 轮，`dc009c6`）

`arm_loopacc_unroll.go`（`armPromoteUnrolledLoopBody`，由
`armPromoteLoopAccumulators` 在单拷贝路径不匹配时调用，kill switch 同
`TOSCC_NO_ARMLOOPACC`）：处理 `armUnrollLoops` 生成的双拷贝早退循环
（头标签 + 第一拷贝后 `beq exit` + 条件回边 + 紧跟 exit 标签）。要求各拷贝
写同一 word 地址/同一 store 源寄存器、每拷贝唯一匹配 `ldr tmp,[base]`、
update 紧邻 `str acc,[base]`、无 call/间接分支/其他 store。把累加器提升到
store 源寄存器 `acc`：头前插入 `ldr acc,[base]`，各拷贝删 load/store，update
改读/写 `acc`；若拷贝内 `acc` 先被临时写（如 `ubfx r0,r10,#5,#7`），把该
clobber 活段重命名到环内下一写前无读的寄存器（bitextract 中为 `r10`），并
把最终的 `str acc` 放到 exit 标签前的汇合出口 `.Lx_accst`，早退分支改指该
标签、外部跳 exit 仍跳过回写。3 例新单测（5 种拒绝形状 + kill switch）。

真板（Pico 2 SMP COM10，16 KiB 堆镜像，仅上传 `.tos`）CoreMark 2000 交替：
`ccbe6e1 5165/5165/5167` → **`dc009c6 5127/5127/5129`**（均 −38.0 ticks，
−0.74%，CRC 均 `0x4983`；逐算法 CRC list `0xe714`、matrix `0x1fd7`、
state `0x8e3a` 不变）；同板 clang `-O2` 4158，比值 1.242×→**1.233×**；镜像
12812→12811 B（−1 B）。

另记负结果：在所有 late 重写后重跑通用清理（`armSlotForward`/`armFoldReload`/
`armFoldToFixpointRet`/`armPropagateMoves`/`armShrinkBitfields`/
`armDropRedundantExtend`/`armShrinkFrameSpace`/`armPromoteLeafRegs`/
`armCbzBranches`）虽省 19 B 并删掉若干指令（calc_func `ubfx`、bitextract
`mla`、core_bench_list 死 store），真板测 5198/5200/5198（相对 5166 +32 ticks），
判定为布局不利，已回退。

门禁：root/goc32/native32 `go build/vet/test -count=1` PASS；`gofmt -l` 空；
compile-all arm 53/53+11/11；regress rv32 8+arm 3；user arm；behavior arm
ALL PASS；toscc-diff 排除既有 `funcs.c` 后 32 样例/128 产物/64 对 PASS。
T1/T2 内核/T4 soak / RP2040 / ATK / ESP32-C6 / RP2350-RV32 真板 `NOT RUN`。

## 126. toscc/RV32：优化 pass 的寄存器生命周期与掩码误编译（2026-12-25）

`toscc-behavior.py --arch rv32`（§75）此前在 `rir` / `scripting` 报
`access fault`，`toscc-diff --arch rv32` 还存在 `control` / `init_edge` 差分。
逐 pass 消融并用 QEMU 复现后确认不是 PMP 跨页问题（QEMU rv32 走 TOR 精确
区间；PMP 跨页只影响 Hazard3/RP2350 真板取指），而是 RV32 peephole 对寄存器
活跃期、掩码宽度和地址折叠边界的假设不成立。修复如下：

1. **Leaf register promotion**（`rv32_leafreg.go` / `peephole.go`）现在放在
   流水线末尾。它把 callee-saved 临时值搬进 caller-saved 寄存器，若提前运行，
   后续 copy/spill 折叠按“caller-saved 在标签/分支/调用处即死”处理会误删
   复制（`memset` 的 `mv t3, t1`、`amx_Register` 的 `mv s3, s6`、
   `loop_nest` 的 `mv a7, a3` 都曾触发）。
2. **CFG liveness**（`rv32_liveness.go`）补齐分支别名、`ret` 隐含读取的
   callee-saved/sp、调用参数读取；`rv32FoldCopies`、`rv32FoldSingleUseCopies`、
   `rv32FoldMultiUseCopies`、`rv32FoldLatchCopies`、`rv32FoldAndiChains`、
   `rv32FoldBranchCopies` 和 `rv32SpillStillHolds` 改用真实控制流活跃性，
   不再线性假设“volatile 到标签就死”。`rv32SpillStillHolds` 同时改为
   must-equality 前向数据流，正确拒绝循环回边在 load 后改写源寄存器的情形
   （`ls` 的循环头 reload）。
3. **`rv32FoldSatisfiedAndis` / `rv32RegWidths`**（`rv32_fold2.go`）用
   CFG 前向宽度/常量 dataflow 取代全局摘要和线性标签清状态；`slli/srai`
   不再被误当 `zext16`，`and`/`andi` 只有低 `w` 位全为 1 才删除
   (`rv32MaskCovers`)，并处理调用对 volatile 宽度/常量的 clobber。
4. **`rv32FoldSubsumedMasks`**（`rv32_latch.go`）：只在被折叠 store 之后
   目标寄存器确实死亡时才直接改写 store，否则保留 `mv`；调用后清除 volatile
   的常量/掩码缓存；补测试覆盖 live destination 和跨调用常量失效。
5. **边界检查**：`rv32DropDeadLi` 不再跨条件分支；`rv32DropDeadLoadImms`
   在调用处只把 volatile 且非参数的常量视为死；`rv32FixU16Shapes` 要求
   mask/store 同寄存器、直线路径、liveness 和无冲突的 sext-load store 地址；
   `rv32FoldAllocaAddrs` 检查区域出口活跃性以及 base clobber 指令自身对
   pointer 的读取。
6. 新增 `rv32_regress_test.go` 等单测；`TestFoldMultiUseCopiesRenamesEveryRead`
   改为非返回值目的寄存器，并新增“返回值复制必须保留”的用例（旧期望会丢掉
   `ret` 返回的 `a0`）。

**验收（代码 `05d1ac1`，2026-12-25）**：
- T0：root `go build ./...` / `go vet ./...` / `go test ./... -count=1` PASS
  （5 个既有 skip：`TestLittlefsImageRoundTrip`、`TestELFToMini`、
  `TestMiniHeaderFields`、`TestMiniSizesAll`、`TestCorruptDetected`）；
  `goc32`、`goc32/internal/as`、`goc32/internal/native32` 的 build/vet/test PASS；
  `gofmt -l` 空；`go run ./cmd/tos build -target rv32` PASS；toscc sample
  compile PASS。
- `python scripts/toscc-behavior.py --arch rv32 --keep-log`：**ALL TESTS PASS**
  （csc/rvm/rcc chains cover/state/ready/small/args、coremark/floattest/mbench/smp、
  csa/pvm chains）。
- `python scripts/toscc-user.py --arch rv32 --keep-log`：ALL TESTS PASS
  （11 files / 11 pairs）。
- `python scripts/toscc-compile-all.py --arch all`：rv32 53/53 + 11/11，
  arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch rv32 --keep-log`：排除既有
  `tests/toscc_diff/funcs.c`（`main: unknown local %t80`）后 32 samples /
  160 artifacts / 96 pairs PASS；`funcs.c` 单独运行仍为既有的同一编译错误。
- `python scripts/toscc-diff.py --arch arm --keep-log`：排除 `funcs.c` 后
  32 samples / 128 artifacts / 64 pairs PASS。
- T1/T2 内核镜像、T4 soak、RP2040/ATK/Pico 2/ESP32-C6/RP2350-RV32 真板
  `NOT RUN`（仅编译器改动，未上板）。

## 127. toscc/IR：间接调用 callee 局部值被优化 pass 删除（2026-12-25，`cd4049b`）

`tests/toscc_diff/funcs.c` 长期在 `main` 报 `unknown local %t80`（§108、待办 15）。
根因在 IR 优化而非前端：函数指针局部 `void *p = &make_small; p()` 经过
`ssaPromoteFunc` / `mem2regFunc` 提升时，`%t80 = load ptr, ptr %t2` 被替换成
`@make_small` 并删除，但 `call` 的 `Callee` 仍只保存字符串 `"t80"`（不是 Ops
操作数），于是留下悬空局部名；`simplifyFunc` 对 no-op cast 也有同类路径（常量
转指针后作间接 callee）。修复如下：

- 新增 `calleeuse.go`：`indirectCalleeNames` 收集间接 callee 局部名，
  `protectIndirectCallees` 保护会被替换成非局部值的 cast 链末端定义。
- `ssaPromoteFunc` / `mem2regFunc`：被提升 cell 的 load 结果若直接用作间接
  callee，则不提升该 cell，保留 alloca/store/load，callee 始终有定义。
- `simplifyFunc`：删除 no-op cast 前调用保护逻辑，并只在解析结果仍为 `VLocal`
  时改写 `Callee`。
- 新增 `calleeuse_test.go`，覆盖 cast 链与函数指针局部端到端 IR。

**验收（代码 `cd4049b`，2026-12-25）**：
- T0：root `go build ./...` / `go vet ./...` / `go test ./... -count=1` PASS
  （5 个既有 skip：`TestLittlefsImageRoundTrip`、`TestELFToMini`、
  `TestMiniHeaderFields`、`TestMiniSizesAll`、`TestCorruptDetected`）；
  `goc32`、`goc32/internal/as`、`goc32/internal/native32` 的 build/vet/test PASS；
  `gofmt -l` 空；`go run ./cmd/tos build -target rv32` PASS；toscc sample
  compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32 53/53 + 11/11，
  arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-user.py --arch rv32 --keep-log`：11 files / 11 pairs PASS。
- `python scripts/toscc-diff.py --arch rv32 --keep-log`：**33 samples / 165
  artifacts / 99 pairs PASS（含 `funcs.c`，不再排除）**。
- `python scripts/toscc-diff.py --arch arm --keep-log`：**33 samples / 132
  artifacts / 66 pairs PASS（含 `funcs.c`，不再排除）**。
- `python scripts/toscc-behavior.py --arch rv32 --keep-log`：**ALL TESTS PASS**
  （csc/rvm/rcc chains、coremark/floattest/mbench/smp、csa/pvm chains）。
- T1/T2 内核镜像、T3/T4、RP2040/ATK/Pico 2/ESP32-C6/RP2350-RV32 真板
  `NOT RUN`（仅编译器改动，未上板）。

## 128. toscc：体积优化（帧布局、ARM 大偏移、no-op GEP、真实 -Oz）（2026-12-25，`3fa36e9`）

针对 `sh`/`rvm` 窗口明显大于 clang 的问题做了一轮低风险体积优化：

- **帧布局**（`slots.go` / `rv32.go`）：大局部数组（>128 B）放到帧顶，标量/小结构体
  和永久 SSA 槽保持在短偏移区；RV32 的 `s` 寄存器保存槽与 `ra` 也放进帧底低偏移
  预留区，避免大帧里 prologue/epilogue 每次都用 `li t5; add` 计算偏移。
- **ARM 大偏移寻址**（`arm.go`）：Thumb-2 `addrOf` 对 1021..65535 的偏移改用
  `movw reg, #off; add reg, sp`（6 B），替代内联字面量 + 分支（8–12 B）。
- **no-op GEP 折叠**（`gep.go`）：内联后删除单次使用且所有下标为常零的
  `getelementptr`。RV32 允许跨块折叠；ARM 只折叠同块 GEP，避免把 LICM 提到循环外的
  全局地址重新物化回循环内（否则 `csc/rcc/csa` 等会变大）。
- **真实 size level**（`arm.go` / `peepholethumb.go` / `main.go`）：`-Os`/`-Oz` 现在
  也控制 ARM 循环展开和 CRC wrapper 展开；`-Oz` 关闭这些增体积变换。
- 新增 `size_test.go` 覆盖帧布局、RV32 保存槽、ARM MOVW、ARM -Oz、GEP 折叠边界。

**体积结果（64 个用户程序，`.tos`/raw 合计，对比 clang `-O2`）**：
- RV32 `-O2`：`.tos` 306,025 B（**+1.56%**，此前 +7.62%），raw 440,336 B
  （**+7.22%**，此前 +12.87%）。
- RV32 `-Oz`：`.tos` 304,873 B（+1.18%），raw 436,000 B（+6.17%）。
- ARM `-O2`：`.tos` 335,201 B（**−6.20%**），raw 521,948 B（**+10.92%**，此前
  +12.58%）；`-Oz`：`.tos` 334,409 B（−6.42%），raw 518,620 B（+10.21%）。
- `sh`/`rvm` 窗口（4 KiB 粒度真板口径）：
  - RV32 `sh` **28 → 24 KiB**，`rvm` **48 → 40 KiB**；
  - ARM `sh` 仍 32 KiB，`rvm` 仍 44 KiB（raw 分别 26,476→25,852、27,456→24,896）。

**验收（代码 `3fa36e9`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`go run ./cmd/tos build -target rv32` PASS；
  toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 PASS（含 `funcs.c`）。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**
  （rv32/arm csc/rvm/rcc、coremark/floattest/mbench/smp、csa/pvm）。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（编译器改动，未上板）。

## 129. toscc：继续压缩 `-Oz`（GEP 常量偏移折叠 + zero 源 + ARM 融合偏移）（2026-12-25，`ea10972`）

在 §128 基础上继续针对 `-Oz` 做体积优化（`-O2` 代码路径不变）：

- **常量偏移 GEP 折叠进 load/store**（`gep_off.go` / `rv32.go` / `arm.go`）：
  `-Os`/`-Oz` 下把单次使用、同基本块的常量偏移 `getelementptr` 直接并入
  load/store 的 `Off`（RV32 允许 `-2048..2047`，ARM wide 允许 `0..4095`）；
  同块常量 GEP 链合并偏移；ARM 动态 GEP 融合路径（`arm_gep.go`）也应用该
  偏移（`mov r3, base; add r3,#off`），避免漏加偏移。
- **`li r, 0` 源折叠**（`rv32_poolforward.go`）：仅在 `-Os`/`-Oz` 下，把下一条
  指令中已死的零值源寄存器替换为 `zero` 并删除 `li`（保留返回值 `a0` 等
  活跃场景；默认 `-O2` 行为不变）。
- `ir.go` 增加 `Inst.Off`，`inline.go` 克隆时保留；`size_test.go` 增加
  GEP offset、范围、ARM 动态 GEP 偏移和 zero 源测试。

**`-Oz` 体积结果（64 个用户程序合计，对比 clang `-O2`）**：
- RV32 `.tos` 301,881 B（**+0.19%**，上一轮 304,873 / +1.18%）；raw
  428,172 B（**+4.26%**，上一轮 436,000 / +6.17%）。
- ARM `.tos` 330,519 B（**−7.51%**，上一轮 334,409 / −6.42%）；raw
  509,292 B（**+8.23%**，上一轮 518,620 / +10.21%）。
- `sh`/`rvm` 窗口（`-Oz`，4 KiB 粒度真板口径）：
  - RV32 `sh` 24 KiB，`rvm` 40 KiB；
  - ARM `sh` 32 KiB，`rvm` **44 → 40 KiB**。
- 默认 `-O2` 维持 §128 数值（RV32 `.tos` +1.56% / raw +7.22%，ARM
  `.tos` −6.20% / raw +10.92%）。

**验收（代码 `ea10972`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`go run ./cmd/tos build -target rv32`
  与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8（含 `rv32_os`/`rv32_oz`/
  `rv32_oz_norvc`/`esp32c6_oz`）+ arm 3（含 `arm_os`/`arm_oz`）PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 PASS（含 `-Oz` vs clang `-Oz` 对）。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。

## 130. toscc：`-Oz` 全局符号地址缓存（2026-12-25，`f013843`）

在 §129 基础上继续压缩 `-Oz`（`-O2` 路径不变）：

- 新增 `rv32HotSymbols` / `armHotSymbols`：按函数统计 `VGlobal` 出现次数，
  对出现 ≥3 次的前 16 个全局符号在低帧偏移区各保留一个 4 字节地址槽。
- RV32 / ARM 的 prologue 在参数 spill 后一次性初始化这些槽；后续 `VGlobal`
  物化改为短 `lw`/`ldr [sp,#off]`，替代每次 8 字节 `la`（RV32）或
  8–12 字节 `ldr rX, =sym` 内联字面量（ARM）。
- `size_test.go` 新增 `TestHotSymbolAddressesCachedInSizeModes`。

**`-Oz` 体积结果（64 个用户程序合计，对比 clang `-O2`）**：
- RV32 `.tos` **295,015 B（−2.09%，已小于 clang）**，raw 414,300 B
  （**+0.88%**）；上一轮 301,881 / +0.19%，raw 428,172 / +4.26%。
- ARM `.tos` **323,345 B（−9.52%）**，raw 482,440 B（**+2.52%**）；
  上一轮 330,519 / −7.51%，raw 509,292 / +8.23%。
- `sh`/`rvm` 窗口（`-Oz`，4 KiB 粒度真板口径）保持 RV32 `sh` 24 KiB /
  `rvm` 40 KiB，ARM `sh` 32 KiB / `rvm` 40 KiB；raw 分别
  18,832 / 21,316 / 24,532 / 22,060 B。

**验收（代码 `f013843`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`go run ./cmd/tos build -target rv32`
  与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8（含 `-Os`/`-Oz`/`-Oz -no-rvc`/
  `esp32c6_oz`）+ arm 3（含 `-Os`/`-Oz`）PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 PASS（含 `-Oz` vs clang `-Oz` 对）。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。

## 131. toscc：继续压缩 `-Oz`（RV32 去对齐/NUL 源/立即数、ARM r12/立即数/栈地址折叠）（2026-12-25，`cb25eb3`）

在 §130 基础上继续压缩 `-Oz`（所有改动仅在 `SizeLevel > 0` 启用，默认 `-O2` 代码路径不变）：

- **RV32 去分支目标 4 字节对齐**：size 模式省略 peephole 在分支目标/无条件转移后标签前插入的
  `.balign 4`；RVC 分支目标只需 2 字节对齐，去掉对齐 NOP 后 64 程序 raw 减少约 11 KiB。
- **RV32 最终折叠**：在 `rv32RenameScratch` 之后对每个函数重跑 `rv32UseZeroRegSize` 和
  基于 CFG liveness 的 `rv32FoldImmediatesSize`（允许把常量折进 a/s/t 任意寄存器；默认仍只折
  t/临时寄存器并保留 `xor 1` 语义检查）。
- **ARM 调用函数不再使用 r12 驻留常量**：`selectHoistAlloc` 在 size 模式下对含 `call`/64 位
  `mul` 的函数跳过 caller-saved r12；此前 `run_pipeline` 每调用一次就重载一次 -1，24 次重载中
  仅少数路径真正使用。
- **ARM 32 位常量单指令化**：汇编器新增 `mvn` 立即数/寄存器与 Thumb-2 `mov #imm` 的 modified
  immediate 编码；size 模式下 `MOVW+MOVT` 可改成一条 `MVN`（-1 即 `mvn rX,#0`）或 `MOV.W`
  （如 `0x80000000`），每条省 4 字节。
- **ARM 条件置位重排**：size 模式下把 `cmp; movw reg,#0; it; movs reg,#1` 的安全情形改成
  `movs reg,#0; cmp; it; movs reg,#1`，省 2 字节。
- **ARM 栈地址内偏移折叠（仅 load）**：size 模式下把 `add rX,sp,#K; ldr ...,[rX,#off]` 折成
  直接 `ldr ...,[sp,#K+off]`。**未折 store**：试验中把非零内偏移的 `str` 改成 `[sp,#off]` 会被
  后续 pool DSE 当作无读取的局部槽写删掉（差分 `switch_edges` 的栈数组初值和 `tail` 的
  `tail_pair` 暴露了该问题），因此最终只对 `ldr` 启用该折叠。
- 测试：`as_test.go` 补 `mvn`/`mov.w` 编码；`size_test.go`、
  `arm_hoist_test.go`、`arm_spaddr_test.go` 补去对齐、r12 选择、条件置位重排、内偏移 load 折叠。

**`-Oz` 体积结果（64 个用户程序合计，对比 clang `-O2`）**：
- RV32 `.tos` **286,837 B（−4.81%，已小于 clang）**，raw **402,336 B（−2.03%）**；
  上一轮 295,015 / 414,300，本轮 −8,178 B（−2.77%）/ −11,964 B（−2.89%）。
- ARM `.tos` **306,158 B（−14.33%）**，raw **428,800 B（−8.87%）**；
  上一轮 323,345 / 482,440，本轮 −17,187 B（−5.32%）/ −53,640 B（−11.12%）。
- `sh`/`rvm` 窗口（`-Oz`，4 KiB 粒度真板口径）：
  - RV32 `sh` 24 KiB，`rvm` 40 KiB；
  - ARM `sh` **32 → 28 KiB**，`rvm` **40 → 36 KiB**；
    raw 分别 18,160 / 20,772 / 21,032 / 18,288 B。
- 默认 `-O2` 复核：RV32 raw 440,336 B、ARM raw 521,948 B，与 §130 一致；`.tos` 合计
  306,026 / 335,201 B（RV32 有 1 B 压缩/代码顺序噪声）。

**验收（代码 `cb25eb3`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`git diff --check` 干净；`go run ./cmd/tos build -target rv32`
  与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS（修复 ARM store 折叠后重跑）。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。

## 132. toscc：`-Oz` 关闭内联，并修复 sret 尾调用误标记（2026-12-25，`fae8f92`）

在 §131 基础上继续压缩 `-Oz`：

- **`-Oz` 不做函数内联**：`main.inlineLimit(t, sizeLevel)` 在 `sizeLevel >= 2` 时返回 0，
  跳过 `native32.InlineSmall`。此前内联预算为 40 条，且热循环内联预算高达 240 条，
  会把 csc/rcc/sh 的静态辅助函数复制进多个调用点，显著放大代码和窗口；`-Oz` 下调用开销
  比复制更小。`-Os` 与默认 `-O2` 的内联预算保持不变（`TOSCC_INLINE_LIMIT` 仍可覆盖）。
- **sret 调用不再标成尾调用**：关闭内联后暴露 `csa` 的 `parse_type` 中 `return type_int()`
  （返回 28 字节 `Type`）被 `rv32TailCallFunc` 标成 `Tail` 并清空 `Dst`，后端报
  `sret call type_int without destination`。尾调用优化现在跳过 `sretType(call.Ty)` 的调用，
  并新增 `TestRV32TailCallRejectsSretCall`。
- 实际默认窗口（`csc/rcc/sh=-Oz`，`rvm=-O2`，4 KiB 粒度）：
  - RV32：`csc` **128 → 124 KiB**，`rcc` **140 → 136 KiB**，`sh` **24 → 20 KiB**，`rvm` 40 KiB；
  - ARM：`csc` **132 → 128 KiB**，`rcc` **140 → 136 KiB**，`sh` **28 → 24 KiB**，`rvm` 44 KiB。
  - 对比同 opt 的 clang 仍有差距：RV32 `csc` 124/100、`rcc` 136/124、`sh` 20/16、`rvm` 40/28；
    ARM `csc` 128/96、`rcc` 136/120、`sh` 24/16、`rvm` 44/32（toscc/clang）。

**`-Oz` 体积结果（64 个用户程序合计，对比 clang `-O2`）**：
- RV32 `.tos` **275,124 B（−8.69%）**，raw **385,520 B（−6.12%）**；
  上一轮 286,837 / 402,336，本轮 −11,713 B（−4.08%）/ −16,816 B（−4.18%）。
- ARM `.tos` **293,132 B（−17.97%）**，raw **409,212 B（−13.04%）**；
  上一轮 306,158 / 428,800，本轮 −13,026 B（−4.25%）/ −19,588 B（−4.57%）。
- 默认 `-O2` 复核：ARM raw 521,948 B（不变）；RV32 raw 440,352 B（+16 B，sret 尾调用
  跳过修正/顺序差异），`.tos` 306,037 / 335,201 B。

**验收（代码 `fae8f92`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`git diff --check` 干净；`go run ./cmd/tos build -target rv32`
  与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。


## 133. toscc：`-Oz` 活跃性/布尔链压缩与 ARM `tbh` 跳转表（2026-12-25，`7ee619f`）

在 §132 基础上继续压缩 `-Oz`（默认 `-O2` 路径保持不变）：

- **RV32 精确调用实参标注**：size 模式直接调用发射 `# goc32args=...` 注释，
  `rv32LineUseDef` 据此只把实际寄存器实参标为活跃，避免未用的 a4-a7 阻止死代码消除；
  `rv32CallThroughSource`/`rv32FoldBoolCompareMode` 在 size 模式识别完整 ALU 覆盖。
- **RV32 CFG 活跃性死纯指令删除**：`rv32ZeroRegsAfterRename` 之后新增
  `rv32DropDeadPureLive`，利用最终重命名文本的 CFG 活跃性删除跨分支仍死的
  `li`/`la`/纯 ALU 指令；`la` 仅在 size 流程视为 plain。修复 `rv32LiveAfter`
  丢弃条件分支自环后继的缺陷（`rec_sum` 自环指针递增被误删、RV32 `pointers -Oz`
  挂死），新增 `TestLiveAfterSelfLoopCarry` 等测试。
- **短路线布尔链**：`ThreadBoolChainLoads` 仅在 size 模式（解析时经
  `ParseModuleForTargetSize`，内联后再补跑）在 join 支配下把存入后续布尔槽的
  use 替换为已知 VBool，删掉链式 `&&`/`||` join；默认 `threadBoolLoads` 保留原
  单 use 规则。
- **热点符号缓存阈值**：size 模式 RV32 `rv32HotSymbols` 3→2（上限 16），ARM
  `armHotSymbols` 3→2（上限 16→32）。
- **ARM dense switch 跳转表**：size 模式密集 i32 switch 支持 `tbh` 内联表；汇编器
  新增 `tbh`/`tbb` 编码与 `.tbhword`、链接器新增 `ARMTBH` 重定位；
  `armThreadBlocks` 只对前向目标重定向并保留 `.tbhword` 引用（反向/循环回边保留
  forward trampoline），`armBranchTargets`/`armLoopLabelRefs` 计入表引用。
  ARM `-O2` 仍走原比较链（§109 的真板负结果只针对热路径，本轮仅在 size 模式启用）。
- 实验性常量槽缓存（prologue `li` 初始化）评测为中性偏负，已删除零残留。

**`-Oz` 体积结果（64 个用户程序合计，对比 clang `-O2`）**：
- RV32 `.tos` **270,770 B（−10.14%）**，raw **377,492 B（−8.08%）**；
  上一轮 275,124 / 385,520，本轮 −4,354 B（−1.58%）/ −8,028 B（−2.08%）。
- ARM `.tos` **289,465 B（−19.00%）**，raw **401,828 B（−14.61%）**；
  上一轮 293,132 / 409,212，本轮 −3,667 B（−1.25%）/ −7,384 B（−1.80%）。
- 默认 `-O2` 复核：RV32 raw 440,352 B / `.tos` 306,037 B、ARM raw 521,948 B /
  `.tos` 335,201 B，与 §132 一致。

实际默认窗口（`csc/rcc/sh=-Oz`，`rvm=-O2`，4 KiB 粒度）：
- RV32：`csc` **124 → 120 KiB**，`rcc` 136 KiB，`sh` 20 KiB，`rvm` 40 KiB。
- ARM：`csc` 128 KiB，`rcc` 136 KiB，`sh` 24 KiB，`rvm` 44 KiB。
- 对比同 opt clang 仍有差距：RV32 `csc` 120/100、`rcc` 136/124、`sh` 20/16、`rvm` 40/28；
  ARM `csc` 128/96、`rcc` 136/120、`sh` 24/16、`rvm` 44/32（toscc/clang）。

**验收（代码 `7ee619f`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`git diff --check` 干净；`go run ./cmd/tos build -target rv32`
  与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。


## 134. toscc：`-Oz` 大帧/64 位移位流水线、单调用点内联、ARM 池 DSE 与死 ALU（2026-12-25，`ff76b18`）

在 §133 基础上继续压缩 `-Oz`（所有新优化仅在 `SizeLevel > 0` 启用，默认 `-O2` 保持不变）：

- **RV32 大帧/64 位移位函数进入完整 size 流水线**：`peepholeRV32FuncOpt` 的
  `largeFrame` 提前返回只在 `-O2` 保留；`-Os`/`-Oz` 对含 `li t5/t6` 的函数继续跑后续
  peephole。验证发现并修复 3 个潜伏缺陷：
  - `rv32CacheOneLoopSlot` 把回跳到函数符号的尾调用当成循环回边，把 preheader load
    插到函数入口标签之前（入口跳过 load，`tail u64` 出错）；现在拒绝非 `.L` 符号作为
    循环头。
  - `rv32DropPoolStores` 在分支目标标签清空活跃集，导致 64 位移位 join 后的 reload
    仍在而 `goc32pool` store 被删（`tail u64` 出错）；现在跨标签保守保持活跃。
  - `rv32HoistLoopConstants` 删除 `q0/q1` 常量物化时，分支目标慢路径仍先读后写该寄存器
    （64 位移位慢路径），`extended_ops` 的 `div64` 出错；现在检测块首读取，不安全时
    不 hoist。
- **RV32 `-Oz` 单调用点小辅助函数内联**：`InlineSmallSize` 仅内联调用点恰好为 1、
  私有且不超过 16 条 IR 指令的函数（多调用点实验会放大代码，已移除）；随后执行
  `ReoptimizeAfterInline`。
- **ARM size 模式 `armPoolDSE` 大帧跟踪**：跟踪已知 `r4` 及 `movw rX,#N; add rX,sp`
  / `add rX,sp,#N` 物化的帧地址；偏移在池范围外时不再整函数放弃，进入池内或
  `r4` 未知则保守返回原文。
- **ARM size 模式大帧 push/pop**：大帧也允许 `push/pop` 携带 `r4`（不再因
  `L.end > 4096` 退回逐寄存器保存）；`-O2` 阈值与保存清单不变。
- **ARM size 模式 `armDropDeadAlu`**：删除直线块内目标在读取前被覆盖的非标志 ALU；
  在分支/调用/标签/IT 处停止，保留 `push` 列表读取与 `movt` 对目标低半的读取。
- **ARM size 模式入口标签槽转发**：`armSlotForward` 只对确实被分支/表引用的标签清空
  槽缓存（未引用的 `.L<fn>_entry` 保持转发）；`-O2` 仍在所有标签清空，被引用标签
  在 size 模式也清空。
- 新增 `TestArmPoolDSESizeLargeFrameScratch`、`TestArmPoolDSELargeFrameImmediateAdd`、
  `TestArmPoolDSEBailsOnUnknownR4`、`TestArmPoolDSEBailsOnR4IntoPool`、
  `TestArmDropDeadAlu*`、`TestArmSlotForwardUnreferencedLabel`/`...ReferencedLabelClears`、
  `TestPoolStoreKeptAcrossShiftJoin`、`TestCacheLoopSlotsSkipsFunctionSymbol`、
  `TestRV32HoistLoopConstantsKeepsBranchLiveQ0`；`TestArmFusedGEPAppliesFoldedOffset`
  接受入口转发暴露的等价 `adds r3, r0, #4` 融合形式（单独测试提交 `c49beba`）。

**`-Oz` 体积结果（64 个用户程序合计）**：
- RV32 `.tos` **267,682 B**，raw **369,172 B**；相对 `7ee619f` 的
  270,770 / 377,492 减少 **3,088 B（−1.14%）/ 8,320 B（−2.20%）**。
- ARM `.tos` **280,777 B**，raw **386,468 B**；相对 `7ee619f` 的
  289,465 / 401,828 减少 **8,688 B（−3.00%）/ 15,360 B（−3.82%）**。
- 与真实同 opt clang `-Oz` 基线（`build/tmp-size/clang_oz_fresh.json`，重编全部 64
  程序；旧 `clang_sizes.json` 的 `normal` 是混合构建，不作为同 opt 基线）相比：
  RV32 仍大 +42,462 B（+18.85%）/ +85,796 B（+30.28%），ARM 仍大
  +71,521 B（+34.18%）/ +132,312 B（+52.06%）。
- 重点程序（`-Oz`，raw / `.tos`）：RV32 `sh` 14,816/10,968 → **14,736/10,932**
  （−80/−36），`rvm` 20,292/12,389 → **17,236/11,592**（−3,056/−797）；
  ARM `sh` 17,012/12,449 → **16,756/12,251**（−256/−198），`rvm`
  17,628/12,262 → **15,932/11,462**（−1,696/−800）。
- 默认 `-O2` 复核：63/64 程序与 `7ee619f` 逐字节一致；`tools/` 目录在 `HEAD` 上
  就有编译顺序非确定性（raw 17,656/17,672 B 交替），因此 64 程序和为 raw
  440,336–440,352 B / `.tos` 306,026–306,037 B（ARM 精确 521,948 / 335,201 B）。

实际默认窗口（`csc/rcc/sh=-Oz`，`rvm=-O2`，4 KiB 粒度）：
- RV32：`csc` 120 KiB，`rcc` 136 KiB，`sh` 20 KiB，`rvm` 40 KiB（均不变）。
- ARM：`csc` **128 → 124 KiB**，`rcc` 136 KiB，`sh` 24 KiB，`rvm` 44 KiB。
- 对比同 opt clang 仍有差距：RV32 `csc` 120/100、`rcc` 136/124、`sh` 20/16、
  `rvm` 40/28；ARM `csc` 124/96、`rcc` 136/120、`sh` 24/16、`rvm` 44/32
  （toscc/clang）。

**验收（代码 `ff76b18`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`git diff --check` 干净；root `go test -v`
  无 FAIL（5 个既有 SKIP）；`go run ./cmd/tos build -target rv32` 与 toscc sample
  compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS（过程中抓出并修复 `tail u64` 与 `extended_ops div64`）。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。

## 135. toscc：`-Oz` 常量分支 CFG 折叠、RV32 稀疏/密集 switch 跳转表与帧逃逸清理（2026-12-25，`f935f15`）

在 §134 基础上继续压缩 `-Oz`（所有新优化仅在 `SizeLevel > 0` 启用，默认 `-O2` 保持不变）：

- **常量条件分支 CFG 折叠**：新增 `FoldConstantBranches`，把 IR 中常量条件的
  `br i1` 改成无条件分支并清理失效的 phi 入边与不可达块。此前 `do { ... }
  while (0)` 等宏展开会留下 `li r, #0; bnez r, L` 死分支，现从 lib.c 等运行时
  与用户代码中删除。新增 `TestFoldConstantBranchPrunesDeadEdge`。
- **RV32 帧逃逸清理**：size 模式下 `rv32EscapedFrame` 不再把函数序/尾声的
  `addi sp, sp, #imm` 当成逃逸的内部指针，因此被 store-load 转发后的死参数
  栈存储和不再需要的帧可被删除；`-O2` 保留原逃逸判断。新增
  `TestRV32EscapedFrameIgnoresSPAdjustInSizeMode`。
- **RV32 dense switch 跳转表（size 模式）**：`emitRV32SwitchTable` 把前向、非负
  密集 i32 switch 降为内联 s16 相对偏移表（`li/sub` 索引、`bgeu` 范围检查、
  `la` 表基址、`slli/add/lh/add/jalr zero, t3, 0`）。汇编器新增 `.rvtblword`，
  对象新增 `obj.RVTblOff`，链接器编码 `S+Addend-P` 为 s16；`rv32ThreadBlocksFunc`
  重定向并保护 `.rvtblword` 引用；RV32 文本 CFG 把间接 `jalr` 视为未知后继并保持
  全部寄存器活跃。新增 `TestRV32RvtblwordDirective` 与
  `TestRV32SwitchTableSizeOnly`。

**`-Oz` 体积结果（64 个用户程序合计）**：
- RV32 `.tos` **264,968 B**，raw **364,700 B**；相对 `ff76b18` 的
  267,682 / 369,172 减少 **2,714 B（−1.01%）/ 4,472 B（−1.21%）**。
- ARM `.tos` **280,123 B**，raw **383,736 B**；相对 `ff76b18` 的
  280,777 / 386,468 减少 **654 B（−0.23%）/ 2,732 B（−0.71%）**。
- 与真实同 opt clang `-Oz` 基线相比：RV32 仍大 +39,748 B（+17.65%）/
  +81,324 B（+28.70%），ARM 仍大 +70,867 B（+33.87%）/ +129,580 B（+50.98%）。
- 重点程序（`-Oz`，raw / `.tos`）：RV32 `sh` 14,736/10,932 → **14,704/10,925**
  （−32/−7），`rvm` 17,236/11,592 → **16,772/11,236**（−464/−356）；
  ARM `sh` 16,756/12,251 → **16,692/12,234**（−64/−17），`rvm` 保持
  15,932/11,462（本轮主要收益在 RV32 switch 表与运行时分支折叠）。
- 其他主要收益：RV32 `rcc` −944/−686、`pvm` −736/−634、`csc` −576/−439、
  `coremark` −552/−259；ARM `coremark` −684/−314、`csa` −128/−58。
- 默认 `-O2` 复核：RV32 306,037 B `.tos` / 440,352 B raw、ARM 335,201 B /
  521,948 B，与 §134 一致（`tools/` 目录既有编译顺序非确定性仍在，其余 63 个
  程序逐字节一致）。

实际默认窗口（`csc/rcc/sh=-Oz`，`rvm=-O2`，4 KiB 粒度）：
- RV32：`csc` 120 KiB，`rcc` **136 → 132 KiB**，`sh` 20 KiB，`rvm` 40 KiB。
- ARM：`csc` 124 KiB，`rcc` 136 KiB，`sh` 24 KiB，`rvm` 44 KiB（均不变）。
- 对比同 opt clang 仍有差距：RV32 `csc` 120/100、`rcc` 132/124、`sh` 20/16、
  `rvm` 40/28；ARM `csc` 124/96、`rcc` 136/120、`sh` 24/16、`rvm` 44/32
  （toscc/clang）。

**验收（代码 `f935f15`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`git diff --check` 干净；
  `go run ./cmd/tos build -target rv32` 与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。

## 136. toscc：`-Oz` RV32 后自增折叠与常量 64 位移位直降（2026-12-25，`81361fc`）

在 §135 基础上继续压缩 `-Oz`（所有新优化仅在 `SizeLevel > 0` 启用，默认 `-O2` 保持不变）：

- **RV32 后自增折叠**：新增 `rv32FoldPostInc`，把
  `addi tmp, src, imm; mv old, src; mv src, tmp` 在 `tmp` 于 CFG 活跃性上已死时
  改写为 `mv old, src; addi src, src, imm`。该形状来自 `a[i++]` 等表达式，
  在 `sh` 与 `lib.c` 运行时中大量出现；新增 `TestRV32FoldPostInc*`。
- **常量 64 位移位直降**：RV32/ARM 的 `emitBin64` 对常量移位计数
  （`0`、`1..31`、`32`、`33..63`）直接生成直线移位序列，不再走带分支的变量
  移位代码；新增 `irConstLow32` 以穿透前端为 C 移位量生成的
  `sext/zext/trunc/bitcast` 常量转换。`aeabi.c` 的 `tos_aeabi_*`/64 位除法
  辅助代码因此显著缩小。新增 `TestConstShift64LoweringSizeOnly`。
- 试验过 ARM 后自增 peephole，虽减少 raw 字节但使压缩 `.tos` 合计变大，
  已在提交前移除；未引入变量 64 位移位调用辅助函数方案（会使 coremark/mbench
  新链接 `__lshrdi3` 等反增体积）。

**`-Oz` 体积结果（64 个用户程序合计）**：
- RV32 `.tos` **263,688 B**，raw **360,164 B**；相对 `f935f15` 的
  264,968 / 364,700 减少 **1,280 B（−0.48%）/ 4,536 B（−1.24%）**。
- ARM `.tos` **279,753 B**，raw **382,008 B**；相对 `f935f15` 的
  280,123 / 383,736 减少 **370 B（−0.13%）/ 1,728 B（−0.45%）**。
- 与真实同 opt clang `-Oz` 基线相比：RV32 仍大 +38,468 B（+17.08%）/
  +76,788 B（+27.10%），ARM 仍大 +70,497 B（+33.69%）/ +127,852 B（+50.30%）。
- 重点程序（`-Oz`，raw / `.tos`）：RV32 `sh` 14,704/10,925 → **14,512/10,872**
  （−192/−53），`rvm` 16,772/11,236 → **16,724/11,200**（−48/−36）；
  ARM `sh` 16,692/12,234 → **16,516/12,162**（−176/−72），`rvm`
  15,932/11,462 → **15,772/11,398**（−160/−64）。
- 其他主要收益：RV32 `pvm` −1,424/−129、`coremark` −288/−54、`mbench`
  −144/−51、`xfer` −144/−46、`csc` −144/−30；ARM `pvm` −656/−71、`mbench`
  −208/−23、`coremark` −192/−14、`sleep` −176/−67、`csc` −160/−59。
- 默认 `-O2` 复核：RV32 raw 440,352 B / `.tos` 306,038 B（1 B 为既有 `tools/`
  目录非确定性；其余 63 程序逐字节一致），ARM 335,201 B / 521,948 B，与 §135
  一致。

实际默认窗口（`csc/rcc/sh=-Oz`，`rvm=-O2`，4 KiB 粒度）：
- RV32：`csc` 120 KiB，`rcc` 132 KiB，`sh` 20 KiB，`rvm` 40 KiB（均不变）。
- ARM：`csc` 124 KiB，`rcc` 136 KiB，`sh` 24 KiB，`rvm` 44 KiB（均不变）。
- 对比同 opt clang 仍有差距：RV32 `csc` 120/100、`rcc` 132/124、`sh` 20/16、
  `rvm` 40/28；ARM `csc` 124/96、`rcc` 136/120、`sh` 24/16、`rvm` 44/32
  （toscc/clang）。

**验收（代码 `81361fc`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`git diff --check` 干净；
  `go run ./cmd/tos build -target rv32` 与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。

## 137. toscc：`-Oz` RV32 非零位移 alloca 地址折叠（2026-12-25，`a943efd`）

在 §136 基础上继续压缩（仅 `SizeLevel > 0`；默认 `-O2` 保持不变）：

- `rv32FoldAddrAccess` 原先只识别 `addi p, base, OFF` 后的 `0(p)` 访问；现在经
  `rv32SplitMem` 解析访问位移，在总偏移仍对齐且落在 signed 12-bit 范围内时把
  `addi p, base, OFF; OP x, DISP(p)` 折成 `OP x, OFF+DISP(base)`。释放了 `aeabi.c`
  （`__ashldi3`/`__ashrdi3` 等）与 `sh`/lib 运行时中大量 `addi a4, sp, N;
  lbu/lw a4, 4(a4)` 形状；默认 `-O2` 仍只折零位移（`rv32FoldAllocaAddrs` 增加
  内部模式开关，旧调用/测试兼容）。新增
  `TestFoldAllocaAddrsNonZeroDisplacementSizeOnly`。

**体积结果**：
- RV32 `.tos` **263,681 B**，raw **358,292 B**；相对 `81361fc` 的
  263,688 / 360,164 减少 **7 B（−0.003%）/ 1,872 B（−0.52%）**。raw 收益广泛
  （`py` −1,312、`csa` −224、`rcc` −80、`coremark` −64、`sh` −32），压缩后
  `.tos` 有升有降（如 `csa` raw −224 但 `.tos` +153），合计仍小幅下降。
- ARM 无路径变化：`.tos` 279,753 B / raw 382,008 B 不变。
- 重点程序（`-Oz`，raw / `.tos`）：RV32 `sh` 14,512/10,872 → **14,480/10,865**
  （−32/−7），`rvm` 16,724/11,200 → **16,756/11,167**（+32 raw / −33 tos）；
  ARM `sh` 16,516/12,162、`rvm` 15,772/11,398 不变。
- 默认 `-O2` 复核：RV32 306,037 B `.tos` / 440,352 B raw、ARM 335,201 B /
  521,948 B，与 §136 一致。

实际默认窗口（`csc/rcc/sh=-Oz`，`rvm=-O2`，4 KiB 粒度）与 §136 相同：
RV32 `csc` 120、`rvm` 40、`rcc` 132、`sh` 20 KiB；ARM `csc` 124、`rvm` 44、
`rcc` 136、`sh` 24 KiB。

**验收（代码 `a943efd`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`git diff --check` 干净；
  `go run ./cmd/tos build -target rv32` 与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。

---

## 138. toscc：`-Oz` RV32 叶函数局部寄存器提升与变量 64 位移位（2026-12-25，`c55f1e8`）

在 §137 基础上继续压缩（仅 `SizeLevel > 0`；默认 `-O2` 保持不变）：

- RV32 size 模式下，非可变参数叶函数的直接标量局部变量寄存器提升阈值从
  默认 4 次访问降到 1 次：叶函数使用 caller-saved 寄存器不需要 save/restore
  配对，低于旧阈值的 store+reload 局部改为寄存器更省。默认 `-O2`、非叶函数
  与可变参数函数仍用原阈值。
- RV32 size 模式变量 64 位移位：低位 `32 - count` 改为 `sub t6, zero, q1`
  （RV32 移位量按 5 位掩码），`32 <= count <= 63` 分支省掉冗余的
  `addi q1, q1, -32`（掩码后的计数已经等于 `count - 32`）。默认 `-O2` 仍生成
  旧的 `li t6, 32; sub t6, t6, q1` 与 `addi q1, q1, -32`。
- 新增 `TestVarShift64LoweringSizeOnly` 与
  `TestRV32LeafSingleUseLocalSizeOnly` 覆盖默认/size 两条路径。
- 未保留实验：ARM `armFoldAddrRegions` 折叠重复 `add rX, sp, #off` 区域为直接
  `[sp, #total]` 访问，64 程序 raw 合计 -720 B，但压缩 `.tos` 合计 +160 B
  （`py` +219 B、`csa` +28 B），已放弃且未提交。

**体积结果**：
- RV32 `.tos` **263,527 B**，raw **358,028 B**；相对 `a943efd` 的
  263,681 / 358,292 减少 **154 B（−0.06%）/ 264 B（−0.07%）**。raw 收益覆盖
  35 个程序（`sh` −32，`msh`/`cpuprobe`/`gpio`/`spi`/`uart`/`i2c`/`swcost`/
  `stk`/`py`/`mbench`/`coremark`/`pvm`/`csc` 等各 −16），压缩后 `.tos` 多数
  下降，少数布局略增（`floattest` +18、`rcc` +15、`rvm` +4），合计仍净减。
- ARM 无路径变化：`.tos` 279,753 B / raw 382,008 B 不变。
- 重点程序（`-Oz`，raw / `.tos`）：RV32 `sh` 14,480/10,865 →
  **14,448/10,858**（−32/−7），`rvm` 16,756/11,167 → 16,756/11,171
  （raw 不变 / +4 tos）；ARM `sh` 16,516/12,162、`rvm` 15,772/11,398 不变。
- 同 opt clang `-Oz` 差距：RV32 +38,307 B `.tos`（+17.01%）/ +74,652 B raw
  （+26.34%）；ARM +70,497 B（+33.69%）/ +127,852 B（+50.30%）不变。
- 默认 `-O2` 复核：RV32 306,038 B `.tos` / 440,352 B raw（仅 `tools/`
  `.tos` +1 B 的既有目录顺序非确定性，其余逐字节一致）、ARM 335,201 B /
  521,948 B，与 §137 一致。

实际默认窗口（`csc/rcc/sh=-Oz`，`rvm=-O2`，4 KiB 粒度）与 §137 相同：
RV32 `csc` 120、`rvm` 40、`rcc` 132、`sh` 20 KiB；ARM `csc` 124、`rvm` 44、
`rcc` 136、`sh` 24 KiB。

**验收（代码 `c55f1e8`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`git diff --check` 干净；
  `go run ./cmd/tos build -target rv32` 与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。

---

## 139. toscc：`-Oz` ARM 大帧栈调整与 RV32 叶函数复制/取负折叠（2026-12-25，`32f5fc4`）

在 §138 基础上继续压缩（仅 `SizeLevel > 0`；默认 `-O2` 保持不变）：

- ARM Thumb-2 size 模式大帧：`adjustSP` 原先以 16 位 `sub sp, #508` /
  `add sp, #508` 分块（`rvm` 7,060 B 的 main 帧每侧 14 条）。现在在
  Thumb-2 目标上对 `1524 < n <= 65535` 的帧用 caller-saved `r12` 一次装载
  （`movw r12, #n`）并执行 `sub sp, sp, r12` / `add sp, r12`；默认 `-O2`
  与 ARMv6-M 仍走分块序列。新增 `TestArmAdjustSPLargeFrameSizeOnly`。
- RV32 size 模式叶函数提升后的复制清理：`rv32PromoteLeafSaved` 把
  callee-saved 寄存器改名为 caller-saved 后会露出先前复制折叠看不到的单用/
  死复制（如 `rvm` 64 位乘法路径），因此 size 模式在提升后再跑一次
  `FoldCopies`/`FoldSingleUseCopies`/`FoldMultiUseCopies`；`-O2` 不变。
- RV32 size 模式取负折叠：`rv32FoldNeg` 把 `li D, 0; sub D, D, S` 折成
  `sub D, zero, S`（要求 `S != D` 且无注释），消除 `fmul16`/`fdiv16` 等
  取负留下的零常量。新增 `TestRV32FoldNeg`、
  `TestRV32FoldNegSkipsSelfSource`、`TestRV32FoldNegSkipsComment`。

**体积结果**：
- RV32 `.tos` **263,400 B**，raw **357,820 B**；相对 `c55f1e8` 的
  263,527 / 358,028 减少 **127 B（−0.05%）/ 208 B（−0.06%）**。35 个程序
  变化，`.tos` 收益较大的是 `py` −18、`rvm` −16、`floattest` −15、`csc` −12、
  `piperace` −11、`screen` −10，少数布局略增（`sh` +6、`csa` +4、`coremark` +4）。
- ARM `.tos` **279,735 B**，raw **381,920 B**；相对上轮减少
  **18 B（−0.006%）/ 88 B（−0.02%）**。5 个程序变化：`rvm` −48 raw / −8 tos、
  `csa` −16 / −10、`stk` −16 / −6、`deep` −8 / −3、`py` 0 / +9。
- 重点程序（`-Oz`，raw / `.tos`）：RV32 `sh` 14,448/10,858 →
  14,448/10,864（raw 不变 / +6 tos），`rvm` 16,756/11,171 →
  **16,740/11,155**（−16/−16）；ARM `sh` 16,516/12,162 不变，`rvm`
  15,772/11,398 → **15,724/11,390**（−48/−8）。
- 同 opt clang `-Oz` 差距：RV32 +38,180 B `.tos`（+16.95%）/ +74,444 B raw
  （+26.27%）；ARM +70,479 B（+33.68%）/ +127,764 B（+50.27%）。
- 默认 `-O2` 复核：RV32 306,037 B `.tos` / 440,352 B raw（仅 `tools/`
  `.tos` −1 B 的既有目录顺序非确定性，其余逐字节一致）、ARM 335,201 B /
  521,948 B，与 §138 一致。

实际默认窗口（`csc/rcc/sh=-Oz`，`rvm=-O2`，4 KiB 粒度）与 §138 相同：
RV32 `csc` 120、`rvm` 40、`rcc` 132、`sh` 20 KiB；ARM `csc` 124、`rvm` 44、
`rcc` 136、`sh` 24 KiB。

**验收（代码 `32f5fc4`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`git diff --check` 干净；
  `go run ./cmd/tos build -target rv32` 与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。

---

## 140. toscc：`-Oz` RV32 phi 目标寄存器分配（2026-12-25，`08b0e07`）

在 §139 基础上继续结构性的寄存器分配改进（仅 `SizeLevel > 0`；默认 `-O2`
保持不变）：

- RV32 `planSSARegs` 原先无条件排除 `phi` 目标，循环/汇合 phi 总是留在栈槽。
  size 模式新增 `allowPhi`，允许单字 phi 目标参与全局 SSA 寄存器分配；默认
  `-O2` 仍排除 phi。`rv32.emitPhiCopies` 在单字路径检查 `e.alloc[in.Dst]`，
  把并行复制临时槽直接载入目标寄存器，省掉栈槽 store；所有入边值仍先写入
  phi 临时槽以保证并行复制语义与自环读取正确。
- 新增 `TestRV32EmitPhiCopiesToRegister` 与
  `TestPlanRV32SSARegsIncludesPhi`（含 `allowPhi=false` 拒绝跨块 phi 的检查）。
- 未保留实验：size 模式叶函数把 `planSSARegs` 分数阈值从 4 降到 1，相对本轮
  raw 少 288 B，但 64 程序 `.tos` 合计反增 23 B，已回退。

**体积结果**：
- RV32 `.tos` **262,501 B**，raw **357,900 B**；相对 `32f5fc4` 的
  263,400 / 357,820 压缩后减少 **899 B（−0.34%）**，raw 增加 80 B（+0.02%）。
  36 个变化程序的 `.tos` **全部下降**（降幅较大：`tools` −44、`sh` −36、
  `rawsink` −34、`edit` −33、`mbench` −33、`gpio` −32、`wheap` −32、
  `adc` −31、`coremark` −31、`lcdconsole` −31、`fb` −30）；少数 raw 略增
  （`py` +32，`piperace`/`screen`/`xfer`/`fsbench`/`hello_printf`/`pwm` 各 +16）
  但压缩后仍更小。
- ARM 无路径变化：`.tos` 279,735 B / raw 381,920 B 不变。
- 重点程序（`-Oz`，raw / `.tos`）：RV32 `sh` 14,448/10,864 →
  14,448/**10,828**（raw 不变 / −36 tos），`rvm` 16,740/11,155 →
  **16,724/11,126**（−16/−29）；ARM `sh` 16,516/12,162、`rvm` 15,724/11,390
  不变。
- 同 opt clang `-Oz` 差距：RV32 +37,281 B `.tos`（+16.55%）/ +74,524 B raw
  （+26.30%）；ARM +70,479 B（+33.68%）/ +127,764 B（+50.27%）。
- 默认 `-O2` 复核：RV32 306,038 B `.tos` / 440,352 B raw、ARM 335,201 B /
  521,948 B，与 §139 一致（仅 `tools/` 既有 ±1 B 目录顺序波动）。

实际默认窗口（`csc/rcc/sh=-Oz`，`rvm=-O2`，4 KiB 粒度）与 §139 相同：
RV32 `csc` 120、`rvm` 40、`rcc` 132、`sh` 20 KiB；ARM `csc` 124、`rvm` 44、
`rcc` 136、`sh` 24 KiB。

**验收（代码 `08b0e07`，2026-12-25）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32`
  build/vet/test PASS；`gofmt -l` 空；`git diff --check` 干净；
  `go run ./cmd/tos build -target rv32` 与 toscc sample compile PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch all --keep-log`：**ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（仅编译器改动，未上板）。

---

## 141. toscc：ARM 紧凑 `.rel.dyn` 与全局数据对齐打包降低内存窗口（2026-12-26，`e9652f7`）

本轮以**任务内存窗口**为主指标（`.tos` 大小次要）：

- ARM ELF 重定位改用紧凑 8 字节 `.rel.dyn`（`Elf32_Rel` + `R_ARM_RELATIVE`，
  链接期地址留在目标字作隐式 addend），动态表改为 `DT_REL`/`DT_RELSZ`/
  `DT_NULL`（24 B，原 `.rela.dyn` 每项 12 B + 32 B 动态表）。TinyOS 内核
  `apply_relocations_view` 已支持 `DT_REL` + `R_ARM_RELATIVE`，无需改内核。
  每项省 4 B：例如 `sh` 151 项 `.rela.dyn` 1,812 → `.rel.dyn` 1,208 B（−604），
  `csc` −1,996 B，`rcc` −1,328 B，`rvm` −1,252 B。
- 链接器在 `.rodata`、`.bss` 以及 `.data.rel.ro`/`.data`/`.got` 各 rank 内按
  对齐从大到小稳定排序，消除不同对齐全局之间的填充；`rvm` 再省 16 B，正好跨过
  窗口边界。
- 恢复 size 模式 ARM `armFoldAddrRegions`（此前仅因部分程序 `.tos` 增大被放弃；
  现在窗口/raw 优先保留，且关键程序 `.tos` 实际仍下降）。新增
  `TestARMUsesCompactRel` 与 `TestArmFoldAddrRegions*` 单测。

**内存窗口结果**（关键程序按生产 opt：`csc/rcc/sh=-Oz`、`rvm=-O2`）：

| 目标 | 程序 | ELF used（前→后） | 窗口（前→后） |
|---|---|---:|---:|
| ARM | `csc` | 124,488 → **122,432** | 124 → **120 KiB**（−4） |
| ARM | `rvm` | 42,224 → **40,960** | 44 → **40 KiB**（−4） |
| ARM | `rcc` | 135,376 → **134,056** | 136 → **132 KiB**（−4） |
| ARM | `sh` | 21,332 → **20,704** | 24 → 24 KiB |
| RV32 | `csc` | 121,464 → 121,440 | 120 → 120 KiB |
| RV32 | `rvm` | 40,240 → 40,224 | 40 → 40 KiB |
| RV32 | `rcc` | 134,924 → 134,926 | 132 → 132 KiB |
| RV32 | `sh` | 19,284 → 19,280 | 20 → 20 KiB |

64 程序按各自生产 opt 全量扫描：
- **ARM** 6 个程序各降一个 4 KiB 粒度，窗口合计省 **24 KiB**：
  `coremark` 24→20、`csc` 124→120、`py` 52→48、`rcc` 136→132、
  `rvm` 44→40、`smpbench` 8→4 KiB；ELF span 合计 884,736 → **860,160 B**
  （−24,576 B）。
- **RV32** 无窗口边界跨越，span 合计 851,968 B 不变。
- 关键 ARM 程序 `.tos` 也同步下降：`csc` 37,195→35,786、`rcc`
  29,346→28,451、`rvm -O2` 14,448→13,977、`sh` 12,162→11,717 B。

**验收（代码 `e9652f7`，2026-12-26）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32` /
  `goc32/internal/ld` build/vet/test PASS；`gofmt -l` 空；`git diff --check`
  干净；`go run ./cmd/tos build -target rv32` 与 toscc sample compile
  （rv32/arm）PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch rv32 --keep-log` 与
  `--arch arm --keep-log`：均 **ALL TESTS PASS**。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（toscc 链接器/后端改动，已过
  QEMU，未上板）。

---

## 142. toscc：size 模式 ARM PC 相对符号装载消除重定位（2026-12-26，`c6bb64e`）

继续以内存窗口为主指标：

- 新增 `obj.ARMPCRelWord` 与 Thumb 内部指令伪操作 `ldrpc rX, sym`：在
  Thumb-2 size 模式下展开为 4 字节对齐的
  `ldr.w rX, [pc, #4]` / `add rX, pc` / `b skip` / `.word S+addend-P`（需要时
  前导 `nop` 对齐）。literal 字正好位于 `add Rd, PC` 的 PC 值（P+8），链接器
  直接按 `S+addend-P` 写入，**不再产生 `.rel/.rela.dyn` 动态重定位条目**。
- ARM `symLit` 仅在 `SizeLevel > 0 && !v6m` 使用 `ldrpc`；默认 `-O2` 与
  ARMv6-M 保持旧 `ldr =sym` 形式。`peepholethumb` 把 `ldrpc` 视为只写目标
  寄存器、不读取目标旧值。新增汇编对齐/非对齐、链接器无动态段与后端 size/
  default 分流单测；另以独立提交 `0b75f96` 更新 hot-symbol 缓存测试，接受
  `ldrpc` 同样只物化一次符号地址。
- ARM `sh`、`rcc` 的 `.dynamic`/重定位表完全消失；`csc` 只剩 25 个数据指针
  重定位（200 B）。

**内存窗口结果**（关键程序按生产 opt）：

| 目标 | 程序 | ELF used（前→后） | 窗口（前→后） |
|---|---|---:|---:|
| ARM | `sh` | 20,704 → **19,984** | 24 → **20 KiB**（−4） |
| ARM | `csc` | 122,432 → **120,336** | 120 → 120 KiB |
| ARM | `rcc` | 134,056 → **132,648** | 132 → 132 KiB |
| ARM | `rvm`（`-O2`） | 40,960 → 40,960 | 40 → 40 KiB（默认不变） |
| RV32 | `sh/csc/rcc/rvm` | 不变 | 20/120/132/40 KiB |

64 程序生产 opt 全量扫描（相对 `e9652f7`）：
- **ARM** 新增 3 个程序跨越 4 KiB 粒度：`csa` 92→88、`sh` 24→20、
  `tools` 20→16 KiB，窗口合计再省 **12 KiB**；ELF span 合计
  860,160 → **847,872 B**（−12,288 B）。相对 `a538ed9` 累计 9 个 ARM 程序
  各降一档。
- **RV32** 无窗口边界变化（span 合计 851,968 B）。
- 关键 ARM `.tos` 同步下降：`sh` 11,717→11,129 B、`csc` 35,786→34,183 B、
  `rcc` 28,451→27,275 B。
- ARM 关键窗口现在 `csc` 120、`rvm` 40、`rcc` 132、`sh` 20 KiB
  （同 opt clang 96/32/120/16 KiB）。

**验收（代码 `c6bb64e`，2026-12-26）**：
- T0：root / `goc32` / `goc32/internal/as` / `goc32/internal/native32` /
  `goc32/internal/ld` build/vet/test PASS；`gofmt -l` 空；`git diff --check`
  干净；`go run ./cmd/tos build -target rv32` 与 toscc sample compile
  （rv32/arm）PASS。
- `python scripts/toscc-compile-all.py --arch all`：rv32/arm 53/53 + 11/11 PASS。
- `python scripts/toscc-regress.py`：rv32 8 + arm 3 PASS。
- `python scripts/toscc-diff.py --arch all --keep-log`：rv32 33/165/99、
  arm 33/132/66 全量 PASS。
- `python scripts/toscc-user.py --arch all --keep-log`：rv32/arm 各 11/11 PASS。
- `python scripts/toscc-behavior.py --arch rv32|arm --keep-log`：均
  **ALL TESTS PASS**（因主工作树 `build/` 被外部 `tools/test.py` 并发重写，
  两者在隔离 worktree 运行）。
- T1/T2 内核镜像、T3/T4 与真板测试 `NOT RUN`（toscc 汇编/链接/后端改动，
  QEMU 已验证，未上板）。

---

## 待办与未完成事项汇总（2026-12-24）

> 更新（§108–§125，第 83–100 轮）：下条 1 的 ARM 行为闸门已补跑 PASS；
> §109/§110 另记 ARM 负结果（tbh 跳转表、冷块下沉、call-target 缓存）与
> `ee_isdigit` 内联后尾声差异；§111 修正 IT 掩码低比特编码；§112 归并/矩阵
> 内层重写后 7073 ticks；§113 分支折叠与状态机重写后 6284 ticks；§114 矩阵
> 指针化/list_find 后 6186 ticks；§115 比较器缓存快速路径后 6013 ticks；
> §116 状态机头部/bench_state 后 5916 ticks；§117 状态机后变址后 5760 ticks；
> §118 matrix_sum/merge 哑尾后 5710 ticks；§119 状态机同状态数字紧循环后
> 5559 ticks；§120 首字符拆分/紧循环 cbz 后 5505 ticks；§121 bench_list 预
> 排序清理后 5469 ticks；§122 list_find 直接字节加载后 5410 ticks
> （1.301× clang），并记 Thumb cbz/cbnz 仅前向及高寄存器 SP-add 编码修复。

按"没做什么"如实记，不写成 PASS。

### 立刻要补的验证

1. **第 82 轮的 ARM 行为闸门未跑完**（见 §107）：`scripts/toscc-behavior.py --arch arm`
   必须重跑。动过 `goc32/internal/obj/obj.go` + `goc32/internal/ld/link.go` +
   `goc32/internal/as/thumb.go` 的 `obj.ARMB` 通路，未过闸门不能算可信。
2. **第 79/80 轮共用了一次闸门**（`%TEMP%\beh_arm_a31.log`，两轮改动同时在树里）。
   acceptance 卡片已注明是合并闸门；若要严格逐提交，需要退回 `d6f2b17` 单独跑。
3. **T4 soak：NOT RUN**。第 80–82 轮都改了指令数、帧布局与尾分支（`crc16` 等不再
   有帧），按 AGENTS.md 应在 `atk-dnr2350am-smp` 或 `rpi-pico2-smp` 上补 10 分钟。
4. **RP2040 `scripts/rp2040/accept.py`：NOT RUN**。第 82 轮属于 arch/共享通路，
   按 AGENTS.md 的 T3 矩阵要补 RP2040 与 Pico 2 两个镜像。
5. **Pico 2（`rpi-pico2-smp` / `-rv32-smp`）真板：NOT RUN**。目前所有 ARM 数字都来自
   ATK-DNRP2350AM；Pico 2 已按策略成为 closing gate，但本轮没在它上面跑。
6. **ESP32-C3：不适用**（改动不触及该路径）。

### 长期开口项（与本轮无关，仍未修）

7. §94 `TOSCC_EXTINLINE_ONLY='*'` 的 `0xEF` 崩溃。
8. §87 `rv32SinkColdArms` / `rv32DupJumpTail` 互斥缺陷。
9. `core_bench_state` 入口 3 条死 `add r0, sp, #k`（非近期引入，`ARM_ARGSPILL`
   只处理 store/load 对，不动纯地址计算）。
10. `armSpAddrFold` 与 `armFoldAddrBases`（`peepholethumb.go:145` 附近）职责相邻，
    边界未合并。
11. **r0-r3 不参与跨块分配**——这是矩阵内层寄存器耗尽的根因（`loadValTo` 硬编码
    scratch 契约）。要做需要一次发射器契约审计，改动面大，**用户尚未拍板**。
12. **用代码体积换展开度/驻留寄存器是否接受**（CRC 查表已 +419 B）——用户未表态。
13. 帧对齐用的 `sub sp, #4` / `add sp, #4`（帧实为 0 字节）不能简单删：AAPCS 要求
    调用边界 8 字节对齐，`push {lr}` 之后的 4 字节是补对齐的，删了会破坏 `ldrd`/
    `strd` 一类对齐要求。要省只能在分配器层面把帧大小整体算对。
14. 临时调试辅助 `goc32/internal/native32/zz_dbg_test.go` 已删除（零残留）；
    `scripts/tmp-cap.py`、`scripts/tmp-p4soak.py`、`user/tzd_abi_c2.c` 是历史未跟踪
    文件，按 AGENTS.md 不提交。
15. **已关闭（§127，`cd4049b`）**：`tests/toscc_diff/funcs.c` 在基线 `ee6aac5` 上编译报
    `main: unknown local %t80`（IR 优化删除间接 callee 局部定义，见 §108/§127）；
    `toscc-diff --arch rv32` 与 `--arch arm` 全量 33 样例现均 PASS（含 `funcs.c`）。
16. `armFoldMovesRet` 的 MLA 折叠依赖易失寄存器在标签处已死，与旧的
    `armHoistLoopInvariants`（`armPeepholeRet` 内）在不同 pass 顺序下存在潜在
    误删风险（§108）；本轮新 pass 已放到所有折叠之后，旧 pass 的顺序问题待修。
