# 秒级基准：M33 vs RV32，展开 vs 单字

2026-12-02。上一份 [`PERF-UNROLL-2026-12-02.md`](PERF-UNROLL-2026-12-02.md) 每项只有
2 MiB（5–13 ms），1 ms 的量化误差就占 8–20%，足以凭空造出差异。这份把每项放大到
**256 MiB（约 1.4 s）**、pipe 放大到 **16 MiB（约 1.2 s）**，重测同一组 A/B。

## 1. 方法

| 项 | 设置 |
|---|---|
| 板子 | ATK-DNRP2350AM，两块架构跑同一块板 |
| 负载 | `mbench mem 256`（memcpy / memset / memmove，各 256 MiB，4 KiB 块）<br>`mbench pipe 16`（16 MiB 经 2 KiB 环） |
| 次数 | 每项 5 次（pipe 3 次），取**中位数** |
| 计时 | `uptime()`（毫秒硬件计数）；放大后另打一行 `hardware clock`（`clock_ms()`）交叉核对，两者逐毫秒一致 |
| A/B 唯一变量 | 6 处 `#if` 的展开门（`!defined(__arm__)` ↔ `!defined(TOS_ARM_M0P)`），其余源码、配置、编译器相同 |

`mbench` 新增可选的「每项 MiB 数」参数，默认不传时输出与原来**逐字节相同**，旧的
`bench_atk.py` 与旧报表仍可比。放大后才打印 `hardware clock` 行。

`bench_atk.py` 不能用在这里：它底层的解析器对整段输出取 `max("N ms")`，放大后会把
三个 phase 混成一个数。逐行数据用 `scripts/rp2350/longbench.py` 采。

## 2. M33（双核 SMP，默认镜像）

每项 256 MiB / 16 MiB，5 次中位数：

| 项目 | 单字循环 | 四字展开 | 提升 | 展开吞吐 |
|---|---|---|---|---|
| `memcpy` | 1846 ms（142 006 KiB/s） | **1411 ms**（185 785 KiB/s） | **1.31×** | 181 MiB/s |
| `memset` | 1199 ms（218 635 KiB/s） | **758 ms**（345 836 KiB/s） | **1.58×** | 338 MiB/s |
| `memmove` | 1763 ms（148 401 KiB/s） | **1427 ms**（183 344 KiB/s） | **1.24×** | 179 MiB/s |
| `pipe` 16 MiB | 1487 ms（11 018 KiB/s） | **1179 ms**（13 896 KiB/s） | **1.26×** | 13.6 MiB/s |

离散度：单字版 memcpy 1845–1848（0.16%）、memset 1199–1201、memmove 1762–1763；
展开版 memcpy 1409–1412（0.2%）、memset 756–759、memmove 1427–1428。重刷镜像后复测
仍是 1410–1411 / 757–758 / 1426，逐毫秒落在同一区间。

## 3. RV32（双核 SMP）：两版是同一份二进制

RV32 的「单字版」并不存在。6 处 `#if` 原本就是 `!defined(__arm__)`，RV32 一直在用四字块，
`3e37e08` 没有改过 RV32 的任何代码。这次拿到了比反汇编 diff 更硬的证据——两张图**整包
MD5 相同**：

```
$ md5sum build/lb-rv32-unroll.uf2 build/lb-rv32-gate.uf2
45eb25a06b2e0ccde0f3984e0c4e8151  build/lb-rv32-unroll.uf2
45eb25a06b2e0ccde0f3984e0c4e8151  build/lb-rv32-gate.uf2
```

所以 RV32 那两遍测量实际是**同一镜像重刷两遍**，差异即噪声地板：

| 项目 | 第 1 遍（中位） | 第 2 遍（中位） | 差 |
|---|---|---|---|
| `memcpy` 256 MiB | 1470 ms（178 329 KiB/s） | 1470 ms | 0 |
| `memset` 256 MiB | 864 ms（303 407 KiB/s） | 864 ms | 0 |
| `memmove` 256 MiB | 1592 ms（164 341 KiB/s） | 1592 ms | 0 |
| `pipe` 16 MiB | 404 ms（40 554 KiB/s） | 404 ms | 0 |

**RV32 噪声地板 = 0 ms（<0.07%）**，连首跑异常值都一模一样（1525/905/1652/424）。
这正是「秒级才有意义」的反证：2 MiB 时代 RV32 测到 12 vs 11、7 vs 6 的「差异」，
在 0 噪声的地板上纯属量化误差。

## 4. 跨架构对比

同一负载、同一块板：

| 项目 | M33 展开 | RV32（唯一版） | 谁快 |
|---|---|---|---|
| `memcpy` | 181 MiB/s（1411 ms） | 174 MiB/s（1470 ms） | M33 **+4%** |
| `memset` | 338 MiB/s（758 ms） | 296 MiB/s（864 ms） | M33 **+14%** |
| `memmove` | 179 MiB/s（1427 ms） | 161 MiB/s（1592 ms） | M33 **+11%** |
| `pipe` 16 MiB | 13.6 MiB/s（1179 ms） | 39.6 MiB/s（404 ms） | RV32 **2.9×** |

拷贝三项 M33 略快（它是 4 字块 + 32 位总线的定长循环，RV32 版在 clang 下展开成
`li a4,16` 的 4 字循环，但 rv32 的 load/store 单发吞吐低一档）。`pipe` 反过来，因为
它测的不是拷贝而是**调度器让出/唤醒**：16 MiB 要穿过 8192 次 2 KiB 环，RV32 的
SVC/切换路径比 M33 快近 3 倍。这条差异在 1 MiB 时看不见（两边都被固定开销盖住）。

## 5. 小负载到底错在哪

同一次 A/B，2 MiB 与 256 MiB 的结论对照：

| 项目 | 2 MiB 结论（旧） | 256 MiB 结论（新） | 偏差 |
|---|---|---|---|
| M33 `memcpy` | 1.30× | **1.31×** | 一致 |
| M33 `memset` | 1.80× | **1.58×** | 旧值高估 14% |
| M33 `memmove` | 1.30× | **1.24×** | 旧值高估 5% |
| M33 `pipe` | 1.67× | **1.26×** | 旧值高估 33% |
| RV32 差异 | 12 vs 11 ms「有差」 | **0（同一二进制）** | 纯量化误差 |

绝对吞吐同样被高估，因为小负载把启动/首次触碰的成本摊掉了：

| 项目（M33 展开） | 2 MiB 报表 | 256 MiB 实测 | 高估 |
|---|---|---|---|
| `memcpy` | 205 000 KiB/s | 185 785 KiB/s | 10% |
| `memset` | 409 600 KiB/s | 345 836 KiB/s | 18% |
| `memmove` | 204 400 KiB/s | 183 344 KiB/s | 11% |

`pipe` 是反例，方向相反：1 MiB 落在「便宜区间」，16 MiB 才是稳态。

| M33 `pipe` 规模 | 耗时 | 每 MiB | 吞吐 |
|---|---|---|---|
| 1 MiB | 46 ms | 46 ms | 22.2 MiB/s |
| 4 MiB | 273 ms | 68 ms | 15.0 MiB/s |
| 16 MiB | 1180 ms | 74 ms | 13.9 MiB/s |

RV32 同一条曲线是**严格线性**的（25 / 100 / 404 ms，恒 40.5 MiB/s），所以 M33 的
前 1 MiB「便宜」是 M33 特有的：与 ring 只有 2 KiB、前若干次写读没触发阻塞有关，
属于本报告的未解项，不影响 A/B（两版都在 16 MiB 稳态点上比）。

## 6. 结论

1. **`memcpy` 的 1.31× 是真的**，小负载和大负载给出同一个数。
2. **`memset` 的收益从「1.8×」修正为 1.58×**，`memmove` 从 1.30× 修正为 1.24×，
   `pipe` 从 1.67× 修正为 1.26×——旧值全部偏高，量级来自 1–2 ms 的量化。
3. **RV32 不存在「展开 vs 单字」的对比**，两版整包 MD5 相同；此前测到的差异是噪声。
4. **RV32 的 `pipe` 比 M33 快 2.9×**，这是本次放大后才显出来的一条真实架构差异。
5. 拷贝路径的绝对值：M33 展开 181 / 338 / 179 MiB/s，RV32 174 / 296 / 161 MiB/s。

## 7. 复现

```bash
# 展开版
go run ./cmd/tos build -target atk-dnr2350am-smp
python scripts/rp2350/flash.py --uf2 build/tinyos-atk-dnr2350am-smp.uf2 \
    --boot-uart COM14 --uart-port COM14 -p COM26
python scripts/rp2350/longbench.py -p COM26 -n 5 -t 300 "mbench mem 256"
python scripts/rp2350/longbench.py -p COM26 -n 3 -t 300 "mbench pipe 16"

# 单字版（仅 M33 有意义）
git show 3e37e08^:kernel/string.c > kernel/string.c
git show 3e37e08^:user/lib.c   > user/lib.c
go run ./cmd/tos build -target atk-dnr2350am-smp
git checkout -- kernel/string.c user/lib.c
```

原始日志：`build/lb-m33-unroll-{mem,pipe}.log`、`build/lb-m33-gate-{mem,pipe}.log`、
`build/lb-rv32-unroll-{mem,pipe}.log`、`build/lb-rv32-gate-{mem,pipe}.log`。
