# 秒级基准：M33 vs RV32，展开 vs 单字

2026-12-02，HEAD `41e0243`。上一份 [`PERF-UNROLL-2026-12-02.md`](PERF-UNROLL-2026-12-02.md)
每项只有 2 MiB（5–13 ms），1 ms 的量化误差就占 8–20%，足以凭空造出差异。
这份把每项放大到 **256 MiB（约 1.4 s）**、pipe 放大到 **16 MiB（约 1.1–1.3 s）**。

## 1. 方法

| 项 | 设置 |
|---|---|
| 板子 | ATK-DNRP2350AM，两块架构同一块板 |
| 负载 | `mbench mem 256`（memcpy / memset / memmove，各 256 MiB，4 KiB 块）<br>`mbench pipe 16`（16 MiB 经 2 KiB 环） |
| 次数 | 每项 5 次（pipe 3 次），取**中位数** |
| 计时 | `uptime()`（毫秒硬件计数）；放大后另打一行 `hardware clock`（`clock_ms()`）交叉核对，两者逐毫秒一致 |
| A/B 唯一变量 | 6 处 `#if` 的展开门（`!defined(__arm__)` ↔ `!defined(TOS_ARM_M0P)`），其余源码、配置、编译器相同 |

`mbench` 新增可选「每项 MiB 数」参数；不传时输出与原来**逐字节相同**，旧的
`bench_atk.py` 与旧报表仍可比。

`bench_atk.py` 不能用在这里：它底层的解析器对整段输出取 `max("N ms")`，放大后会把
三个 phase 混成一个数。逐行数据用 `scripts/rp2350/longbench.py` 采。

## 2. M33（双核 SMP，默认镜像）

每项 256 MiB / 16 MiB，中位数：

| 项目 | 单字循环 | 四字展开 | 提升 | 展开吞吐 |
|---|---|---|---|---|
| `memcpy` | 1850 ms（141 699 KiB/s） | **1389 ms**（188 729 KiB/s） | **1.33×** | 184 MiB/s |
| `memset` | 1202 ms（218 090 KiB/s） | **748 ms**（350 460 KiB/s） | **1.61×** | 342 MiB/s |
| `memmove` | 1767 ms（148 065 KiB/s） | **1400 ms**（186 880 KiB/s） | **1.26×** | 182 MiB/s |
| `pipe` 16 MiB | 1338 ms（12 245 KiB/s） | **1061 ms**（15 442 KiB/s） | **1.26×** | 15.1 MiB/s |

离散度：单字版 memcpy 1850–1851（0.05%）、memset 1201–1202、memmove 1766–1768；
展开版 memcpy 1388–1390（0.14%）、memset 747–749、memmove 1398–1400。重刷镜像后复测
落在同一区间。

## 3. RV32（双核 SMP）：两版是同一份二进制

RV32 的「单字版」并不存在。6 处 `#if` 原本就是 `!defined(__arm__)`，RV32 一直在用四字块，
`3e37e08` 没有改过 RV32 的任何代码。证据是两张图**整包 MD5 相同**（旧树上构建）：

```
$ md5sum build/lb-rv32-unroll.uf2 build/lb-rv32-gate.uf2
45eb25a06b2e0ccde0f3984e0c4e8151  build/lb-rv32-unroll.uf2
45eb25a06b2e0ccde0f3984e0c4e8151  build/lb-rv32-gate.uf2
```

所以 RV32 那两遍测量实际是**同一镜像重刷两遍**，差异即噪声地板：两遍的
memcpy/memset/memmove/pipe 中位数完全相同（1470 / 864 / 1592 / 404 ms），
连首跑的异常值都一模一样。

RV32 实测（HEAD）：

| 项目 | 耗时 | 吞吐 |
|---|---|---|
| `memcpy` 256 MiB | 1463 ms | 179 181 KiB/s（175 MiB/s） |
| `memset` 256 MiB | 860 ms | 304 818 KiB/s（298 MiB/s） |
| `memmove` 256 MiB | 1587 ms | 164 859 KiB/s（161 MiB/s） |
| `pipe` 16 MiB | 601 ms | 27 261 KiB/s（26.6 MiB/s） |

噪声地板 = 0 ms（<0.07%）。这正是「秒级才有意义」的反证：2 MiB 时代 RV32 测到
12 vs 11、7 vs 6 的「差异」，在 0 噪声的地板上纯属量化误差。

## 4. 跨架构对比（同一板、同一负载）

| 项目 | M33 展开 | RV32（唯一版） | 谁快 |
|---|---|---|---|
| `memcpy` | 184 MiB/s（1389 ms） | 175 MiB/s（1463 ms） | M33 **+5%** |
| `memset` | 342 MiB/s（748 ms） | 298 MiB/s（860 ms） | M33 **+15%** |
| `memmove` | 182 MiB/s（1400 ms） | 161 MiB/s（1587 ms） | M33 **+13%** |
| `pipe` 16 MiB | 15.1 MiB/s（1061 ms） | 26.6 MiB/s（601 ms） | RV32 **1.8×** |

拷贝三项 M33 领先（32 位总线的定长 4 字循环对 rv32 的单发 load/store 吞吐），
`pipe` 反过来，因为它测的是**调度器让出/唤醒**：16 MiB 要穿过 8192 次 2 KiB 环，
瓶颈在 SVC/切换而不是拷贝。

## 5. 小负载到底错在哪

同一次 A/B，2 MiB 与 256 MiB 的结论对照：

| 项目 | 2 MiB 结论（旧） | 256 MiB 结论（新） | 偏差 |
|---|---|---|---|
| M33 `memcpy` | 1.30× | **1.33×** | 一致 |
| M33 `memset` | 1.80× | **1.61×** | 旧值高估 12% |
| M33 `memmove` | 1.30× | **1.26×** | 旧值高估 3% |
| M33 `pipe` | 1.67× | **1.26×** | 旧值高估 33% |
| RV32 差异 | 12 vs 11 ms「有差」 | **0（同一二进制）** | 纯量化误差 |

绝对吞吐同样被高估，因为小负载把启动/首次触碰的成本摊掉了：

| 项目（M33 展开） | 2 MiB 报表 | 256 MiB 实测 | 高估 |
|---|---|---|---|
| `memcpy` | 205 000 KiB/s | 188 729 KiB/s | 9% |
| `memset` | 409 600 KiB/s | 350 460 KiB/s | 17% |
| `memmove` | 204 400 KiB/s | 186 880 KiB/s | 9% |

`pipe` 是反例，方向相反：1 MiB 落在「便宜区间」，16 MiB 才是稳态。

| M33 `pipe` 规模 | 耗时 | 每 MiB | 吞吐 |
|---|---|---|---|
| 1 MiB | 46 ms | 46 ms | 22.2 MiB/s |
| 4 MiB | 273 ms | 68 ms | 15.0 MiB/s |
| 16 MiB | 1180 ms | 74 ms | 13.9 MiB/s |

（该曲线取自 rebase 前的树，比值不变。）RV32 同一条曲线是**严格线性**的
（25 / 100 / 404 ms，恒 40.5 MiB/s），所以 M33 前 1 MiB 的「便宜」是 M33 特有的，
与 2 KiB 环和早期写读不阻塞有关，属本报告的未解项；A/B 不受影响，两版都在 16 MiB 稳态点上比。

## 6. 结果对代码版本不敏感

rebase 到远端新提交后，`4c5bc5d`（移除失效的栈自增长路径）改变了绝对值，
但**不改变 A/B 比值**。同一个 A/B 在两棵树上各做一遍：

| 项目 | rebase 前（`f39e20a`） | rebase 后（`41e0243`） |
|---|---|---|
| M33 `memcpy` 展开 / 单字 | 1411 / 1846 = 1.31× | 1389 / 1850 = 1.33× |
| M33 `memset` 展开 / 单字 | 758 / 1199 = 1.58× | 748 / 1202 = 1.61× |
| M33 `memmove` 展开 / 单字 | 1427 / 1763 = 1.24× | 1400 / 1767 = 1.26× |
| M33 `pipe` 展开 / 单字 | 1179 / 1487 = 1.26× | 1061 / 1338 = 1.26× |

**未解项（新发现）**：同一条内核提交让两块架构的 `pipe` 朝相反方向走——
M33 变快（1179→1061 ms，−10%）、RV32 变慢（404→601 ms，+49%）。两边都可复现到 1 ms，
不是噪声。`pipe` 是调度器量，这个反向移动值得单独查一次 `4c5bc5d`。

## 7. 结论

1. **`memcpy` 的 1.33× 是真的**，小负载和大负载给出同一个数（旧值 1.30×）。
2. **`memset` 从「1.8×」修正为 1.61×**，`memmove` 从 1.30× 修正为 1.26×，
   `pipe` 从 1.67× 修正为 1.26×——旧值全部偏高，量级来自 1–2 ms 的量化。
3. **RV32 不存在「展开 vs 单字」的对比**，两版整包 MD5 相同。
4. 拷贝绝对值：M33 展开 184 / 342 / 182 MiB/s，RV32 175 / 298 / 161 MiB/s；
   M33 领先 5–15%。
5. **`pipe` RV32 比 M33 快 1.8×**（26.6 vs 15.1 MiB/s），这是放大后才显出来的真实差异。
6. 同一 A/B 在 rebase 前后两棵树上比值一致（±2%），结论不依赖具体提交。

## 8. 复现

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

原始日志：`build/lb-head-*`（HEAD）、`build/lb-m33-*` / `build/lb-rv32-*`（rebase 前）。

## 9. 附：`4c5bc5d` 为什么让 RV32 的 pipe 慢 49%

§6 记录的那个反向移动查清了。结论是**代码落点（XIP 取指）效应，不是行为变化**，
那次删死代码本身没有做错。

**先证明它不干活。** 回退 `4c5bc5d` 重建，产出的 uf2 与 rebase 前的镜像**逐字节相同**
（md5 `45eb25a0…`），pipe 回到 404 ms；HEAD 是 601 ms。两边都复现到 1 ms。而被删的
三条路径在这块板上都不可达：

- `plat_window_grow_reserve()` 自 `60cee31` 起对所有板返回 0，窗口算式里 +0 是恒等；
- `process_stack_grow()` 只在"溢出"分支里被调用，栈区板子上它先打印再返回 0；
- rv32 的 SVC 走 `cause == RV_ECAUSE_ECALL_U` 分支，在 `from_user(f)` 那段**之前**就返回了。

**再证明工作量相同。** 在 `pipe_write/pipe_read` 里加计数器（临时改，未提交）：
4 MiB 正好 **2048 次 write + 2048 次 read**，没有一次部分返回；探针还打印了
`ring=0x20000b10 user=0x200261b0 xor=0`，两指针模 4 同余，`memcpy` 走的是字循环，
不是字节回退。所以不是系统调用变多，也不是对齐变了。

**差在哪。** 两版带符号 ELF 对比，热函数的地址：

| 符号 | 回退版 | HEAD |
|---|---|---|
| `pipe_read` / `pipe_write` / `sched_switch` | `0x100040b4` / `0x10004146` / `0x10004672` | **相同** |
| `memcpy` | `0x1000ab48`（mod 16 = 8） | `0x1000a98e`（mod 16 = 14） |
| `memset` | `0x1000aca8` | `0x1000aaee` |
| `syscall_dispatch` | `0x1000ae5e` | `0x1000aca4` |
| `trap_handler` | `0x1000ca48` | `0x1000c848` |

调用方（`pipe_write`）逐字节相同、地址也相同，变的只是取指路径上那几个函数落在
flash 的哪个位置——内核 `.text` 在 `0x1000_0000` 的 XIP 区，靠 XIP cache 取指，
442 字节的位移改变了 cache 组冲突。

**对落点的敏感性实测**（每次只改几个字节，工作量不变）：

| 变体 | pipe 16 MiB | 相对 HEAD |
|---|---|---|
| HEAD | 601 ms | — |
| 拷贝循环前插 8 B `nop` | **562 ms** | −6.5% |
| `memcpy/memset/memmove` 强制 16 字节对齐 | 580 ms | −3.5% |
| `pipe_write` 内加约 100 B 计数/探针 | 131–136 ms / 4 MiB（折算 525–545） | −10~13% |
| `process.c` 加 2 KiB `nop` 填充 | 601 ms | 0 |
| `syscall.c` 加 64 B `nop` 填充 | 601 ms | 0 |

**结论**：同一份工作量，落点不同能差出 6–13%；49% 的量级与"整段 442 字节位移把
`trap_handler`/`syscall_dispatch`/`memcpy` 的取指挤到更差的 cache 组上"一致。内核
`.text` 在 `0x1000_0000` 的 XIP 区，取指经 XIP cache，这是唯一随代码位置变化、而
不随工作量变化的成本。本板没有 cache 计数器（`mcycle` 读出为 0），所以"组冲突"
是按证据推的，不是计出来的。这与
[`2026-12-01-atk-kernel-o2-vs-os.md`](2026-12-01-atk-kernel-o2-vs-os.md) 里"RV32 内核
text 107→127 KB 让 `mbench pipe` 慢 42%、用户态代码未变"是同一个现象，那份当时留了
"机理待 objdump 与 padding A/B 定位"，这里补上了。

**由此得到的规则**：

1. `pipe` / `piperace` / `fsbench` 的绝对值**只能在同一张镜像内比较**，跨内核构建
   出现 40–50% 的摆动属于落点噪声，不能当回归。
2. 拷贝类（`mbench mem`）不受影响——它测的是用户态 `user/lib.c`，代码地址没动。
3. 想让它稳定，得把系统调用+拷贝这条热路径钉住（固定地址跳板或 SRAM 常驻），
   而不是逐字节调对齐；本板的链接脚本只有 `*(.text*)` 一个代码段，
   `.time_critical.tinyusb` 也落在同一段里，没有现成的 SRAM 代码区可用。
