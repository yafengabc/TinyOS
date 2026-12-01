# ATK-DNRP2350AM 性能汇总报表（2026-12-01）

```text
board:        ATK-DNRP2350AM（RP2350A，M33 @150 MHz / Hazard3 RV32 @150 MHz）
ports:        CDC COM26（2E8A:000A）+ UART0 COM14（CH343 1A86:55D3）
tree range:   84f883e → 0c32ffe（固件实现 + 纯文档提交）
config:       build all 默认镜像（config = target defaults，18/18）
toolchain:    go 1.27.1 windows/amd64；clang 23.1.4（thumbv8m.main / rv32imac）；
              arm-none-eabi-gcc 16.2.0；python 3.13.12
host:         Windows / Git Bash
method:       bench.py 的 workloads（pipe / ring / mem / fs / exec），每个 5 次取中位；
              板端计时由程序自己打印，host 列只作对照
```

本报表汇总 2026-11-30 至 2026-12-01 在 ATK 板上的全部性能与回归数据。功能验收的
逐轮明细在 `docs/acceptance/`；这里只做数据汇总与跨轮对比。

> 与 `docs/BENCH.md` 的区别：那份测的是脚本引擎（pvm/rvm/rcc/goc32）的毫秒数，
> 本报表测的是内核与 libc 层（memcpy/pipe/fs/调度）的吞吐。

> **2026-12-01 更正：RV32 列的 `uptime` 当时不可用。** `board/rp2350rv-generic`
> 是唯一一个用调度 tick 算 `uptime()` 的端口，而它的 tick 在 ISR 里重排、只在
> cpu 0 累加。ATK RV32 SMP 上用 `mbench clock` 实测：空闲 1000 tick = 1020 ms，
> 满载 2 MiB 拷贝 tick 报 25 ms、硬件计数器报 **43 ms**（丢时 42%）。所以本报表
> 里 RV32 的 mbench/piperace/fsbench 数字**偏快**，RV32 并不比 M33 快：
> memcpy 真实 43 ms，比 M33 的 13 ms 慢（和生成的代码一致——RV32 是单字循环，
> M33 是 4 字展开）。`e6d2782` 已把 RV32 的 `uptime` 改成硬件计数器、tick 改累积
> deadline；RV32 列需要在复测后重写，RV32 的内核 `-O2` 对照同理。证据与复测命令
> 见 issue #95 与 `docs/acceptance/2026-12-01-rv32-uptime-mtime-qemu-c3-e6d2782.md`。

---

## 1. 摘要

| 结论 | 数字 |
|---|---|
| CDC `xfer get` 提升 | **8.3 → 34.7 KiB/s（≈4.2×）**，其中固件贡献到 ~27，脚本修正再到 ~35 |
| `lcdconsole on` 阻塞输出 | 修复前 GET 0.3 KiB/s 并 stalled；修复后开屏无影响 |
| 内核 `-O2`（M33） | pipe **−54%**、piperace **−28%**、fs **−15%**，代价 text +39% |
| 内核 `-O2`（RV32） | pipe(piperace) −17%，但 **memcpy/memmove +60%、fs +23%**，不可用 |
| T4 调度吞吐 | 48 → **58 cycles**（脏行刷新后稳定），#93 判据全程 0 次交错 |
| 功能回归 | T3 四镜像 18/20/19/21 **六轮不变**；kthreads 全 `all ok` |

一句话：**这轮优化的实质收益在输出路径（console sink）和 pipe/fs，不在 CPU 和拷贝；
M33 与 RV32 对内核 `-O2` 的反应相反，不能一刀切。**

---

## 2. 树演进与对应指标

| 树 | 关键改动 | CDC GET 64 KiB | T4 M33 | T4 RV32 |
|---|---|---|---|---|
| `84f883e` | 基线：xfer 128 B/2 ms 限流 + 短写重试 | 8.3（且开屏 stalled） | 48 | 62 |
| `f751ef5` | `console: skip the LCD mirror while the tty is raw` | 8.3（解除 stalled） | 48 | 62 |
| `53e4f2b` | `kernel: defer LCD text painting to dirty rows` | 8.3 | **58** | — |
| `5d93643` | `console: let the console that is typing own the output path` | **26.6–27.2** | 58 | 67 |
| `f413b84` | `562f490` 抽出 `kernel/console_sink.c/h` 公共实现 | 26.4–26.9 | 58 | 67 |
| `1f5de2c` | `a02cc93` transtest 改块读；`7ac7d0e` thread.c 改名 | **34.7 / 35.5** | 58 | 67 |
| `0c32ffe` | 性能批次（libc 字宽拷贝、pipe 整段拷贝、bench 工具） | 35.2 | 58 | — |

T4 列的 `48 → 58` 是脏行刷新的直接结果：写者不再等 SPI 刷屏，同一 10 分钟里
`piperace` 循环次数上升。之后五轮稳定在 58 / 67，没有回退。

---

## 3. `xfer` 吞吐演进（CDC / UART0）

| 树 | CDC GET（64 KiB） | CDC PUT | UART0 GET | UART0 PUT | 备注 |
|---|---|---|---|---|---|
| `84f883e` | 8.3 | 18 | 8.1 | 7.1 | `lcdconsole on` 时 GET stalled，需先关屏 |
| `f751ef5` | 8.3 | 18 | 8.2 | 7.0 | raw 模式跳过镜像，stalled 消失，速率仍受镜像路径限 |
| `53e4f2b` | 8.3 | 18.3 | 8.2 | 7.0 | 脏行刷新，cooked 变快，xfer 未变 |
| `5d93643` | 26.6 / 27.2 | 18.6 | 8.2 | 7.0 | console sink 按输入选路：输出不再等 SPI |
| `f413b84` | 26.4 / 26.9 | 18.5 | 8.2 | 7.0 | 抽公共模块，无回归 |
| `1f5de2c` | **34.7 / 35.5** | 17.9 | 8.0 | 6.8 | **同时改了测量脚本**（见下） |

**必须区分两个来源的提升**：

1. **固件侧 8.3 → ~27**（`5d93643`）：`xfer` 走 raw tty 时输出由最近有输入的 console
   独占，CDC 不再被动跟着 UART rate 走。
2. **测量侧 27 → 35**（`1f5de2c`）：旧 `transtest.read_line()` 是 `s.read(1)`，一条
   1377 字节的 xfer 行要 1377 次驱动往返，26–27 KiB/s 其实是**宿主读循环的上限**。
   换成 4096 B 块读后，同一镜像同一板子量到 34.7 / 35.5。

**PUT 一直是 17–18 KiB/s**，这是宿主 `tosput`/`transtest` 默认 128 B / 2 ms 节奏
决定的，不是板子能力；UART0 的 8.0–8.2 是 CH343 线速上限（115200 × 8N1 ≈ 11.5 KB/s
理论值，实际受协议开销）。四组合（CDC×2 + UART0×2）每轮都是 6/6 + 256 KiB 2/2。

---

## 4. 内核基准绝对值（`0c32ffe`，内核 `-Os`）

板端计时，5 次中位，单位 ms / KiB/s：

| workload | M33 SMP | RV32 SMP | RV32/M33 |
|---|---|---|---|
| `piperace 1 256` | 165 ms / 1551 | **103 ms / 2485** | 1.60× |
| `mbench pipe`（1024 KiB） | 89 ms / 11505 | **19 ms / 53894** | **4.68×** |
| `mbench` memcpy（2048 KiB） | 13 ms / 157538 | **5 ms / 409600** | 2.60× |
| `mbench` memset（2048 KiB） | 9 ms / 227555 | **4 ms / 512000** | 2.25× |
| `mbench` memmove（2044 KiB） | 12 ms / 170333 | **5 ms / 408800** | 2.40× |
| `fsbench` 512 KiB | 97 ms / 5278 | **56 ms / 9142** | 1.73× |

两个镜像都打印 `mbench: selfcheck ok (4 offsets × 4 offsets × 0..96 bytes)`，
字宽拷贝在非对齐组合上没有破坏语义。

**RV32 在每一项上都快于 M33，pipe 快 4.7×**。这是两套 ISA + 编译器既有差异，
不是本批次引入；但 M33 的 memcpy 只有 RV32 的 38%，说明 M33 侧还有余量。

### 4.1 这轮优化本身改变了什么

| 指标 | 旧树 `1f5de2c` | 新树 `0c32ffe` | 变化 |
|---|---|---|---|
| CoreMark（M33） | 466 iter/s | 469 | +0.6%（噪声内） |
| smpbench（M33） | 1.96x | 1.96x | 不变 |
| T4 10 分钟（M33） | 58 cycles | 58 cycles | 不变 |
| xfer CDC GET 64 KiB | 34.7 | 35.2 | 不变 |

优化打在显式调用 libc 的路径上，CoreMark/smpbench 的热循环不调 memcpy，
USB 传输也不吃 memcpy，所以综合指标看不到变化；收益只体现在新基准的绝对值里。

---

## 5. 内核 `-Os` vs `-O2`（同源码，只改 `targets/*.conf` 的 `opt`）

方法：`sed -i 's/^opt = -Os$/opt = -O2/' targets/<target>.conf` → 单目标构建 → 刷机 →
同一套 `bench_atk.py --runs 5`。`user_opt` 两版都是 `-O2`（`mbench.c` 的编译命令
本来就带 `-O2 -O2`），所以**用户态代码完全相同**，差异只来自内核。

### 5.1 M33 SMP（`atk-dnr2350am-smp`）

| 指标 | 内核 `-Os` | 内核 `-O2` | 变化 |
|---|---|---|---|
| CoreMark | 469 iter/s | 491 | +4.7% |
| smpbench single | 153 ms | **146 ms** | −4.6% |
| smpbench speedup | 1.96x | 1.98x | — |
| `piperace 1 256` | 165 ms / 1551 | **119 ms / 2151** | **−27.9%** |
| `mbench pipe` 1 MiB | 89 ms / 11505 | **41 ms / 24380** | **−53.9%** |
| memcpy 2 MiB | 13 ms / 157538 | 14 ms / 146285 | 噪声内 |
| memset 2 MiB | 9 ms / 227555 | 10 ms / 204800 | 噪声内 |
| memmove 2044 KiB | 12 ms / 170333 | 12 ms / 170333 | 不变 |
| `fsbench` 512 KiB | 97 ms / 5278 | **82 ms / 6243** | **−15.5%** |
| 内核 text | 105694 B | 146740 B | **+41046 B（+38.8%）** |

### 5.2 RV32 SMP（`atk-dnr2350am-rv32-smp`）

| 指标 | 内核 `-Os` | 内核 `-O2` | 变化 |
|---|---|---|---|
| CoreMark | 461 iter/s | 461 | **0** |
| smpbench single | 208 ms | 215 ms | +3.4% |
| smpbench speedup | 1.92x | 1.92x | — |
| `piperace 1 256` | 103 ms / 2485 | **85 ms / 3011** | **−17.5%** |
| `mbench pipe` 1 MiB | 19 ms / 53894 | 27 ms / 37925 | **+42.1%（变慢）** |
| memcpy 2 MiB | 5 ms / 409600 | 8 ms / 256000 | **+60%（变慢）** |
| memset 2 MiB | 4 ms / 512000 | 5 ms / 409600 | +25%（变慢） |
| memmove 2044 KiB | 5 ms / 408800 | 8 ms / 255500 | **+60%（变慢）** |
| `fsbench` 512 KiB | 54–56 ms / 9142–9481 | 69 ms / 7420 | **+23%（变慢）** |
| 内核 text | 107080 B | 127610 B | **+20530 B（+19.2%）** |

RV32 的 `-O2` 结果**复测两次完全一致**（mem 8 ms、mbench pipe 27 ms、fs 69 ms），
`-Os` 也复测稳定（mem 5 ms、fs 54 ms），所以这不是单次偶发。

### 5.3 怎么解读

1. **两个架构的反应方向相反**。M33：pipe 翻倍、piperace −28%、fs −15%，全是收益。
   RV32：只有 `piperace` 变快（−17%），`mbench pipe` 反而慢 42%，memcpy/memmove 慢 60%。
2. **CoreMark 在两架构上都几乎不受影响**（M33 +4.7%，RV32 0%）。CoreMark 是纯用户态
   计算，两次 M33 抽样差异没在 RV32 上复现，所以 M33 的 +4.7% 更可能落在噪声区间，
   不宜当成内核 O2 的收益。
3. **RV32 的退化只能来自系统层**：用户态 `mbench.c` 两版都是 `-O2`、指令应完全相同，
   变的只有内核体积（107 → 127 KB）和随之而来的 flash 布局 / ramdisk 位置 / XIP cache
   行为。RP2350 的代码与数据都经 XIP cache 取，内核长 19% 会把用户程序和 ramdisk
   在 flash 里整体后移。这一点尚未逐条定位，属于待验证假设。
4. **代价**：M33 text +39%、RV32 text +19%。ATK 的 flash 够放，但和 `-Oz`/小镜像目标
   方向相反。

### 5.4 建议

- **默认保持 `-Os`**（仓库现状，实验后已恢复，工作区干净）。
- 若要吃 M33 的 pipe/fs 收益，**按架构分别开**：`atk-dnr2350am-smp` 可以试 `-O2`，
  `atk-dnr2350am-rv32-smp` 不建议。
- 要确认 RV32 退化的机理，下一步应该 `objdump -d` 比对两版用户态 memcpy 的指令
  是否真的一致，再用“内核填 padding 但保持 `-Os`”做 A/B，把体积因素单独隔离出来；
  在那之前不要归因给代码生成。

---

## 6. 功能回归（同一批树的稳定性）

| 树 | T3 四镜像 | kthreads（ratio） | T4 M33 / RV32 |
|---|---|---|---|
| `84f883e` | 18/18 · 20/20 · 19/19 · 21/21 | all ok（58% / 56%） | 48 / 62 |
| `f751ef5` | 18/18 · 20/20 · 19/19 · 21/21 | all ok（58% / 56%） | 48 / 62 |
| `53e4f2b` | 18/18 · 20/20 · 19/19 · 21/21 | — | 58 / — |
| `5d93643` | 18/18 · 20/20 · 19/19 · 21/21 | all ok（85% / 83%） | 58 / 67 |
| `f413b84` | 18/18 · 20/20 · 19/19 · 21/21 | all ok（115% / 80%） | 58 / 67 |
| `1f5de2c` | 18/18 · 20/20 · 19/19 · 21/21 | all ok（116% / 83%） | 58 / 67 |

- T3 的检查项数六轮完全一致，说明 console/sink 相关改动没有改动可观察行为。
- T4 的 `killintos> g`、`piperace: otos> k`、行内插入 `tos> ` 每轮都是 **0 次**。
- kthreads 的 `threadbench ratio` 波动大（56%–116%），它是线程切换效率的相对指标，
  不适合做跨轮比较，只作“程序跑通”的证据。

---

## 7. 期间踩到的坑（影响数据可信度，需记住）

| 坑 | 现象 | 处理 |
|---|---|---|
| **测量脚本上限** | 26–27 KiB/s 被当成板子能力，实际是 `read(1)` 的宿主往返 | `a02cc93` 改 4096 B 块读，同一镜像量到 35 |
| **`lcdconsole on` 拖死 GET** | GET 0.3 KiB/s、`get stalled at chunk 0`，降速也救不了 | 先后用 raw 跳过镜像、脏行刷新、sink 选路三次修复 |
| **`-config *-kthreads.conf` 构建污染** | 继承了 base board 的 exclude，缺 `prot/stk/deep`，5 个 `D prot` 报 FAIL | 统一用 `go run ./cmd/tos build all`（target defaults） |
| **刷机后 CDC 不枚举** | 板子停在 BOOTSEL 盘符，`shell not ready` | 重新拷一次 UF2；CH343 的 DTR/RTS 不接 BOOTSEL，用 UART 发 Ctrl-D |
| **RV32 CDC 要 DTR** | 不拉 DTR 时 shell 无提示符 | `build/soak_cdc_dtr.py` 包装（不入库） |

---

## 8. 数据来源

| 数据 | 卡片 | 原始日志（`build/`，不入库） |
|---|---|---|
| 树上板全量 | `acceptance/2026-12-01-atk-full-pico2-spec.md` | `final-*-atk-*` |
| raw 跳过镜像 | `acceptance/2026-12-01-atk-retest-f751ef5-lcd-raw.md` | `f751ef5-*` |
| 脏行刷新 | `acceptance/2026-12-01-atk-console-sink-5d93643.md` | `53e4f2b-*`、`5d93643-*` |
| 公共 sink 抽取 | `acceptance/2026-12-01-atk-console-sink-shared-f413b84.md` | `f413b84-*` |
| 块读修正 | `acceptance/2026-12-01-atk-block-read-1f5de2c.md` | `1f5de2c-*` |
| 性能批次基准 | `acceptance/2026-12-01-atk-bench-perf-batch-0c32ffe.md` | `bench-atk-0c32ffe.log`、`bench-atk-rv32-0c32ffe.log` |
| 内核 O2（M33） | `acceptance/2026-12-01-atk-kernel-o2-vs-os.md` | `bench-atk-kernelO2.log` |
| 内核 O2（RV32） | 本报表 §5.2 | `bench-atk-rv32-kernelO2.log`、`bench-atk-rv32-O2-rerun.log`、`bench-atk-rv32-Os-rerun.log` |

## 9. 复现

```sh
# 默认镜像（内核 -Os）
go run ./cmd/tos build all

# 基准（ATK 版包装：DTR 断言 + 换行唤醒，workloads 与 bench.py 相同）
python build/bench_atk.py -p COM26 --runs 5

# 内核 -O2 对照（单目标即可）
sed -i 's/^opt = -Os$/opt = -O2/' targets/atk-dnr2350am-rv32-smp.conf
go run ./cmd/tos build -target atk-dnr2350am-rv32-smp
python build/flash_pico2_uf2.py build/tinyos-atk-dnr2350am-rv32-smp.uf2 COM26
python build/bench_atk.py -p COM26 --runs 5 --label rv32-O2

# 恢复
git checkout targets/atk-dnr2350am-rv32-smp.conf && go run ./cmd/tos build all
```

`bench_atk.py`、`flash_pico2_uf2.py`、`flash_rp2040_cdc.py`、`run_accept33_uart0.py`、
`soak_cdc_dtr.py` 都是本地辅助脚本，**不入库**。
