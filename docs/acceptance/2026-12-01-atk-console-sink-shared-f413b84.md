# ATK 上板复测：统一 console sink 策略（`562f490` 树，`f413b84`）

```text
commit:            f413b84（代码 562f490 console: one sink policy for every
                   two-console board；5278461 tosput 4 ms read timeout）
change:            三份板级重复的 sink 实现抽成 kernel/console_sink.c/h；策略不变
                   （最近有输入的一侧当主 sink，另一侧尽力而为，10 s 过期）
baseline:          5d93643（ATK CDC GET 26.6–27.2 KiB/s）
target/config:     build all 默认镜像（18/18，config = target defaults），09:10 构建
board/port/image:  ATK-DNRP2350AM；CDC COM26（2E8A:000A）+ UART0 COM14（CH343 1A86:55D3）
toolchain:         go 1.27.1 windows/amd64；arm-none-eabi-gcc 16.2.0；python 3.13.12
host:              Windows / Git Bash
T3:                PASS — 四镜像 18/18、20/20、19/19、21/21
T4:                PASS — 两 SMP 各 10 分钟，58 / 67 cycles，#93 判据 0 次
kthreads:          PASS — 两 SMP all ok
xfer:              PASS — CDC 6/6 + 2/2（GET 26.4–26.9），UART0 6/6 + 2/2（8.2）
```

## xfer（`lcdconsole` 全程 on）

| 组合 | 三档 | 256 KiB | PUT | GET |
|---|---|---|---|---|
| CDC COM26（`--dtr`） | **6/6** | **2/2** | 18.5 KiB/s | **26.4 / 26.9 KiB/s** |
| UART0 COM14 | **6/6** | **2/2** | 7.0 KiB/s | 8.2 KiB/s |

64 KiB 单独一段：`PUT 18.4 / GET 26.9 KiB/s`，墙钟 46.19 s。

```
CDC   1024 B  PUT 7.7   GET 15.6 KiB/s  crc32 58a1014c round-trip
CDC  16384 B  PUT 17.3  GET 25.4 KiB/s  crc32 40ce517d round-trip
CDC  65536 B  PUT 18.5  GET 26.4 KiB/s  crc32 15a38b77 round-trip
CDC 256 KiB   PUT 18.7  GET 26.9 KiB/s  crc32 9bb09dcb round-trip
UART 65536 B  PUT 7.0   GET  8.2 KiB/s  crc32 83f4d51c round-trip
UART 256 KiB  PUT 7.1   GET  8.2 KiB/s  crc32 46df7203 round-trip
```

与 `5d93643`（未抽公共模块）对照：CDC GET 26.9 vs 26.6–27.2，UART0 8.2 vs 8.2。
**重构没有引入行为或性能回归。**

## T3 / T4 / kthreads

| 项 | 结果 |
|---|---|
| T3 `atk-dnr2350am` | **18/18** |
| T3 `atk-dnr2350am-smp` | **20/20** |
| T3 `atk-dnr2350am-rv32` | **19/19** |
| T3 `atk-dnr2350am-rv32-smp` | **21/21** |
| T4 M33 SMP | **PASS** 10 min / 58 cycles / `piperace: ok` 58 |
| T4 RV32 SMP | **PASS** 10 min / 67 cycles / `piperace: ok` 67 |
| kthreads M33 / RV32 | `all ok (0 failure(s))`，threadbench 115% / 80%，`prodcons all bytes` |

T4 的 `killintos> g`、`piperace: otos> k`、行内 `tos> ` 均 **0 次**；uptime 606.3 / 608.2 s
与 soak 时长吻合。cycles 与 `5d93643` 的 58 / 67 相同。

## 结论

`562f490` 把 sink 策略从三份板级实现收进 `kernel/console_sink.c/h`，ATK 上的可观测
行为完全不变：CDC `get` 仍是 26–27 KiB/s，UART0 仍是 8.2，面板开屏不影响 cooked
输出，T3/T4/kthreads 全过。RP2040 / Pico 2 未接，未跑；两块板的 `plat_console_*`
改为调用同一份策略，`build all` 覆盖了构建。

> **后续修正（2026-12-01，`1f5de2c`）**：本卡测得的 CDC GET 26.4–26.9 KiB/s 实际是旧
> `transtest` 的 `read(1)` 宿主上限。换块读脚本后同一镜像为 34.7–35.5 KiB/s，见
> [2026-12-01-atk-block-read-1f5de2c.md](2026-12-01-atk-block-read-1f5de2c.md)。
