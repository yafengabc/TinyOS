# ATK 上板复测：console sink 按输入选路 + 脏行刷新（2026-12-01）

```text
commit:            5d93643（板级 5fcc846，宿主 ee80c64，92a3282 的脏行刷新在其下）
change:            控制台按输入选主 sink（CDC 输入后 UART 腿转 best effort）+
                   宿主块读；ACK 每次块往返，live 传输不会过期
baseline:          92a3282（LCD 脏行）；f751ef5（raw 跳过镜像）；84f883e（0.6.0）
target/config:     build all 默认镜像（18/18，config = target defaults），08:32 构建
board/port/image:  ATK-DNRP2350AM；CDC COM26（2E8A:000A）+ UART0 COM14（CH343 1A86:55D3）
toolchain:         go 1.27.1 windows/amd64；arm-none-eabi-gcc 16.2.0；python 3.13.12
host:              Windows / Git Bash
T3:                PASS — 四镜像 UART0 18/18、20/20、19/19、21/21
T4:                PASS — 两 SMP 各 10 分钟，58 / 67 cycles，#93 判据 0 次
kthreads:          PASS — 两 SMP all ok，threadbench ratio 85% / 83%
xfer:              PASS — CDC 6/6 + 2/2，**GET 26.6–27.2 KiB/s**；UART0 6/6 + 2/2 不变
```

## 要量的那一条：CDC 64 KiB get

`lcdconsole` 全程 **on**（默认值，未手工关闭）。同一镜像、同一次会话：

| 组合 | 三档 | 256 KiB | PUT | GET |
|---|---|---|---|---|
| CDC COM26（`--dtr`） | **6/6** | **2/2** | 18.6 KiB/s | **26.6 / 27.2 KiB/s** |
| UART0 COM14 | **6/6** | **2/2** | 7.0 KiB/s | 8.2 KiB/s |

时钟逐档：

```
CDC   1024 B  PUT 7.6   GET 15.9 KiB/s  crc32 4cac55ac round-trip
CDC  16384 B  PUT 17.4  GET 25.1 KiB/s  crc32 1897260c round-trip
CDC  65536 B  PUT 18.6  GET 26.6 KiB/s  crc32 bd086901 round-trip
CDC 256 KiB   PUT 19.0  GET 27.2 KiB/s  crc32 8b77709d round-trip
UART  1024 B  PUT 4.6   GET  2.4 KiB/s  crc32 1a4e55b0 round-trip
UART 16384 B  PUT 6.5   GET  8.0 KiB/s  crc32 2020d4b6 round-trip
UART 65536 B  PUT 7.0   GET  8.2 KiB/s  crc32 aefab7bf round-trip
UART 256 KiB  PUT 7.1   GET  8.2 KiB/s  crc32 b5d62349 round-trip
```

64 KiB `get` 单独跑一遍：`PUT 18.4 / GET 26.9 KiB/s`，整条命令墙钟 46.2 s（含 PUT + GET + 校验）。

**与前一棵树对照**（同一块板、同一条 CDC、同样 `lcdconsole on`）：

| 树 | CDC GET 64 KiB |
|---|---|
| `84f883e` | 8.3 KiB/s（且 `lcdconsole on` 时直接 stalled，需关屏） |
| `f751ef5` | 8.3 KiB/s（raw 跳过镜像，解除 stalled，但仍是 UART 速率） |
| **`5d93643`** | **26.6–27.2 KiB/s**（≈3.2×） |

卡里预测 ~40 KiB/s，实测 26.6–27.2。差距的原因是可解释的：PUT 仍受宿主 128 B/2 ms
节奏限制（18–19 KiB/s），GET 走 stop-and-wait 每 1024 B 一次 ACK 往返，且面板仍
每 5 拍刷脏行。**没有到预测值不代表回归**——对照 8.3 是实打实的 3.2 倍，UART0 完全不变。

## cooked 输出与面板观感

同一 CDC 会话（`lcdconsole on`）：

```
cat /bin/xfer > /dev/null   0.20 s
cat /readme.txt             0.20 s   (2.1 KB 输出)
ls /bin                     0.40–1.00 s
tools df                    0.80 s
```

切到 `lcdconsole off` 后同样两条 `cat` 都是 0.20 s——**开屏不再影响 cooked 输出**。
面板仍按脏行刷新，字符最终都会到达；`console_shutdown()` 会补一次 flush，最后一行不丢。

## T3：四镜像（UART0 COM14，含启动标记）

| 镜像 | 结果 |
|---|---|
| `atk-dnr2350am` | **ACCEPT OK 18/18** |
| `atk-dnr2350am-smp` | **ACCEPT OK 20/20** |
| `atk-dnr2350am-rv32` | **ACCEPT OK 19/19** |
| `atk-dnr2350am-rv32-smp` | **ACCEPT OK 21/21** |

0 FAIL。日志：`build/5d93643-t3-atk-*.log`。

## T4：两个 SMP 各 10 分钟（`lcdconsole on`）

| 镜像 | 结果 | #93 判据 |
|---|---|---|
| `atk-dnr2350am-smp` | **PASS**，10 min / 58 cycles / 10 commands，`piperace: ok` 58 | 0 次 |
| `atk-dnr2350am-rv32-smp` | **PASS**，10 min / 67 cycles / 10 commands，`piperace: ok` 67 | 0 次 |

`killintos> g`、`piperace: otos> k`、行内 `tos> ` 均 **0 次**；uptime 604.5 / 608.5 s
与 soak 时长吻合。cycles 从脏行刷新前的 48 / 62 升到 58 / 67——写者不再等 SPI。

## kthreads：两 SMP（-kthreads 配置）

| 镜像 | 结果 |
|---|---|
| `atk-dnr2350am-smp` | `kthreadtest: all ok (0 failure(s))`；threadbench ratio **85%**；`prodcons: all bytes delivered` |
| `atk-dnr2350am-rv32-smp` | 同上（ratio **83%**） |

ratio 从 `84f883e` 的 58% / 56% 提到 85% / 83%：控制台不再把写者按 UART 速率节流。

## 没跑的

- **RP2040 / Pico 2 的 CDC 回归**：两块板不在本机。板级代码三份（`rp2350-generic`、
  `rp2350rv-generic`、`rpi-pico`）是同一套逻辑，`build all` 覆盖了构建。
- **`edit` 的观感**：需要人眼看屏幕，本机无法自动判定；`xfer` 与 `cat` 已用秒表代替。
- **`tosput` / `tosstudio` GUI**：是宿主工具，本次只用了 `transtest.py` 的等价路径。
