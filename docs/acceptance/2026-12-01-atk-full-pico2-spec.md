# ATK-DNRP2350AM 按 Pico 2 规格全量测试（2026-12-01）

```text
commit:            79b1c0b（固件实现仍是 84f883e；84f883e..79b1c0b 的 diff 只落在
                   docs/、README、scripts/mksdk.py、configs/release.conf、
                   internal/build/config_test.go，kernel/user/drivers/board 零改动）
baseline:          2026-11-26 ATK 四镜像 accept33（ca0df04）；issue #94 最终树 Pico 2 规格
target/config:     build all 默认镜像（18/18，config = target defaults）；
                   kthreads 用 configs/atk-dnr2350am-{smp,rv32-smp}-kthreads.conf
board/port/image:  ATK-DNRP2350AM；CDC COM26（2E8A:000A）+ UART0 COM14（CH343 1A86:55D3）
toolchain:         go 1.27.1 windows/amd64；arm-none-eabi-gcc 16.2.0；python 3.13.12
host:              Windows / Git Bash
T0/T1/T2:          同 #94 最终树（本卡不重复；镜像由 build all 23:52 生成，18/18）
T3:                PASS — 四镜像 UART0 18/18、20/20、19/19、21/21（含启动标记）
T4:                PASS — 两个 SMP 各 10 分钟，48 / 62 cycles，#93 判据 0 次
kthreads:          PASS — M33 SMP / RV32 SMP 均 all ok，prodcons all bytes delivered
xfer:              PASS — CDC 6/6 + 256 KiB 2/2；UART0 6/6 + 256 KiB 2/2
                   （前置条件：lcdconsole off，见下）
```

## 端口映射与刷机方式

| 口 | 设备 | 说明 |
|---|---|---|
| COM26 | ATK CDC（2E8A:000A） | 应用 console；RV32 镜像需 DTR 断言才输出 |
| COM14 | ATK UART0（CH343 1A86:55D3） | 捕获启动标记、跑 accept33 |

CH343 的 DTR/RTS 不接 BOOTSEL/RESET，所以 T3 采用与 Pico 2 相同的时序：先让
`accept33.py` 打开 COM14 进入 BOOTSEL 等待，再从 CDC COM26 发 Ctrl-D 触发
`reset_usb_boot()`。包装脚本 `build/run_accept33_uart0.py`（不入库）已参数化端口。

## T3：四镜像（UART0 COM14，含启动标记）

| 镜像 | 结果 | 说明 |
|---|---|---|
| `atk-dnr2350am` | **ACCEPT OK 18/18** | `[B]..[E]` 启动标记、`df 3670016`、`deep 3` canary、csc/rvm/rcc |
| `atk-dnr2350am-smp` | **ACCEPT OK 20/20** | 加 `smpbench 2.01x`、`smp -s` 双 worker |
| `atk-dnr2350am-rv32` | **ACCEPT OK 19/19** | 加 `[A] pre-pll` 时钟快照 |
| `atk-dnr2350am-rv32-smp` | **ACCEPT OK 21/21** | 加 `[A]` 快照、`smpbench 1.90x` |

0 FAIL。日志：`build/final-t3-atk-uart0-atk-dnr2350am*.log`（四个）。

**构建方式很关键**：先期用 `-config configs/*-kthreads.conf` 构建的镜像只有 15/20、
16/21——5 个 `D prot` 全 FAIL，因为 kthreads 配置沿用了 base board 的 `[user] exclude`
（去掉 `prot`、`stk`、`deep` 等程序），板子上 `prot` 回报 `unknown applet prot`。
改用 `go run ./cmd/tos build all`（config = target defaults）重建后，四镜像全部满项通过。
这不是功能失败，是镜像内容差异；ATK 的默认 board.conf 本身仍带 kthreads feature。

## T4：两个 SMP 镜像各 10 分钟

| 镜像 | 结果 | #93 判据 |
|---|---|---|
| `atk-dnr2350am-smp` | **PASS**，10 min / 48 cycles / 10 commands，`piperace: ok` 48 | 0 次 |
| `atk-dnr2350am-rv32-smp` | **PASS**，10 min / 62 cycles / 10 commands，`piperace: ok` 62 | 0 次 |

- `killintos> g`、`piperace: otos> k`、行内插入 `tos> ` 三项均 **0 次**，无 reboot/panic。
- 版本证据：`uptime` 614.1 s / 681.5 s，与 10 分钟 soak 吻合，镜像为 23:50 的 build all 产物。
- RV32 SMP 的 CDC 在本机必须 DTR 断言，用 `build/soak_cdc_dtr.py`（不入库）包一层
  `setDTR(True)` 后运行；直接 `soak_board.py` 会 `ABORT: no shell prompt`。

## kthreads：两个 SMP（-kthreads 配置）

| 镜像 | 结果 |
|---|---|
| `atk-dnr2350am-smp` | `kthreadtest: all ok (0 failure(s))`；`kthreadtest leave` leader 退出后线程存活；threadbench 三口径 ratio 58%；`prodcons: 32768 bytes`，all bytes delivered |
| `atk-dnr2350am-rv32-smp` | 同上全过（ratio 56%，prodcons 22 ms） |

刷机用 `kthread_accept.py --port COM14 --soft-bootsel`（UART 上发 Ctrl-D 进 ROM）。
日志：`build/final-kthread-atk-smp.log`、`build/final-kthread-atk-rv32-smp.log`。

## xfer：CDC + UART0（关键：必须 `lcdconsole off`）

板子跑 `atk-dnr2350am-smp` 默认镜像，xfer 版本与最终树一致（`READY 1024`，批量读 128 B）。

| 组合 | 三档 | 256 KiB | 速率 |
|---|---|---|---|
| CDC COM26（`--dtr`） | **6/6** | **2/2** | PUT 18.4 / GET 8.3 KiB/s |
| UART0 COM14 | **6/6** | **2/2** | PUT 7.1 / GET 8.2 KiB/s |

四份日志均 **0 次** `tos> DONE`，DONE 在提示符前，CRC + round-trip 全对。

### lcdconsole 是 ATK 上 xfer 的隐藏瓶颈

初次在 `lcd console: on` 状态下跑，默认 128 B/2 ms 节奏全部失败：

```
PUT 16384 bytes  chunk 1: NAK 1 r5(len 1079-9=1070, dec 802)
GET 16384 bytes  0.3 KiB/s  get stalled at chunk 0
```

`NAK r5` 是板子 base64 解码长度不符（行被截断），GET 只有 0.3 KiB/s。把节奏降到
64 B/5 ms、32 B/5 ms、64 B/10 ms、32 B/10 ms 四组，PUT 都能过但 **GET 始终
`stalled at chunk 0`**——说明不是宿主发得太快，而是板子发方向被拖住。

执行 `lcdconsole off` 后，同一镜像、同一默认节奏立刻恢复：

```
PUT 16384 bytes  14.6 KiB/s  crc32 5cb01ba7
GET 16384 bytes   8.3 KiB/s  crc32 5cb01ba7 round-trip
2/2 transfer check(s) verified
```

原因是 `lcdconsole` 把 console 输出镜像到板载 ST7789，每个字符都要走 SPI 刷屏；
xfer 的 GET 是板子持续输出的路径，刷屏把 write() 拖到 0.3 KiB/s，宿主 6 s 行超时
就判 stalled。Pico 2 没有面板（`screen/lcdconsole` 在 board exclude 里），所以此前
四组合都没暴露这个问题。

**结论**：ATK 上跑 xfer 必须先 `lcdconsole off`；这是板级外设干扰，不是 xfer 或
USB 驱动的缺陷，最终树 `84f883e` 不需要改。

**后续（2026-12-01）**：该限制已在 `f751ef5`（`console: skip the LCD mirror while
the tty is raw`）修复——raw 模式下不再镜像到面板，ATK 不必手工关屏。复测见
[2026-12-01-atk-retest-f751ef5-lcd-raw.md](2026-12-01-atk-retest-f751ef5-lcd-raw.md)。

## 与 Pico 2 规格的对照

| 项 | Pico 2 | ATK |
|---|---|---|
| T3 四镜像 | 18/18、20/20、19/19、21/21 | 18/18、20/20、19/19、21/21（完全一致） |
| T4 | 3 个 SMP（含 RP2040） | 2 个 SMP（ATK 无 RP2040 镜像） |
| kthreads | 2 个 SMP | 2 个 SMP（第 4 项 optional） |
| xfer | CDC + UART0，6/6 + 256 KiB | CDC + UART0，6/6 + 256 KiB（需 lcdconsole off） |
