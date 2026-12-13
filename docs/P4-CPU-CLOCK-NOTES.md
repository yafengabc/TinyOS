# ESP32-P4 CPU 实际 40 MHz 的定位（2026-12-13）→ 修复为 320 MHz（2026-12-14）

> 前半部分（§1–§7）是 2026-12-13 无板时的静态分析；**§8 是当天上板的结论**：
> 320 MHz 已经跑起来，0.9.0 按 320 MHz 发布。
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

## 5. 上板结果（2026-12-14）

- **带 `hp_clk_ctrl` bit0 写入的镜像不能启动**：`rst:0x7
  (HP_SYS_HP_WDT_RESET)` 循环，日志停在 `load:` 之后。说明 bit0 不是可以
  直接写的源选择（或需要 IDF 的 CPLL 切源序列/等待），已从启动路径删除。
- **撤掉写入、保留测量**（`p4_cpu_clock_init` 只读 + 打印）：启动稳定，
  `p4 cpu: 40 MHz (mtime/systimer), hp=1ffffffc`、`p4 sram: 34 MB/s`、
  `syst=16000000 Hz/16000`、`[smp] 2 of 2`。
- `/proc/cpuinfo` 现在报 **40.000 MHz**（测量值，不再说谎）；
  `sleep 1000` = 1.21 s（systimer 固定 1 kHz）；`coremark` 127
  iterations/s；`smpbench` single 977 ms、dual 1001+944 ms、speedup 1.95x。
- **结论**：0.9.0 的 P4 按 **40 MHz** 发布，release note 写真实频率；
  CPLL 源选择留作后续项（OPEN-ITEMS §48）。启动测量保留——以后无论谁把
  CPLL 修好，`p4 cpu:` 行会直接给出真实值。
  （**已被 §8 取代**：2026-12-14 当天就定位到顺序问题，320 MHz 已上板。）

## 6. 结论

- 400 MHz 不是“没配 CPLL”，而是 **CPU 源在 USB 复位后停在 XTAL**；
  `p4_cpu_to_400()` 少了最后一步“选 CPLL”。
- 12-06/12-07 的 400 MHz 证据是 POR 路径，之后 12-13 打开 DTR 复位，
  所有启动都走 USB 复位，于是悄悄退回 40 MHz。
- 修法是 4 行左右（顺序 + 一行源选择）加一个启动测量；都是可回退的，
  但必须上板按 4.4 验证后才能算修复。

## 7. 参考

- `board/esp32p4-generic/platform.c`：`p4_cpu_to_400()`、`p4_cpll_400()`、
  `plat_timer_init()` 的 `p4 clk:` 打印、`plat_cpu_hz()`。
- 验收卡：`2026-12-06-p4-cpu-320-fcf921b.md`（hp=0x1ffffffd、root0/1/2）、
  `2026-12-07-p4-clock-update-8bbfc55.md`（update 位两步写）、
  `2026-12-07-p4-smp-0a94c0a.md`、`2026-12-13-p4-smp-usj-e24813f.md`
  （40 MHz 现象与 10x 时基修正）。
- `docs/OPEN-ITEMS.md`：§40 的 CPLL 400 记录（3243-3261、3682-3700）、
  §46.2（40 MHz 观察）。

## 8. 修复：320 MHz 上板（2026-12-14）

### 8.1 三个根因

1. **地址没错，字段没错**。`0x50111040` = `LP_CLKRST` base + 0x40，就是
   `hp_clk_ctrl`，bits[1:0] = `hp_root_clk_src_sel`（0=XTAL、1=CPLL、
   2=FOSC）。它读成 `0x1ffffffc/d` 是因为同寄存器其余 enable 位默认就是 1，
   不是“读到了别的外设”。IDF 的 `clk_ll_cpu_set_src()` 也只写这一个字段。
2. **切源前 CPLL 没上电、没校准**。要点亮 CPLL 需要
   `PMU_IMM_HP_CK_POWER`（0x501150CC）的 tie-high 位（XPD、XPD_I2C、
   GLOBAL_ICG），再走 `HP_SYS_CLKRST_ANA_PLL_CTRL0`（0x500E60BC）的
   `cal_stop`/`cal_end`。IDF 顺序是
   `clk_ll_cpll_enable()` → `cal_stop=0` → `clk_ll_cpll_set_config()`
   （模拟分频，经 LP I2C）→ 等 `cal_end` → `cal_stop=1`。
   切到未锁定的 PLL 就是 `rst:0x7 (HP_SYS_HP_WDT_RESET)`。
3. **分频器顺序**。IDF 在上变频（40 → 320）时按 APB → SYS → MEM → CPU
   逐个写，每写一个脉冲一次 `root_clk_ctrl0.reg_soc_clk_div_update` 并等它
   自清；一次写完再切源会留下中间态（APB/MEM 超过 100/200 MHz 的限制）。

### 8.2 目标 320，不是 400

CPLL 频率只由模拟分频决定，`f = 40 MHz × div7_0`：复位值 `div7_0 = 8` →
**320 MHz**；400 MHz 需要 `div7_0 = 10`（ECO1 起 bit2/bit3 交换，
400 写 10、360 写 9）。板子只要 ≥320，就直接用 CPLL 的复位值，连模拟分频
都不用改；代码仍然显式写一遍 8 / 0x50 / 0x73，免得继承上次启动的残留值。

分频：CPU /1 = 320、MEM /2 = 160、SYS /1 = 160、APB /2 = 80
（MEM ≤ 200、APB ≤ 100）。`hp_clk_ctrl` 里那位叫 `hp_cpll_400m_clk_en`，
但名字不决定频率。

### 8.3 安全网：一次性尝试 + 常电域标记

`cal_end` 查不到就**不切源**（保持 XTAL，板子照常启动）。切源前在
`LP_SYS.lp_store0`（0x5011002C，常电域，HP WDT 复位不清）写标记，横幅
打完并 `plat_console_flush()` 之后才清。万一还是挂死，下一次启动读到标记
就跳过尝试并打印 `cpll: skipped, previous attempt did not return`——一次
错误尝试只花一次复位，不会再出现“刷进去就砖、只能反复拔插”。

### 8.4 上板结果（`esp32p4-smp`，COM19 / COM35）

```
p4 cpu: 320 MHz (mtime), 320 MHz (mcycle), hp=1ffffffd c0=00000000
p4 clk: hp=1ffffffd c0=00000000 c1=00000001 c2=00010000 stat=00000002 ...
p4 sram: cache-on 34 MB/s, cache-off 276 MB/s (384 KiB x4)
[smp] 2 of 2 CPU(s) online
```

- `hp` bit0=1 → 源 = CPLL；`c0` 的 CPU 分频字段 0 → /1；`c1` = 1 → MEM /2、
  SYS /1；`c2` 的 APB 字段 1 → /2。
- `stat`（`cpu_clk_status0`，0x500E60E0）的 bit2 名为 `reg_cpu_src_is_cpll`，
  实测读 **0**，但 `hp` 和 mtime/mcycle 都证明源就是 CPLL。这一位在本芯片上
  不可靠（多半只反映 `cpll_400m` 那条腿），判断源要看 `hp` + 实测频率。
  `freq`（`cpu_src_freq0`，0x500E60DC）原始值 0x1600 = 5632，单位未知，
  只作参考。
- **mtime 与 mcycle 都是 320 MHz**：两者 1:1，所以 `g_p4_mtime_hz` 就是
  CPU 频率，`/proc/cpuinfo` 报 **320.000 MHz**（不需要再除 10）。
- `cache-on 34 MB/s` 是 `plat_board_early` 在 40 MHz 时测的，`cache-off
  276 MB/s` 是切源后测的，比值 8.1x ≈ 主频比 8x，顺带证明切源生效。
- `sleep 1000` = 1.048 s（墙钟）；`uptime` 与墙钟一致（tick 仍在固定
  16 MHz SYSTIMER 上）；`smpbench` single **108 ms**（40 MHz 时 977 ms）、
  dual 109+111 ms、speedup 1.94x。
- `accept.py` UART0 **34/34**、`-p COM35`（USJ）**34/34**，包含 reboot 与
  littlefs 持久化；10 分钟 USJ soak 见验收卡。
- 复位路径都覆盖：USB-UART 复位（`rst:0x17`）每次启动都重新上电 → 校准 →
  切源；验收里的 `reboot`（SW 复位）同样回到 320。

### 8.5 代码落点

`board/esp32p4-generic/platform.c`：

- `p4_cpll_lock()`：PMU tie-high → `cal_stop=0` → `p4_cpll_cfg(8)` → 等
  `cal_end`（有上限）→ `cal_stop=1`，返回是否锁定。
- `p4_cpll_cfg(div7_0)`：经 LP I2C 写 `OC_REF_DIV=0x50`、
  `OC_DIV_7_0=div7_0`、`OC_DCUR=0x73`。
- `p4_div_set()` / `p4_bus_update()`：写 `[div-1]` 字段并脉冲/等待
  `reg_soc_clk_div_update`。
- `p4_cpu_to_cpll()`：APB → SYS → MEM → CPU，最后写 `hp_clk_ctrl` 的
  源字段。
- `p4_cpu_clock_init()`：`lp_store0` 一次性标记 + 启动横幅（mtime/mcycle/
  hp/root0）。
- `p4_measure_cpu_hz()` 同时测 `mtime` 和 `mcycle`（CSR 0xB00），两者一致
  才算数；`P4_TIMER_HZ` 只是测量失败时的 fallback。

### 8.6 还没做的

- 400 MHz：把 `p4_cpll_cfg(8)` 换成 `p4_cpll_cfg(10)`，分频和顺序都不用
  改；属于可选，不在 0.9.0 里赌。
- 掉电（POR）路径：POR 后源本来就是 CPLL，`p4_cpu_to_cpll()` 会跳过
  上电/校准只改分频（`sel == CPLL` 分支），逻辑上覆盖，但 0.9.0 的验收是
  USB 复位 + `reboot` 两条，POR 未单独跑。
