# ATK 上板复测：块读 transtest + thread.c 改名（`1f5de2c`）

```text
commit:            1f5de2c（代码 a02cc93 transtest 块读、7ac7d0e kthread.c→thread.c）
change:            宿主脚本 read(1) → 4096 B 块读 + 2 ms 超时；thread shim 改名
baseline:          f413b84（ATK CDC GET 26.4–26.9 KiB/s，实为脚本上限）
target/config:     build all 默认镜像（18/18，config = target defaults），09:50 构建
board/port/image:  ATK-DNRP2350AM；CDC COM26（2E8A:000A）+ UART0 COM14（CH343 1A86:55D3）
toolchain:         go 1.27.1 windows/amd64；arm-none-eabi-gcc 16.2.0；python 3.13.12
host:              Windows / Git Bash
T3:                PASS — 四镜像 18/18、20/20、19/19、21/21
T4:                PASS — 两 SMP 各 10 分钟，58 / 67 cycles，#93 判据 0 次
kthreads:          PASS — 两 SMP all ok（thread.c 改名后仍正常）
xfer:              PASS — CDC 6/6 + 2/2，**GET 34.7 / 35.5 KiB/s**；UART0 8.0 不变
```

## 关键修正：27 KB/s 量的是脚本，不是板子

`a02cc93` 的根因说明写得很准：旧 `transtest.read_line()` 是 `self.s.read(1)`，
一条 1377 字节的 xfer 行要 1377 次 pyserial/驱动往返。所以 `f413b84` 上测到的
26.4–26.9 KiB/s **是宿主读循环的上限，不是 ATK 的 USB 能力**。

同一块板、同一镜像换成块读脚本后：

| 尺寸 | 旧脚本 GET | 新脚本 GET | PUT |
|---|---|---|---|
| 1 KiB | 15.6 | **18.2** | 7.5 |
| 16 KiB | 25.4 | **31.6** | 16.8 |
| 64 KiB | 26.4 | **34.7** | 17.9 |
| 256 KiB | 26.9 | **35.5** | 18.4 |

64 KiB 单独一段：`PUT 17.8 / GET 34.1 KiB/s`，墙钟 45.74 s。

UART0（COM14）仍是线速上限，块读没有改变它：8.0 / 8.0 KiB/s，PUT 6.8–7.0。
四组合均 6/6 + 256 KiB 2/2，CRC round-trip，0 次 `tos> DONE`。

**结论**：控制台按输入选 sink 的收益比先前报告的更大（8.3 → ~35 KiB/s，≈4.2×），
先前 27 只是被脚本截断。PUT 仍 18 KiB/s，受宿主 128 B/2 ms 节奏限制，不是板子。

## T3：四镜像（UART0，含启动标记）

| 镜像 | 结果 |
|---|---|
| `atk-dnr2350am` | **18/18** |
| `atk-dnr2350am-smp` | **20/20** |
| `atk-dnr2350am-rv32` | **19/19** |
| `atk-dnr2350am-rv32-smp` | **21/21** |

## T4 / kthreads

| 项 | 结果 |
|---|---|
| T4 M33 SMP | **PASS** 10 min / 58 cycles / `piperace: ok` 58 |
| T4 RV32 SMP | **PASS** 10 min / 67 cycles / `piperace: ok` 67 |
| kthreads M33 | `all ok (0 failure(s))`，ratio 116%，`prodcons all bytes` |
| kthreads RV32 | `all ok (0 failure(s))`，ratio 83%，`prodcons all bytes` |

T4 的 `killintos> g`、`piperace: otos> k`、行内 `tos> ` 均 **0 次**；uptime 605.7 / 607.3 s
与 soak 时长吻合。`user/kthread.c → user/thread.c` 改名后 `-kthreads` 配置照常构建，
两镜像 `kthreadtest` / `kthreadtest leave` 全 ok。

## 没跑的

- RP2040 / Pico 2：不在本机。`thread.c` 改名只动 user 侧 shim 与 build 清单，
  `build all` 已覆盖四块 RP2350 目标与 RP2040 目标。
- `tosput` GUI / `tosstudio`：宿主工具，本次用 `transtest.py` 等价路径。
