# ESP32-P4 USJ 控制台：静态审阅（无板，2026-12-13）

> **2026-12-14 更新**：§2.4 的 Ctrl-\ rescue 和 tick 轮询里的自动 D+
> 重连、以及 `scripts/esp32p4/rescue.py` 已全部删除——它从未真正恢复过
> 内核侧的停，且在没人读端口时每 15 s 空转一次重连（OPEN-ITEMS §49）。
> 下面保留当时的设计记录，`usj_drop_queued()` 这个 API 也已随删除。
>
> 背景：板子暂时不在手边。这篇只做代码级核对，不改行为；所有结论都标了
> `board/esp32p4-generic/platform.c` 的行号（commit `0f8ee99`），下一轮上板
> 按 §5 的清单验证。`accept.py 34/34`（UART0 与 USJ 各一次）和 10 分钟 USJ
> soak 525 轮已经在 `e24813f` 上跑过，这里讨论的是“还有哪些静态风险”。

## 1. 两条控制台在同一套代码里的分工

| | UART0（CH343，GPIO37/38） | USB-Serial/JTAG（USJ） |
|---|---|---|
| 角色 | primary sink，`console_sink` 总是先写它 | secondary sink，镜像；USB 输入后成为 active sink |
| TX | 直接写 128 字节 FIFO，满时**有界自旋**（`plat_console_primary_putc` L647） | 1 KiB ring（`USJ_TXQ` L520）+ 63 字节短包，非阻塞，满则丢并计数 |
| 排空 | 硬件自动（115200） | `usj_tx_drain()`：putc 时（L624）、hart0 空闲轮询（L1291）、wedge 检查 |
| RX | 轮询 FIFO（`plat_console_getchar` 末尾） | 轮询 OUT fifo（`EP1_CONF.OUT_DATA_AVAIL`），`tty_poll()` 每 1 ms |
| 中断 | 无 | **全部关闭**：INTMTX 源 22 不映射、CLIC line 21 写 0、`USJ_INT_ENA=0`（L1102 起） |
| 复位 | 无 | DTR 低 → 硬件整芯片复位（`USJ_CHIP_RST_DIS` 在 `plat_board_early` 清零） |

`console_sink` 的规则没变：最后输入的那条口是 active。`plat_console_getchar`
先读 USJ 再读 UART0，并用 `console_sink_note()` 记录来源（L856-895）。

## 2. 数据路径核对

### 2.1 TX（USJ）

- ring 是 **SPSC**：生产者 = 持有 console `out_lock` 的那个 hart（可能是
  hart1 上的任务），消费者 = **只有 hart0**（`usj_tx_drain` L553 对
  `cpu != 0` 直接返回）。
- 所以：shell/任务在 hart1 上连续输出、而 hart0 正在跑一个不 idle 的 CPU
  任务时，hart1 只能入 ring；ring 满 1 KiB 后丢字节（`g_usj_dropped++`）。
  hart0 一旦空闲（每轮空闲会 drain，L1291）或自己也写控制台，就会补发。
- 正常交互和 soak（`smpbench` + dd）没有触发，因为 hart0 在等子进程时会
  idle；这是“最坏情况”而不是常见路径。
- 这条路径没有中断，`usj_tx_kick()` 已删除；`usj_recommit()`（L584）只在
  fifo 卡住时重发一个 `WR_DONE`。

### 2.2 RX（USJ）

- `tty_poll()` 在 **hart0** 的 tick 和 idle 里跑（`process_tick` 只让
  `cpu_id()==0` 碰 tty）。USJ 的 OUT fifo 由 `plat_console_getchar` 读。
- 输入延迟上限 = 1 ms tick + 调度；和 UART0 一样。
- 控制字符/历史/Ctrl-\ rescue 都在同一层，USJ 不需要特殊处理；
  `usj_rescue_poll()` 在 tick 里推进（L1281 之前）。

### 2.3 流控

- `console_sink_can_take()` 在 active sink 是 USJ 时按 `usj_tx_room()` 限流；
  否则按 primary（UART0）走。
- `plat_console_tx_room()`（echo pacing）返回的是 **UART0** 的剩余空间，
  即使 USJ 是 active。保守，最坏把 echo 拖慢一个 UART0 FIFO 的排空
  时间（~11 ms），不会丢。

### 2.4 复位/下载/rescue

- DTR 低 + RTS 高 → 整芯片复位（硬件），`flash.py`/`esptool` 依赖它；
  关终端也会复位，这是 USJ 用户需要知道的行为。
- `0xC0` SYNC after DTR low → `usj_enter_download()`（getchar 里轮询，
  L864-877）。
- Ctrl-\ → `usj_rescue_start()`，tick 里 `usj_rescue_poll()` 重新上拉 D+。

## 3. 静态发现（按优先级）

> 2026-12-13 晚：P1-a 和 P1-b 已按下面的方案落到代码（usj_tx_lock
> 允许两 hart 排空；mailbox flash 写只在 cpu_count <= 1 时执行），
> **尚未上板验证**，按 §5 复测后才算修复。

### P1-a　TX 只有 hart0 能排空（已改，待上板）

`usj_tx_drain()` 的 `cpu != 0` 早退是为“IN_EMPTY 中断和 putc 并发”设计的；
现在中断已关，唯一的并发是 **hart0 空闲轮询** 和 **生产者 putc**。生产者
可能就在 hart1，且它已经持有 console `out_lock`。建议改成：

```c
static spin_t usj_tx_lock = SPIN_INIT;

static unsigned usj_tx_drain(void)
{
    uint32_t irq = plat_spin_lock_irqsave(&usj_tx_lock);
    ... /* 原循环 */
    plat_spin_unlock_irqrestore(&usj_tx_lock, irq);
}
```

并删掉 `cpu != 0` 早退；`plat_flash_park_poll` 里的 drain 也走同一把锁。
这样 hart1 的 putc 能自己把包推进 fifo（锁只包住几行寄存器操作，不跨
console 写）。需要上板验证：hart1 灌输出 + hart0 跑 CPU-bound 任务时
`g_usj_dropped` 是否为 0。

### P1-b　`mbox_flash_save()` 在任意 hart 的 trap 里写 flash

`plat_note_syscall()`（L491-505）在“收到过控制台输入后的第一个系统调用”里
调用 `mbox_flash_save()`；后者做 **ROM flash erase + write 512 B**（L1883-1887，
只关本 hart 中断）。这是 bring-up 的复位后取证：
- 在 hart1 的用户 syscall 里也会执行，和 hart0 的 littlefs 写共用 SPI
  flash 控制器，没有跨 hart 锁；
- 40 MHz 下一次 erase+write 是 100 ms~1 s 量级，落在 syscall 路径上。

建议删除（现在 USJ 本身可观测，取证价值已低于风险），或至少限制
`cpu_id() == 0` 且搬到 idle 轮询、拿 `fs_lock`。上板验证：删除后
`/proc/console`、`p4 last` 的既有用途（下一节）仍够用。

### P2-a　自旋预算按 400 MHz 写的

`plat_console_primary_putc` 的 2e6 次、`plat_console_flush` 的 6e6 次是按
“~3 cycles/spin @400 MHz”（15 ms / 44 ms）估的；实测 HP 核约 40 MHz
（`coremark` 126），最坏变成 **150 ms / 440 ms**。正常 FIFO 会排空
（2.4 ms/字节），但 UART0 被夹住/不接时会拖慢。建议用时间基准（systimer
或 tick）而不是固定次数。

### P2-b　wedge 看门狗的 15 s 仍可能误触发

`plat_flash_park_poll` 在 `!usj_free()` 持续 15 s 时做 50 ms D+ 掉线
（L1294-1330）。15 s 已覆盖 64 KiB dd 的 8.6 s，但更大的 erase/写（或
P1-b 的 mailbox 写）仍可能超过。既然中断风暴已经不存在，这个“重新枚举”
更像风险而不是恢复手段；建议删掉，或延长到 60 s 且只在 ring 非空时启用。

### P3　其它

- echo pacing 用 UART0 的 room（§2.3），可在 USJ active 时改用
  `usj_tx_room()`。
- `plat_irq_service()`（L1478）现在没有外来线可达，保留为 guard 即可；
  `/proc/console` 的 `int_raw`/`int_st` 只剩参考价值。
- `mbox_flash_report()` 仍会打印上一次的 mailbox；如果删 P1-b，这个
  `p4 last:` 行也就没有来源了（它同时也被 SYSTIMER 调试用过，删前确认）。
- 主机侧：Windows 的 CDC 读在长时间无数据后会在驱动层卡住（`smp -s`
  127 s 停顿那次），板子本身在 UART0 上仍可交互。这是主机行为，不是
  控制台 bug；T4 因此用 `smpbench` 而不是 `smp -s`。

## 4. 结论

- USJ 作为**轮询**控制台，功能路径是完整的：RX/TX/reset/download/rescue
  都有代码覆盖，且已用 `accept.py`（34/34）和 10 分钟 soak（525 轮）在
  `e24813f` 上验证。
- 静态上最值得先处理的是 **P1-a（TX 只有 hart0 排空）** 和
  **P1-b（syscall 里写 flash）**：前者影响 hart1 输出突发，后者是 SMP
  下的 flash 并发 + 延迟尖峰。两者都能在小改动内解决，但必须上板复测。

## 5. 上板复测清单（board 回来后）

1. P1-a：hart0 跑 `smpbench -w 50000000 <fd> <seed>`（或一个纯 CPU 循环），
   同时从 hart1 连续 `cat /bin/help`/`help` 多轮；看
   `/proc/console` 的 `drop`/`flush`，以及输出是否完整。
2. P1-b：删除后启动，键入第一条命令，测命令延迟（应无 100 ms+ 的尖峰），
   并确认 `p4 last:` 行的去留。
3. P2-a：拔掉 UART0（或把它 TX 短路到地）后跑 `help`，确认 USJ 输出不被
   UART0 的自旋拖慢；必要时改成时间基准。
4. P2-b：`dd of=/big.bin bs=4096 count=256`（1 MiB）期间看 `rescue` 计数
   是否仍为 0。
5. 回归：`accept.py` UART0/USJ 各 34/34；10 分钟 USJ soak（`smpbench` +
   dd/rm）0 失败。
6. 变体：把 `P4_CONSOLE_USJ` 置 0 再跑 `accept.py`，确认 UART0-only 路径
   没被 P1-a 的锁/删除影响。

## 6. 参考

- `drivers/serial/usj/usj.c`、`usj.h`：数据路径、ring、计数器、中断服务。
- `board/esp32p4-generic/platform.c`：`plat_note_syscall`、`usj_unwedge`、
  `plat_console_getchar`、`plat_flash_park_poll`、`mbox_flash_save`、
  DTR/下载/rescue/wedge。
- `board/esp32c3-generic/platform.c`：只有 `c3_usj_cfg` 和 console 胶水。
- `docs/OPEN-ITEMS.md` §40（USJ 中断/端点历史）、§42（EP1_CONF=0 是
  “主机没在读”）、§44（tick 里排空 ring 的风暴）、§46/46.1/46.2（本轮）。
- `docs/acceptance/2026-12-13-p4-smp-usj-e24813f.md`（上板证据）。


## 7. 共享驱动（2026-12-13，重构，无板）

C3 和 P4 原来各有一份 USJ 实现（`drivers/serial/esp32c3/usj_console.c`
和 P4 board 文件里的一份）。现在数据路径统一在
`drivers/serial/usj/usj.c` + `usj.h`：

- `usj_init(cfg)`：base、CONF0 pad 位、`irq_mode`（C3 = 1 中断驱动，
  P4 = 0 轮询）。
- `usj_putc`、`usj_tx_drain`（spin lock，两 hart 可调）、`usj_tx_room`、
  `usj_tx_pending`、`usj_getchar`、`usj_flush`、`usj_irq_enable` /
  `usj_irq_service`、`usj_recommit`、`usj_clear_latches`。
- 计数器 `usj_written/moved/dropped/packets`；`usj_on_drop()` 弱钩子
  （P4 用来记 busy/ctx/unwedge）。
- 板子只保留芯片特有的部分：P4 的 DTR/CHIP_RST/CFG_UPDATE、下载/rescue、
  pad override、wedge 看门狗、`/proc/console` 统计；C3 只传一个 cfg。
- `board.conf`：C3 和 P4 的 `drivers =` 都加 `drivers/serial/usj`；C3 旧的
  `drivers/serial/esp32c3` 已删除。

验证：`go build`/`go vet` PASS（test 仅既有 pinned）、T1 20/20、T2
rv32/rv32smp PASS；C3 与 P4 两个 target 都编译。**行为未上板复测**：
C3 的中断路径、P4 的轮询路径、两 hart 排空、DTR 复位/rescue 都要按 §5
和 0.9.0 门禁各跑一次。
