# RP CDC 三端口对齐（2026-12-03）

```text
commit:            ca6c790
change:            RP2350 ARM 的 TX 只由泵搬；RV32 改用 cdc_rx_ring；
                   /proc/cdcstat 的 pending/dropped/tx 三个端口语义统一
baseline:          e5679ba
target/config:     rpi-pico / rpi-pico-smp / atk-dnr2350am-smp / atk-dnr2350am-rv32-smp
                   / rpi-pico2-smp / rpi-pico2-rv32-smp（构建）
board/port/image:  本机没有 RP 板：板级 `NOT RUN`
host:              Windows
T0:                PASS — go vet 无输出；go test -count=1 ./... 无 FAIL
T1:                PASS — build all 18/18
T2:                PASS — smoke x86/rv32/rv32smp/arm；soak 3/3
T3:                NOT RUN
T4:                NOT RUN
```

## 审计结果

三块 RP 的 CDC 驱动原本还有四处不一致：

| 项 | RP2040 | RP2350 ARM | RP2350 RV32 | 本轮处理 |
|---|---|---|---|---|
| RX 读取 | `cdc_rx_ring` | `cdc_rx_ring` | **直接 `tud_cdc_read_char()`** | RV32 改用共享 RX 队列 |
| TX 搬运 | 只由泵 | **泵 + IN 完成回调** | 只由 tick/poll | ARM 改成只由泵（`!from_isr`） |
| `cdcstat pending` | 恒 0 | 恒 0 | 真实值 | 三者都在 putc/write/drain 后更新 |
| `cdcstat dropped` | 恒 0（只在 `/proc/usbboot`） | 恒 0（同上） | 真实值 | 满环同时加 `g_cdc_diag[2]` 与 `g_usb_stat[2]` |
| `cdcstat tx` | 有 | 有 | **恒 0** | RV32 的 drain 累加 `g_usb_stat[3]` |

`usb_cdc_flush()` 仍然不同，但这是**锁顺序的必然**：RV32 的 drain 先拿
`g_tx_lock` 再拿 USB 锁，所以 flush 必须先 drain、最后只拿 USB 锁刷 FIFO；
ARM 的 flush 在 USB 锁内 drain。RV32 文件里的注释记录了反序导致的 33.5 s
reboot 静默。这一处保留差异。

## 为什么 TX 也要改

`d9e19b0` 在 RP2040 上量到：在 IN 完成回调里 drain，会让端点只拿到“上次完成
之后新追加的几字节”，SMP 下变成 ~5 B 的 bulk 包、17.2k 次中断/64 KiB；
停掉后 SMP GET 40.1 → 62.1 KiB/s。RP2350 ARM 一直保留着回调内 drain，是三个
端口里最后一个。顺带的好处：USB ISR 在优先级 0、UART 在 0x20/0x40，短 ISR
不会在 2 Mbaud 下压住 UART 的 32 B FIFO。

## 板侧要跑什么（`NOT RUN`）

1. ATK / Pico 2 ARM：CDC GET 64 KiB（4096/1024 块），期望 SMP 不再被 5 B 包
   拖慢；`/proc/cdcstat` 的 `pending/tx/dropped` 应随传输变化，不是恒 0。
2. Pico 2 RV32：同一 GET；另外确认 CDC 输入延迟（现在经过 1 ms 泵/中断队列，
   不再是 reader 直读）不影响 `xfer` 的 ACK 节奏。
3. RP2040：回归 GET + `dropped 0`，确认计数器现在与 ARM/RV32 同义。

C3 不使用这三个驱动，不受影响。
