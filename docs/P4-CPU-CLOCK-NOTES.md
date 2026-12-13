# ESP32-P4 CPU 实际 40 MHz 的静态定位（无板，2026-12-13）

> 板子不在手边，这篇只做代码/历史证据的比对，给出待上板验证的修法。
> 相关上板数据：`docs/acceptance/2026-12-06-p4-cpu-320-fcf921b.md`、
> `2026-12-07-p4-clock-update-8bbfc55.md`、`2026-12-07-p4-smp-0a94c0a.md`、
> `docs/OPEN-ITEMS.md` §40 的 CPLL 400 记录。

## 1. 现象

- `/proc/cpuinfo` 报 400 MHz（常量），但：
  - `coremark` = **126** iterations/s（400 MHz 的 RV32 应 ~700-1000）；
  - `smpbench` single = **887 ms**（12-07 卡是 90 ms，但那张卡用的是 10x
    慢的时基，真实时间也是 ~900 ms）；
  - mtime 实测 **40 MHz**：CLINT 判决实验里 `reload=400000` 时
    `sleep 1000` = 10.1 s、`reload=40000` 时 1.1 s；systimer（16 MHz 固定）
    与 mtime 的比例也给出同样结论。
- 时基修正后 uptime/墙钟已经正确（systimer tick 固定 1 kHz），所以“10x 慢”
  现在只会表现为 CPU 性能，而不是时钟。

## 2. 历史对照：12-06/12-07 的读数

`2026-12-06-p4-cpu-320-fcf921b.md`（POR 启动）：

```text
hp_clk_ctrl = 0x1ffffffd   CPU source = CPLL
root0 = 0x00000020         CPU divider 2 -> 160 MHz
root1 = 0x00000000         MEM divider 1
root2 = 0x00010000         APB divider 2
```

改分频后 CPU = CPLL/1 = **320 MHz**，mtime 实测 320 MHz；
`aac6f57`（12-07）把 CPLL 模拟寄存器写到 400，`OC_DIV_7_0` 回读 `0x0a`，
mtime 实测 **400 MHz**。当时的 `hp_clk_ctrl` 仍是 CPLL 源。

现在的启动打印：

```text
p4 clk: hp=1ffffffc c0=00000000 c1=00000001 c2=00010000
```

`hp` 从 `0x1ffffffd` 变成 `0x1ffffffc`——**只差 bit0**。12-06 卡把这一位
记作 “CPU source = CPLL”。也就是说：现在 CPU 的源不是 CPLL，而是
XTAL（40 MHz），所以 mtime=40、CoreMark 126、smpbench 887 ms 全部吻合；
`c0=0`（CPU/1）和 CPLL 寄存器都没有问题，问题在**源选择**。

**另一种解释（同一份证据也能成立）**：bit0 可能是 CPLL 的 lock/ready
状态，而不是源选择。若如此，bit0=0 表示 400 MHz 的模拟写没有锁住，CPU
回落到 XTAL。12-07 卡记录过 “OR_LOCK 在写完瞬间读 0，但 mtime 已经按 400
跑”，说明 lock 位在这颗芯片上不可靠；所以上板第一步应该先读回
`hp_clk_ctrl`/`OC_DIV_7_0`，再试写 bit0 看频率是否跳到 400，以区分
“源没切”还是“CPLL 没锁”。两种情况下的修法不同（前者补一行源选择，
后者要重做模拟校准/等锁）。

## 3. 什么时候变的：12-13 打开了 DTR 硬复位

- `plat_board_early()` 在 `P4_CONSOLE_USJ` 下清 `USJ_CHIP_RST_DIS`
  （commit `05acf8b`，2026-12-13），之后刷机脚本/关终端都走
  `CHIP_USB_UART_RESET`。
- 12-06/12-07 的测量用的是 POR（或旧的无复位路径），ROM 把 CPU 源留在
  CPLL；USB-UART 复位路径上 ROM 把源留在 XTAL（40 MHz）。
- `p4_cpu_to_400()` 只做三件事：MEM/APB/CPU 分频 + update pulse、CPLL
  模拟寄存器。**它从不写 `0x50111040`（hp_clk_ctrl）的源选择位**。所以：
  - POR 启动：源 = CPLL（ROM 设好的）→ 分频到 /1、CPLL 400 → 400 MHz；
  - USB 复位启动：源 = XTAL → 分频和 CPLL 都白做 → 40 MHz。
- 12-07 之后没人再读 `hp_clk_ctrl`；12-13 的时基修正把“10x 慢”从时钟
  问题变成了 CPU 问题，才暴露出来。

## 4. 建议修法（已按 4.2/4.3 落代码，待上板）

> 2026-12-13 晚的实现：p4_cpu_clock_init() = 现有分频/CPLL → 用固定
> 16 MHz 的 systimer 测 mtime（10 ms 窗口）→ 若测得 <200 MHz 且
> hp_clk_ctrl bit0=0，则置 bit0 再测一次；启动打印
> p4 cpu: N MHz (mtime/systimer), hp=...。P4_TIMER_HZ 变成 fallback，
> plat_cpu_hz() 返回测量值。**未上板验证**：按 4.4 跑过才算修复。

### 4.1 先区分“源没切”还是“CPLL 没锁”

上板第一步（只读 + 一次写）：

1. 读 `0x50111040`（hp_clk_ctrl）、`0x500E6004/8/C`、CPLL 的
   `OC_DIV_7_0`（block 0x67 addr 3）。
2. 在运行中的内核里把 `0x50111040` bit0 置 1，马上用 systimer 标尺测
   mtime 频率：
   - 跳到 ~400 MHz → **源没切**，按 4.2 的顺序修；
   - 仍是 ~40 MHz → bit0 不是源选择（或 CPLL 没锁），按 4.4 查 CPLL。
3. 这一步失败风险低（写一位），但要在能拔插的现场做。

### 4.2 顺序：先 CPLL，后分频，最后切源

```c
static void p4_cpu_to_400(void)
{
    u32 c1, c2, c0;

    /* 1. CPLL 320 -> 400，此时 CPU 还在 ROM 源（XTAL）上，改 PLL 安全。 */
    p4_cpll_400();
    /* 2. 等 PLL 稳定（systimer 1 ms 或固定循环），再动分频。 */
    ...
    /* 3. MEM/2, APB/2, CPU/1 + update（现有两步写保留）。 */
    ...
    /* 4. 选 CPU 源 = CPLL。ROM 在 USB-UART/SW 复位后把这里留在 XTAL
     *    （bit0=0，实测 40 MHz），POR 才是 CPLL（bit0=1）。 */
    *reg(0x50111040u) |= 1u;
}
```

注意现有顺序是“分频 → CPLL 400”：如果源已经是 CPLL，这等于在 CPU 运行
时改 PLL；如果源是 XTAL，则永远不切。改成上面的顺序对两种复位都安全。

### 4.3 启动时测真实频率，别再信常量

systimer 是固定 16 MHz，可以当标尺：

```c
/* 10 ms 窗口 = 160000 个 systimer counts */
uint64_t m0 = mtime_read();
uint32_t s0 = (uint32_t)syst_read64();
while ((uint32_t)((uint32_t)syst_read64() - s0) < 160000u)
    ;
uint32_t mhz = (uint32_t)((mtime_read() - m0) / 10000u);  /* 10 ms -> MHz */
kprintf("p4 cpu: %u MHz (mtime/systimer), hp=%08x\n", mhz, *reg(0x50111040u));
```

- 打印 ~40 或 ~400，现场就能判断源/CPLL 是否生效，不用 CoreMark。
- 把 `P4_TIMER_HZ` 从编译常量改成 **运行时测量值**（只影响 `tick_dt`、
  SRAM 带宽、`sram_read_mbs` 这些诊断）；systimer tick 仍然是固定
  `SYST_HZ = 16 MHz`，不受影响。
- `plat_cpu_hz()` 也应返回测量值（`/proc/cpuinfo` 不再说谎），测到 40 时
  至少是诚实的。

### 4.4 上板验证清单

1. `flash.py --fs`（USB 复位）后启动：`p4 cpu:` ≈400 MHz，`hp` bit0=1；
   `coremark` ~700-1000、`smpbench` single ~90 ms、`sleep 1000` ~1.1 s。
2. 断电重上电（POR）再测一次：同样 ≈400 MHz（两条复位路径都覆盖）。
3. 若仍是 40：打印 `hp_clk_ctrl`、`root0/1/2`、CPLL 回读
   （`OC_DIV_7_0`、`OR_LOCK`），确认是源没切、CPLL 没锁、还是 ROM 在
   我们之后又改了。
4. 回归：`accept.py` UART0/USJ 各 34/34；10 分钟 USJ soak（smpbench +
   dd/rm）0 失败；`P4_CONSOLE_USJ=0` 的 UART0-only 也过一遍。
5. 风险：CPLL 未锁定时切源可能挂死（需要拔插）。先写 CPLL、等 1 ms、
   读回 `OC_DIV_7_0=10` 再切源；切源前把 `hp` 的原值打印出来，失败时
   至少知道停在哪一步。

## 5. 结论

- 400 MHz 不是“没配 CPLL”，而是 **CPU 源在 USB 复位后停在 XTAL**；
  `p4_cpu_to_400()` 少了最后一步“选 CPLL”。
- 12-06/12-07 的 400 MHz 证据是 POR 路径，之后 12-13 打开 DTR 复位，
  所有启动都走 USB 复位，于是悄悄退回 40 MHz。
- 修法是 4 行左右（顺序 + 一行源选择）加一个启动测量；都是可回退的，
  但必须上板按 4.4 验证后才能算修复。

## 6. 参考

- `board/esp32p4-generic/platform.c`：`p4_cpu_to_400()`、`p4_cpll_400()`、
  `plat_timer_init()` 的 `p4 clk:` 打印、`plat_cpu_hz()`。
- 验收卡：`2026-12-06-p4-cpu-320-fcf921b.md`（hp=0x1ffffffd、root0/1/2）、
  `2026-12-07-p4-clock-update-8bbfc55.md`（update 位两步写）、
  `2026-12-07-p4-smp-0a94c0a.md`、`2026-12-13-p4-smp-usj-e24813f.md`
  （40 MHz 现象与 10x 时基修正）。
- `docs/OPEN-ITEMS.md`：§40 的 CPLL 400 记录（3243-3261、3682-3700）、
  §46.2（40 MHz 观察）。
