# 上板复测：手写展开拷贝（`3a3916c`）——基准变快，但 M33 会被跑崩

date:        2026-12-01 20:00–21:10 GMT+8
board:       ATK-DNRP2350AM（CDC COM26 / UART0 COM14 CH343）
image:       `atk-dnr2350am-smp`、`atk-dnr2350am-rv32-smp`，`go run ./cmd/tos build all`
commit:      `9f761d2`（改动 `3a3916c libc: unroll the copy loops by hand`）
config:      内核 `-Os`，user_opt `-O2`（与上一轮基准同口径）
result:      **基准 PASS；M33 soak FAIL（板子复位）**

## 1. 基准：确实变快了

板端计时，5 次中位（ms），`bench_atk.py`：

| workload | M33 上版 | **M33 本轮** | RV32 上版 | **RV32 本轮** |
|---|---|---|---|---|
| `piperace 1 256` | 165 | **128** (−22%) | 118 | **122** (+3%) |
| `mbench pipe` 1 MiB | 89 | **50** (−44%) | 38 | **23** (−39%) |
| `mbench` mem（2 MiB） | 13 | **11** (−15%) | 24 | **13** (−46%) |
| `fsbench` 512 KiB | 97 | **85** (−12%) | 87 | **83** (−5%) |

单次样本（`last sample`，吞吐）：

```
M33 : memcpy 11 ms 186181 KiB/s   memset  6 ms 341333 KiB/s   memmove 11 ms 185818 KiB/s
      pipe 50 ms 20480            fsbench 84 ms 6095
RV32: memcpy 12 ms 170666 KiB/s   memset  7 ms 292571 KiB/s   memmove 14 ms 146000 KiB/s
      pipe 23 ms 44521            fsbench 83 ms 6168
```

- RV32 的 `memcpy` 从 24 ms 降到 12–13 ms，**追平 M33**（上版是 M33 的 1.8 倍慢）。
- `mbench: selfcheck ok (4 offsets × 4 offsets × 0..96 bytes)` 两架构都打印，拷贝语义自检通过。
- CoreMark / smpbench 不受影响：M33 461 iter/s、single 157 ms / 1.97x；RV32 461、214 ms / 1.93x。
- 体积代价很小：内核 text M33 105694 → **105878**（+184 B），RV32 107080 → **107420**（+340 B）。对比内核 `-O2` 的 +20~41 KB，几乎免费。

## 2. T3 四镜像通过（说明问题不在启动/验收路径）

`run_accept33_uart0.py`，UART0 COM14 捕获启动标记，CDC COM26 触发 BOOTSEL：

| 镜像 | 结果 |
|---|---|
| `atk-dnr2350am` | 18/18 |
| `atk-dnr2350am-smp` | 20/20 |
| `atk-dnr2350am-rv32` | 19/19 |
| `atk-dnr2350am-rv32-smp` | 21/21（首轮超时停在 BOOTSEL，手拷 UF2 后单独重跑通过） |

## 3. T4 FAIL：M33 的 10 分钟 soak 会被跑崩

三次独立运行，全部在 `piperace` 上把板子打复位（CDC 端点消失，`ClearCommError`，
UART0 回到新启动的 `[cpu1] took pid 2`）：

| 运行 | 结果 | 死在第几轮 |
|---|---|---|
| `9f761d2-t4-atk-smp.log` | FAIL | cycle 3（`HardFault`，`sp=0x1000451f`） |
| `9f761d2-t4-atk-smp-rerun.log` | FAIL | cycle 7 |
| 修复 memmove 后 `fix-soak-quick/run1/run2` | FAIL | cycle 2 / 3 / 6 / 7 |

故障转储的关键行（第一次）：

```
[pid 34] stack overflow (sp 0x1000451f, stack 0x2007c004..0x2001bf80)
HardFault: pc=0x20010738 lr=0x20010738 cfsr=0x00020000 hfsr=0x40000000
```

`pc` 落在 `.bss`（`0x20000630 + 0x21970` 之内）、`cfsr=0x00020000` 是 INVSTATE、
栈描述符的两端颠倒——是被踩坏后的跳转，不是某个已知函数内部崩。

**RV32 同镜像不受影响**：同一构建的 `atk-dnr2350am-rv32-smp` 跑同一循环 20 轮全过。

## 4. 定位过程（A/B 矩阵）

先把周期缩到能快速复现的最小集合。`soak_board.py` 的 `CYCLE` 写死，用
`build/cycle_probe.py`（不入库）指定命令序列：

| 命令序列 | M33 结果 |
|---|---|
| 原 soak 全序列 | 2–10 轮内崩 |
| `mem,wheap,piperace,ls /bin \| wc,prot rodata,prot heap,ps` | cycle 6 崩（不需要 `deep 3`） |
| `piperace` ×20 | 20 轮全过 |
| `mem,wheap,piperace` ×20 | cycle 11 崩（证实 S3 可作快速复现器） |

再按函数和架构分：

| 内核拷贝实现 | 架构 | 结果 |
|---|---|---|
| 全部未展开（`1f5de2c`） | M33 | **40 轮全过**（另有一次 10 min / 58 cycles PASS） |
| 只 `memcpy`+`memset` 展开 | M33 | 18 轮过 |
| 只 `memmove` 展开（含下述修复） | M33 | 20 轮过 |
| **全部展开** | **M33** | **2–10 轮内崩（4 次）** |
| 全部展开 | RV32 | 20 轮全过 |

也就是说：单个函数都撑得住，两个都快才崩——符合"时序窗口"特征，不是单一函数的语义错误。
`user/lib.c` 可以排除：`piperace` 自身只用 128 B 栈缓冲 + 逐字节 `write`，不调 `memcpy`；
而且只换内核就已复现。

## 5. 顺带发现一个真 bug：`memmove` 反向块内顺序错了

`3a3916c` 把 `memmove` 从字节循环改成"正向交给 memcpy + 反向整字"。反向的 16 字节块写成
**升序** `dw[0]=sw[0]; dw[1]=sw[1]; dw[2]=sw[2]; dw[3]=sw[3];`。当 `dst` 比 `src` 高
**4 / 8 / 12 字节**（同对齐、小于一个块）时，先写 `dw[0]` 就把同一块里还没读的
`sw[2]/sw[3]` 覆盖了。

主机穷举（`build/overlap_test3.c`，4 字节字模拟，gap 0–40 × n 0–200）：

```
升序：gap=4  185 个用例失败   n=16..200
      gap=8  185 个           n=16..200
      gap=12 185 个           n=16..200       合计 555
降序：0 个失败
```

改法就是块内降序（`dw[3]` 先来），与单字反向循环语义一致。这条会影响 tty 行编辑
（`pending`/`hist_pool` 的 `memmove`）和任何 `dst > src` 且间隔 < 16 的重叠移动，
**与本次崩溃不是同一个原因**——打了这个补丁后 soak 仍然崩。

## 6. 现状与建议

- 基准收益是真的（RV32 拷贝追平 M33、M33 管道 −44%），但**这版不能发**：M33 会在
  分钟级 soak 内复位。
- 建议按架构退：`kernel/string.c` / `user/lib.c` 的展开先只保留在 RV32 上，或整体回退，
  等第二个原因定位后再放开。
- 下一步该查的方向：既然只在 M33/Thumb-2 且"两个都快"时崩，优先怀疑
  (a) 内核栈余量——展开后多占寄存器/栈，栈区 peak 已经顶到 16384；
  (b) pipe/wakeup 的既有竞态窗口被更快的拷贝缩短——
  `user/piperace.c` 的注释本身就写了"a waker can slip into the gap"。
  这两条都比继续改 string.c 更值得先验证。

## 7. 没跑的

- **T4 其余项**（RV32 SMP 10 min、kthreads、xfer 四组合、QEMU T2 smoke/soak）：
  M33 崩溃后不再继续，`NOT RUN`。
- T0：`go vet` 干净；`go test` 仅 `TestPinnedToolchainSources` 失败（`user/csc|rvm|rcc`
  与兄弟仓库 `tinyos-script` 漂移，上一轮在 `062ac2d` 基线上同样失败，与本改动无关）；
  `toscc` 样例编译 `user/hello.c` → 1793 → 1214 B 通过。
- 板子最后已刷回 `9f761d2` 的 `atk-dnr2350am-smp` 默认镜像，在线。

日志：`build/9f761d2-t4-atk-smp*.log`、`build/probe-*.stdout`、`build/ab-*.log`
（本地，不入库）。
