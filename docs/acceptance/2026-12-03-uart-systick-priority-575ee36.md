# UART RX 与 SysTick 同级：修掉 `tty_poll()` 重入（2026-12-03）

```text
commit:            575ee36
change:            UART0 RX 中断与 SysTick 同优先级；RP2040 的 SysTick/SVCall 重新分级
baseline:          452a372（代码）
target/config:     atk-dnr2350am-smp / rpi-pico2-smp / rpi-pico / rpi-pico-smp（构建）
board/port/image:  本机没有 RP 板：板级 `NOT RUN`
host:              Windows
T0:                PASS — go vet 无输出；go test -count=1 ./... 无 FAIL
T1:                PASS — build all 18/18
T2:                PASS — smoke x86/rv32/rv32smp/arm；soak 3/3
T3:                NOT RUN（2 Mbaud 突发需要在 RP2040 / ATK / Pico 2 上跑）
T4:                NOT RUN
```

## 1. 症状与根因

2 Mbaud 下偶发“空洞”（输入少字节）。UART RX ISR 和 SysTick 都调用
`tty_poll()`，而它不是可重入的（行缓冲、回显队列、历史都在里面改）：

- UART 在 **0x80**，SysTick 在 **0x20**（RP2350）/ **0x00**（RP2040）；
- 数字越小优先级越高，所以 **SysTick 会打断 UART ISR 的 `tty_poll()`**；
- 两边各改一半状态，随后一行就少字节或错位。

反过来把 UART 提到 SysTick 之上也一样会重入，所以正确做法不是“谁高”，
而是**两者互不抢占**。

## 2. 新的优先级表

| 优先级 | RP2350 ARM（4 位） | RP2040 M0+（2 位） |
|---|---|---|
| 0x00 | USBCTRL | USBCTRL |
| 0x20 | **SysTick = UART0** | — |
| 0x40 | SVCall | **SysTick = UART0** |
| 0x80 | — | SVCall |
| 0xE0 | PendSV | — |
| 0xC0 | — | PendSV（0xE0 在 M0+ 上落到 0xC0） |

- RP2350：`ARM_NVIC_IPR(33) = 0x20`，与 `plat_arm_systick_priority()` 相同；
- RP2040：M0+ 只有 0x00/0x40/0x80/0xC0 四级。USB 独占 0x00；SysTick 从
  0x00 挪到 **0x40**，SVCall 从 0x40 挪到 **0x80**，UART 用 **0x40**；
- “tick 必须高于 SVCall”仍然成立（0x40 < 0x80），idle 的 WFI 仍能被
  console 输入唤醒；
- RV32（Hazard3）没有 NVIC，不需要改。

## 3. 板侧要跑什么（`NOT RUN`）

1. **RP2040**（`rpi-pico` / `rpi-pico-smp`）：`baud 2000000` 后
   - 粘贴 4 KiB / `rawstorm 4096`，`diff` 原文件；
   - `xfer put` 64 KiB + CRC，`accept` 30/30；
   - 重点：之前的偶发空洞是否消失。
2. **ATK / Pico 2 ARM**：同样的 2M 突发 + `xfer put`。
3. **Pico 2 RV32**：UART 中断走 XH3IRQ，没有优先级；这轮也顺带确认
   2M 突发（`87cbe18` 的索引 `meiea` 之后）。

## 4. 如果仍有空洞（同日已实现，见 [UART RX ring](2026-12-03-uart-rx-ring-547f88f.md)）

优先级只解决“重入”这一半。另一半是 ISR 里逐字节 `tty_char()`：2 Mbaud 每
5 µs 到一个字节，行编辑 + 回显入队如果慢于这个速率，32 B FIFO 仍会溢出。
下一步是把 ISR 拆成：

1. `DR → raw ring`（每字节几个周期，ISR 只做这个）；
2. `tty_poll()` 留给 tick / PendSV / idle。

这样 ISR 时间与行编辑无关，也不再有重入问题。
