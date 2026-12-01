# ATK 内核 `-Os` vs `-O2` 对照（2026-12-01）

```text
commit:            0c32ffe（源码不变，只改 targets/atk-dnr2350am-smp.conf 的 opt）
change:            内核 opt = -Os → -O2；user_opt 两版都是 -O2
                   （M33 SMP 与 RV32 SMP 各做一遍，RV32 结果见「补充」一节）
baseline:          0c32ffe 默认镜像（内核 -Os）
target/config:     atk-dnr2350am-smp，build all 默认镜像
board/port/image:  ATK-DNRP2350AM；CDC COM26（2E8A:000A）
toolchain:         go 1.27.1；clang 23.1.4（thumbv8m.main）
```

## 为什么要试

上一轮基准里 M33 的 `memcpy` 只有 RV32 的 38%（157 vs 409 MB/s）。第一反应是内核
`-Os` 把拷贝循环压小了，但查编译命令发现 **`user/mbench.c` 一直是 `-O2`**
（命令行里 `-O2 -O2`），所以「用户程序被 `-Os` 拖慢」这个假设不成立。这轮直接把
内核也换成 `-O2`，看综合指标怎么动。

## 结果

| 指标 | 内核 `-Os` | 内核 `-O2` | 变化 |
|---|---|---|---|
| CoreMark（M33 SMP） | 469 iter/s | **491** | **+4.7%** |
| smpbench single | 153 ms | **146 ms** | −4.6% |
| smpbench speedup | 1.96x | 1.98x | — |
| `piperace 1 256` | 165 ms / 1551 KiB/s | **119 ms / 2151 KiB/s** | **−28% / +38.7%** |
| `mbench pipe` 1 MiB | 89 ms / 11505 KiB/s | **41 ms / 24380 KiB/s** | **−54% / +112%** |
| `mbench` memcpy 2 MiB | 13 ms / 157538 KiB/s | 14 ms / 146285 KiB/s | 噪声内 |
| `mbench` memset 2 MiB | 9 ms / 227555 KiB/s | 10 ms / 204800 KiB/s | 噪声内 |
| `mbench` memmove | 12 ms / 170333 KiB/s | 12 ms / 170333 KiB/s | 不变 |
| `fsbench` 512 KiB | 97 ms / 5278 KiB/s | **82 ms / 6243 KiB/s** | **−15% / +18%** |
| `hello`（host exec） | 61 ms | 61 ms | 不变 |
| **内核 text** | **105694 B** | **146740 B** | **+41 KB（+38.8%）** |
| 内核 bss | 137768 B | 137768 B | 不变 |

## 补充：RV32 SMP 同口径对照（同日补测）

> **本节的数字已作废（2026-12-01 晚）**：那次测量跑在丢时的 tick 上（`uptime` 数 tick，
> 高负载下少报 74%），所以 `memcpy 5→8 ms`、"慢 60%" 都是假象。按 mtime 重测后，
> RV32 的 `-O2` 是**零收益**：拷贝 24/24 ms 不变、pipe 38→44 ms、fs 87→95 ms。
> 见 [`2026-12-01-atk-clock-issue95.md`](2026-12-01-atk-clock-issue95.md) §4 与
> `PERF-REPORT-2026-12-01.md` §5.2。下文保留作为过程记录。

M33 的结果出来后，按同样方式对 `atk-dnr2350am-rv32-smp` 做了一遍（`opt = -Os` →
`-O2`，`user_opt` 两版都是 `-O2`）：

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

**RV32 的 `-O2` 反而更慢，且两次复测完全一致**（mem 8 ms、`mbench pipe` 27 ms、
fs 69 ms；`-Os` 侧同样复测稳定在 5 ms / 54 ms）。用户态代码两版相同，所以差异只能
来自系统层：内核体积 107 → 127 KB 改变了 flash 布局 / ramdisk 位置 / XIP cache 行为。
**结论与 M33 相反：RV32 不建议开 `-O2`**。机理已于 2026-12-02 单独定位，见
[`../PERF-UNROLL-LONG-2026-12-02.md`](../PERF-UNROLL-LONG-2026-12-02.md) §9：内核 `.text`
在 XIP 区，代码落点改变 XIP cache 的组冲突，同一份工作量按落点能差 6–13%，整段位移
可到 40–50%。所以这里 42%、60% 的"变慢"不是 `-O2` 生成的代码更差，而是落点变了；
判别方法是同一镜像内比较，或加 padding 做 A/B。

## 结论

1. **M33 的内核 `-O2` 收益集中在走内核代码的路径**：pipe 一次拷贝翻倍（89→41 ms），
   `piperace` 少 28%，`fsbench` 少 15%，CoreMark +4.7%，smpbench 单核少 7 ms。
   这些是 `kernel/pipe.c`、镜像层、调度/系统调用被 `-O2` 展开的结果。**RV32 上没有
   这个收益**，只有 `piperace` 变快（−17.5%），`mbench pipe` 反而慢 42%。
2. **M33 上 `memcpy`/`memset` 完全不受影响**（13→14 ms、9→10 ms，噪声波动）——它们是
   用户态 `user/lib.c`，两版都是 `-O2`。但 **RV32 上同一份用户代码却慢了 60%**
   （5→8 ms），说明这部分还受系统层（内核体积 → flash 布局 / XIP cache）影响，
   不能只用优化等级解释，也不能据此认定 M33 的拷贝慢是 `-Os` 造成的。
3. **代价是内核 text +41 KB（+38.8%）**。ATK 的 flash 是 4 MiB、内核只有 100–150 KB，
   空间上完全放得下；但如果目标是压 `-Oz`/小镜像，`-O2` 会明显反向。
4. 真正的取舍（**M33 限定**）：pipe/fs 是常走路径，2 倍值得那 41 KB；RV32 上 `-O2`
   全面变慢，建议保持 `-Os`。要不要改 target 默认值属于策略决定，我没有动仓库里的
   `targets/*.conf`（实验后已恢复 `opt = -Os`，`build all` 18/18，工作区干净）。

## 复现

```sh
sed -i 's/^opt = -Os$/opt = -O2/' targets/atk-dnr2350am-smp.conf
go run ./cmd/tos build -target atk-dnr2350am-smp -v      # -v 可确认 mbench 是 -O2
python build/bench_atk.py -p COM26 --runs 5 --label kernelO2
git checkout targets/atk-dnr2350am-smp.conf && go run ./cmd/tos build all
```
