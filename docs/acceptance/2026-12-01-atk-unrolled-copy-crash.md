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

---

## 8. 追加：第二条线索挖完了——是既有的 SMP 管道竞态，不是拷贝语义

### 8.1 拷贝逻辑清白：同代码加一点延迟就不崩

把三个 4 字块循环里各插一条无意义的 `volatile` 空转（语义完全不变，只是变慢）：

| 构建 | M33 `mem,wheap,piperace` ×20 |
|---|---|
| 展开（无延迟） | 2–10 轮内崩 |
| **展开 + 每块一条 volatile 空转** | **20 轮全过** |

同样的指令序列、同样的内存写范围，只改变耗时就从必崩变成全过 → 不是写错了，是时序。

### 8.2 单核不崩

`atk-dnr2350am`（UP，同一份展开源码）：同一循环 **20 轮全过**。
栈用量与核数无关，所以这也把"内核栈余量"排除了（原假设 a 不成立）。

### 8.3 必须同时有 SMP + 管道

| 序列（SMP 镜像） | 结果 |
|---|---|
| `mem,wheap,hello` ×20（spawn 任务但不用管道） | 20 轮全过 |
| `mem,hello,piperace` ×20 | **第 2 轮崩** |

### 8.4 基线也会崩，只是慢得多

用 `1f5de2c` 的原始拷贝（就是跑出 58 cycles PASS 的那份）压重管道 `piperace 4 32`：

| 取样 | 结果 |
|---|---|
| 12 次 | 第 8 次崩 |
| 15 次 | 全过 |
| 60 次 | 第 32 次崩 |

约 **2 次 / 55 轮（3.6%）** 的偶发率；而展开版在同一台板子上 `piperace` 2–10 次
就崩。**数量级差异，不是性质差异**：`3a3916c` 没有引入这个 bug，它把命中率放大了
两个数量级。

### 8.5 `90bb59c` 的 ARM gate 只是把命中率压回去，竞态仍在

`90bb59c` 把 4 字块在 ARM/i386 上关掉（OPEN-ITEMS §36），M33 回到单字循环。
在同一台板、同一负载下复测当前树：

| 构建（M33） | `piperace 4 32` |
|---|---|
| 展开版 `9f761d2` | 2–10 次内必崩 |
| 基线 `1f5de2c` | 2 / 55（3.6%） |
| **当前树 `90bb59c`（ARM gate）** | **1 / 143（0.7%）** |

所以 gate 让 soak 重新变绿（这是对的取舍），但**底层竞态没修好**：按这条负载仍能
在百次量级上命中。

### 8.6 结论与下一步

- 崩溃是 **SMP 下管道阻塞/唤醒路径的既有竞态**。`kernel/string.c` 的展开只是让临界区
  变短、单位时间内 block/wake 次数变多，把这个窗口撞开——**拷贝语义本身没问题**
  （8.1 的延时实验已证明）。
- 复现器（不需要展开版，20 秒一轮）：`piperace 4 32` 连跑，当前树约 0.7%、
  基线约 3.6%、展开版必现。
- 建议的插桩位置（按性价比）：
  1. `sched_switch()` 认领 `next` 之前断言 `next->cpu < 0 && next->state == ST_READY`，
     命中写 `.noinit` 后停机（`.noinit` 能活过复位，链接脚本就是为此留的）；
  2. `struct pipe` 的 `head/tail/count` 不变量（`count <= PIPE_SIZE`、
     `(head + count) & PIPE_MASK == tail`），用来区分"环被写坏"还是"任务上下文被写坏"；
  3. 有了 1/2 的取向，再决定往 `block_on_pipe_locked()`/`pipe_deliver_locked()` 的
     `prev->cpu` 认领窗口里查，还是往 `fd_close_in()` 的引用计数路径查。
- 展开版在这条竞态修好之前不要合并；RV32 侧不受影响，可以保留收益。

## 9. 竞态修好之后：展开已恢复，M33 700 轮全过（2026-12-02）

§8.6 的"展开版不要合并"是**等到根因修好为止**；根因已修，本轮把展开重新放开。

**根因回顾**（详见
[`2026-12-01-sched-audit-m33-fd51864.md`](2026-12-01-sched-audit-m33-fd51864.md) §6.7，
commit `6ccb223`）：不是拷贝语义、也不是 §8.5 猜的管道 block/wake 窗口，而是
`plat_prepare_user_frame()` 把帧的 `kern_sp` 固化成"**准备帧的那个核**"的内核栈顶。
内核栈每核独立（16 KiB/核），任务被 `sched_pick()` 放到另一核时 `arm_resume` 的
`mov sp,r3` 就装上邻核的栈顶 → 两核在同一块里互相压栈覆盖 → 输的一方落进 `.bss`
（`proc_lock` 是池下第一个对象）→ 异常入口 MSTKERR → `pc=0`。展开块只是让临界区
更短、单位时间 block/wake 更密，把这个窗口撞得更勤——所以它看起来像"展开导致的"。

**改动**：`kernel/string.c` / `user/lib.c` 的 6 处 gate 由
`#if !defined(__arm__) && !defined(__i386__)` 改为
`#if !defined(TOS_ARM_M0P) && !defined(__i386__)`——M33 恢复 4 字展开，
M0+（从未用该块验证过）与 i386 仍保持逐字/逐字循环。

**反汇编确认**（带符号构建，`memcpy@0x10009cf4`）：`0x10009d30` 起是 4 字展开循环
（`ldr [r1,#0..12]` / `str [r4,#0..12]`，一次 16 字节），块确实编进了 ARM 镜像。

**验证**（默认 SMP 镜像 `unroll-smp-run1.uf2`，`piperace 4 32`）：

| 轮次 | 结果 |
|---|---|
| run1 400 cycles | **全过**（`all 400 cycles ok`） |
| run2 300 cycles | **全过**（`all 300 cycles ok`） |
| UART0 取证 | 0 次 `PANIC`/`EXCEPTION`/`[STALL]`/`[PREV]`，1436 次 `verified 32 KiB` |

对比 §1/§8.4 的展开版历史（**2–10 轮内必崩**，4 次复现），累计 700 轮零崩溃。
结论：**展开块本身没问题，此前的崩溃是每核内核栈顶的 SMP 缺陷**；§8.5 的 ARM gate
可以撤销。

### 9.1 两架构 × 两配置的完整矩阵

M33 修好后把 RV32 一起充分测了（用户要求"RV SMP 也要充分测试"）。RV32 从机制上
没有同一条 bug：它的 trap 入口是**每核独立**的（`trap_entry_h0/h1`，各自硬编码
`__kernel_stack_top - N*KSTACK_SHIFT`），恢复时 `addi t0, sp, FRAME_SIZE` 从帧地址
**反推**内核栈指针，不依赖事先固化的栈顶；`plat_prepare_user_frame()` 只写
`frame->sp`（用户栈），没有 `kern_sp` 这个字段（`plat_frame_get_kernel_sp()` 返回 0
并注明"sp 由帧地址导出"）。

全部在 ATK-DNRP2350AM 上跑，同一条展开代码，`piperace` 连跑：

| 架构 | 配置 | 负载 | 轮次 | 结果 | UART0 取证 |
|---|---|---|---|---|---|
| M33 | 默认 | `piperace 4 32` | 400 + 300 | 全过 | 0 panic / 0 `[PREV]` / 1436 verified |
| M33 | kthreads | `piperace 4 32` | 300 | 全过 | 0 panic / 0 `[PREV]` / 612 verified |
| RV32 | 默认 | `piperace 4 32` | 400 + 300 | 全过 | 0 panic / 0 `[PREV]` / 484 verified |
| RV32 | 默认 | `piperace 8 16`（8 对并发） | 200 | 全过 | — |
| RV32 | kthreads | `piperace 4 32` | 400 | 全过 | 0 panic / 0 `[PREV]` |

合计 **2 300 cycles**（M33 1 000 / RV32 1 300），零 panic、零复位。
RV32 的 `verified 32 KiB` 计数偏低是因为它的串口更慢、字符交织更多导致少数
`verified` 行被吃掉，轮次以 `cycle_probe` 的 `all N cycles ok` 为准。

镜像体积：内核 text 的展开增量与 §1 一致（M33 +184 B、RV32 +340 B）。
