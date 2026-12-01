# ATK 复测：`f751ef5` raw 模式跳过 LCD 镜像（2026-12-01）

```text
commit:            f751ef52cd31d0ea9aef10285eb3fb3e15b6a1c6
change:            console: skip the LCD mirror while the tty is raw
                   kernel/console.c 的 con_putc() 在 tty_is_raw() 为真时不调用
                   screen_mirror_putc()；cooked/交互输出仍镜像
baseline:          2026-12-01-atk-full-pico2-spec.md（84f883e，需 lcdconsole off）
target/config:     build all 默认镜像（18/18，config = target defaults），07:21–07:22 构建
board/port/image:  ATK-DNRP2350AM；CDC COM26（2E8A:000A）+ UART0 COM14（CH343 1A86:55D3）
toolchain:         go 1.27.1 windows/amd64；arm-none-eabi-gcc 16.2.0；python 3.13.12
host:              Windows / Git Bash
T3:                PASS — 四镜像 UART0 18/18、20/20、19/19、21/21，无回归
T4:                PASS — 两 SMP 各 10 分钟，48 / 62 cycles，#93 判据 0 次
kthreads:          PASS — M33 SMP / RV32 SMP 均 all ok
xfer:              PASS — **lcdconsole 保持 on** 下 CDC 6/6 + 2/2、UART0 6/6 + 2/2
```

## 核心验证：`lcdconsole on` 不再拖慢 xfer

刷入 `f751ef5` 的 `atk-dnr2350am-smp` 镜像后，`lcdconsole` 状态查询为 `lcd console: on`
（默认值，**全程未关闭**），uptime 2.6 s 确认新镜像。

| 组合 | 三档 | 256 KiB | 速率（PUT / GET） |
|---|---|---|---|
| CDC COM26（`--dtr`） | **6/6** | **2/2** | 17.9 / 8.3 KiB/s |
| UART0 COM14 | **6/6** | **2/2** | 7.0 / 8.1 KiB/s |

明细：

```
CDC   1024 B  PUT 6.2  GET 5.3 KiB/s   crc32 e4b2a41e round-trip
CDC  16384 B  PUT 15.9 GET 8.1 KiB/s   crc32 2de4fbba round-trip
CDC  65536 B  PUT 17.9 GET 8.3 KiB/s   crc32 34e38f33 round-trip
CDC 256 KiB   PUT 18.3 GET 8.3 KiB/s   crc32 3febecd4 round-trip
UART  1024 B  PUT 4.3  GET 2.3 KiB/s   crc32 bc5318fe round-trip
UART 16384 B  PUT 6.8  GET 7.9 KiB/s   crc32 9a87e08e round-trip
UART 65536 B  PUT 7.0  GET 8.1 KiB/s   crc32 5ad39545 round-trip
UART 256 KiB  PUT 7.1  GET 8.2 KiB/s   crc32 6247a716 round-trip
```

四份日志 0 次 `tos> DONE`，DONE 在提示符前。

与 `84f883e` 的对照：

| 状态 | GET 16384 B |
|---|---|
| `84f883e` + `lcdconsole on` | 0.3 KiB/s，`get stalled at chunk 0`；PUT 反复 `NAK r5` |
| `84f883e` + `lcdconsole off` | 8.2 KiB/s，2/2 |
| **`f751ef5` + `lcdconsole on`** | **8.1 KiB/s，2/2** |

结论：raw 模式下跳过镜像生效，ATK 不必再手工 `lcdconsole off`。cooked 输出（shell、
accept、soak）仍正常镜像到面板，行为未变。

## T3：四镜像（UART0 COM14，含启动标记）

| 镜像 | 结果 |
|---|---|
| `atk-dnr2350am` | **ACCEPT OK 18/18** |
| `atk-dnr2350am-smp` | **ACCEPT OK 20/20** |
| `atk-dnr2350am-rv32` | **ACCEPT OK 19/19** |
| `atk-dnr2350am-rv32-smp` | **ACCEPT OK 21/21** |

与 `84f883e` 完全一致，0 FAIL，`console.c` 改动未影响启动标记、`prot`、`deep 3`、csc/rvm/rcc。
日志：`build/f751ef5-t3-atk-*.log`。

## T4：两个 SMP 各 10 分钟（`lcdconsole on`）

| 镜像 | 结果 | #93 判据 |
|---|---|---|
| `atk-dnr2350am-smp` | **PASS**，10 min / 48 cycles / 10 commands，`piperace: ok` 48 | 0 次 |
| `atk-dnr2350am-rv32-smp` | **PASS**，10 min / 62 cycles / 10 commands，`piperace: ok` 62 | 0 次 |

`killintos> g`、`piperace: otos> k`、行内 `tos> ` 均 **0 次**；uptime 615.3 / 613.5 s 与
soak 时长吻合，确认是 07:21 的 `f751ef5` 镜像。cycles 与 `84f883e` 的 48 / 62 相同，
说明 raw 镜像开关没有影响吞吐。

RV32 SMP 的 CDC 仍需 DTR 断言（`build/soak_cdc_dtr.py`，不入库）。

## kthreads：两 SMP（-kthreads 配置）

| 镜像 | 结果 |
|---|---|
| `atk-dnr2350am-smp` | `kthreadtest: all ok (0 failure(s))`；threadbench ratio 58%；`prodcons: all bytes delivered` |
| `atk-dnr2350am-rv32-smp` | 同上（ratio 56%） |

日志：`build/f751ef5-kthread-atk-smp.log`、`build/f751ef5-kthread-atk-rv32-smp.log`。

## 与上一张卡的关系

`2026-12-01-atk-full-pico2-spec.md` 记录的"ATK 上跑 xfer 必须先 `lcdconsole off`"
在 `f751ef5` 之后**不再成立**：该结论描述的是 `84f883e` 的行为，保留作回归基线；
当前树不需要任何手工关屏步骤。
