# 四字展开 vs 单字循环：ATK-DNRP2350AM 基准对比（2026-12-02）

> **已被 [`PERF-UNROLL-LONG-2026-12-02.md`](PERF-UNROLL-LONG-2026-12-02.md) 修正。**
> 这份每项只有 2 MiB（5–13 ms），1 ms 量化占 8–20%：绝对吞吐偏高 10–18%，
> `memset` 的 1.80× 实际是 1.58×，`memmove` 的 1.30× 是 1.24×，`pipe` 的 1.67× 是 1.26×。
> RV32 的「两版差异」不存在——两张图整包 MD5 相同，差异是噪声。
> 结论方向（`memcpy` ≈1.3×、RV32 未受影响）不变；数字以长负载那份为准。

```text
board:        ATK-DNRP2350AM（RP2350A，M33 @150 MHz / Hazard3 RV32 @150 MHz）
ports:        CDC COM26（2E8A:000A）+ UART0 COM14（CH343 1A86:55D3）
compared:     展开版 3e37e08（#if !defined(TOS_ARM_M0P) && !defined(__i386__)）
              gate 版 3e37e08^（#if !defined(__arm__) && !defined(__i386__)）
method:       build/bench_atk.py --runs 5（board med = 5 次中位数）
              mem: 直连 mbench ×5 逐次取值（脚本只保留最后样本，故单跑）
              pipe/ring: bench_atk.py --only pipe,ring --runs 5
toolchain:    go 1.27.1 windows/amd64；clang 23.1.4（thumbv8m.main / rv32imac）
host:         Windows / Git Bash
```

## 1. 结论

**M33 上展开确实更快，RV32 上两版是同一份代码。**

| 架构 | 展开有效？ | 依据 |
|---|---|---|
| M33 | **是**，memcpy 1.30×、memset 1.80×、memmove 1.30× | 6 处 gate 之前把整个 `__arm__` 排除了 |
| RV32 | **不适用**：gate 从未排除 RV32，两版 memcpy 反汇编逐字节相同 | `riscv32-unknown-elf-objdump` 对比，唯一差异是 ELF 文件名 |

RV32 测到的 ±1 ms 差异是**同一份代码的测量噪声**（mbench 分辨率 1 ms），不是回归。

## 2. M33：逐次原始值（5 次）

单位 ms，2048 KiB（memset 2048、memmove 2044）。

| 函数 | 展开版 | gate 版 | 中位提升 |
|---|---|---|---|
| `memcpy` | 10 10 10 10 11（中位 **10**） | 13 13 13 14 13（中位 **13**） | **1.30×** |
| `memset` | 5 5 5 5 6（中位 **5**） | 9 9 9 10 9（中位 **9**） | **1.80×** |
| `memmove` | 10 10 10 10 10（中位 **10**） | 13 13 13 13 12（中位 **13**） | **1.30×** |

吞吐（中位换算，KiB/s）：

| 函数 | 展开版 | gate 版 | 提升 |
|---|---|---|---|
| `memcpy` | 204 800 | 157 538 | +30% |
| `memset` | 409 600 | 227 555 | +80% |
| `memmove` | 204 400 | 157 230 | +30% |

## 3. M33：pipe / ring（bench_atk.py，5 次中位）

| 负载 | 展开版 | gate 版 | 变化 |
|---|---|---|---|
| `pipe`（`piperace 1 256`，256 KiB） | 125 ms | 125 ms | 持平 |
| `ring`（`mbench pipe`，1 MiB 经 2 KiB 环） | **45 ms** | 75 ms | **1.67×** |

`pipe` 持平合理：它测的是调度器让出/唤醒，拷贝只占一部分；`ring` 是纯环搬运，直接反映
拷贝速度，所以吃到了 1.67×。

## 4. RV32：两版等价（对照，证明 gate 没碰它）

| 函数 | 展开版（中位） | gate 版（中位） | 说明 |
|---|---|---|---|
| `memcpy` | 12 ms | 12 ms（单次样本 11） | 同代码，噪声 |
| `memset` | 7 ms | 7 ms（单次样本 6） | 同代码，噪声 |
| `memmove` | 13 ms | 12 ms | 同代码，噪声 |
| `pipe` | 122 ms | 117 ms | 噪声 |
| `ring` | 25 ms | 25 ms | 一致 |

反汇编核对（`--disassemble=memcpy`，两版 ELF 输出 diff 后只剩文件名行）：
两版在 RV32 上是同一段机器码，因为原 gate `!defined(__arm__)` 对 RV32 恒为真。

> 这与 `PERF-REPORT-2026-12-01.md` §1 的说法一致：clang 在 Thumb-2 上会展开字循环、
> 在 rv32 上不会，所以四字块是**为 M33 补的**，RV32 本来就没有收益可拿。

## 5. 复现方式

```sh
# 展开版
go run ./cmd/tos build -target atk-dnr2350am-smp
# gate 版：把 kernel/string.c、user/lib.c 的 6 处
#   #if !defined(TOS_ARM_M0P) && !defined(__i386__)
# 换回
#   #if !defined(__arm__) && !defined(__i386__)
# 再构建

python scripts/rp2350/flash.py --uf2 build/tinyos-atk-dnr2350am-smp.uf2 \
    --boot-uart COM14 --uart-port COM14 -p COM26

python build/bench_atk.py -p COM26 --runs 5 --no-setup --only mem,pipe,ring
# mem 的逐次原始值：run_bench.py 走 dtr=False，ATK 原生 CDC 不出数，
# 用 bench_atk.py 循环或手工 mbench
```

## 6. 记一笔：run_bench.py 在 ATK 上抓不到输出

`build/run_bench.py` 用 `s.dtr = False` 打开串口，而 ATK 的 CDC 控制台只在 DTR
置位时才输出（`bench_atk.py` 头部注释已写明这一点）。用它跑 mbench 会得到 0 字节
日志。测 ATK 一律用 `bench_atk.py`。
