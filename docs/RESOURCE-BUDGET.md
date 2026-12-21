# 资源预算

> 这份文档是**实测数字**的汇总，用于选型和新板子定尺寸。
> 数字来源：链接产物（`readelf -S`）+ 板侧 `free` / `/proc/stack`。
> 复现命令见文末。**不要用估算值覆盖这里的实测值。**

## 1. 各目标静态占用（实测）

单位：字节。`.text` + `.rodata` 在 XIP flash 上，**不占 SRAM**。

| 目标 | CPU | 核数 | `.text` | `.rodata` | `.bss` | `.data` | `.noinit` | SRAM 合计 | Flash 合计 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
| `esp32c3-generic` | RV32IMC | 1 | 59,704 | 9,616 | 47,344 | 28 | 84 | **48,816** | **69,320** |
| `rpi-pico` | Cortex-M0+ | 1 | 128,272 | — | 49,408 | 1,932 | 124 | **51,464** | 128,272 |
| `rpi-pico2-smp` | Cortex-M33 | 2 | 97,196 | — | 116,752 | 1,564 | 184 | **118,500** | 97,196 |
| `atk-dnr2350am-rv32-smp` | Hazard3 | 2 | 106,424 | — | 93,664 | 1,120 | 3,760 | **98,544** | 106,424 |

> [!NOTE]
> ARM 目标的 `.rodata` 被链接器并入 `.text`，所以只有一列。
>
> **C3 的 SRAM 合计含 `.boot` 1,340 B**：C3 的启动代码在 SRAM 里
> （`0x40380000` 指令总线别名），所以 `47,344 + 28 + 84 + 1,340 = 48,796`，
> 与板侧 `free` 报的 `kernel 48816` 差 20 B 对齐填充——**两者一致**。
> Flash 合计 = `.text` + `.rodata`（`.boot` 不重复计）。

**为什么 RP2350 的 `.bss` 比 C3 大一倍多**：堆 arena（60 KiB / 32 KiB）
+ 每核内核栈 + `MAX_PROCS = 16` 的任务表（`threads[32]` + `procs[16]`）
+ ktask arena。这是 520 KiB SRAM 上的产品选择，不是浪费。

### C3 `.bss` 构成（`4005d49`，实测）

| 项 | 字节 | 说明 |
|---|---:|---|
| 堆 arena | 15,360 | `heap = 15k` |
| 内核栈 | 8,192 | `kstack = 8k`（实测高水位 1.7 KiB） |
| ramdisk（littlefs 镜像） | ~8.6 KiB | 每目标独立 FS 镜像 |
| 任务表 `threads[16]` + `procs[8]` | ~9 KiB | `max_procs = 8` |
| `bounce[4096]` | 4,096 | 未对齐块 I/O 回退（**不能删**，见 §5） |
| `dents`（readdir 快照） | 1,280 | |
| pin 表 28×16×2 | 896 | `pin_devs = 28` |
| 其它（tty / console / procfs / devfs） | 余量 | |

---

## 2. 任务区、数据窗与栈区（实测）

任务区 = `[__app_base, PLAT_APP_MAX)`，按 `PLAT_APP_GRAIN` 切数据窗。
**任务区是"能同时跑多少程序"的唯一上界，但它不等于数据窗容量**——
栈区与 4 KiB 空洞从任务区顶部划走一块。

| 目标 | `__app_base` | `PLAT_APP_MAX` | 任务区 | grain | 数据窗可用 | 数据窗 grain 数 |
|---|---|---|---:|---:|---:|---:|
| `esp32c3-generic` | `0x4038c000` | `0x403DC000` | **320 KiB** | 4 KiB | **300 KiB** | **75** |
| `rpi-pico2-smp` | `0x20020000` | `0x20080000` | **384 KiB** | 4 KiB | **364 KiB** | 91 |
| `rpi-pico` | `0x20010000` | `0x20040000` | **192 KiB** | 4 KiB | **172 KiB** | 43 |
| `atk-dnr2350am-rv32-smp` | `0x2001c000` | `0x20080000` | **400 KiB** | 4 KiB | **380 KiB** | 95 |

**数据窗可用 = 任务区 − 栈区初始 16 KiB − 4 KiB 空洞**（`win_data_end_locked()`）。
栈区按 16 KiB 步进增长（位图上限 128 KiB）时这个数会下降；增长被数据窗挡住时
`stack_area_grow_locked()` 拒绝，栈不够就用 `TOS_STACK()` 声明或换板。

> [!NOTE]
> 任务区大小随 `__kernel_end` 浮动，**同一块板的不同 ISA 镜像可以不一样**：
> ATK 的 RV32 镜像是 400 KiB（`__app_base = 0x2001c000`），
> M33 镜像是 **384 KiB**（`__app_base = 0x20020000`，内核更大）。
> 查自己那张镜像的实际值用 `nm build/kernel-<target>.elf | grep __app_base`，
> 或板侧 `free` 的 `tasks` 行。

**布局**：数据窗 = 镜像在底、`sbrk` 往上长；栈窗按线程从用户区顶部的栈区分配；
两者之间留一个 4 KiB 空洞。`ps` 的 `wink` 列是数据窗，`stk`/`sz` 列是栈窗。

### 最小窗口成本

- **有栈区的板**（C3 / RP2040 / RP2350 两个 baseline，即 `PLAT_STACK_AREA != 0`）：
  数据窗 = `round_up(max(span, raw_size) + heap_ask, grain)`，最小 1 个 grain（4 KiB）。
  **不含栈、也没有每窗口 guard**——栈从栈区单独申请，空洞取代了 `HEAP_GUARD`。
- **无栈区的端口**（QEMU virt / mps2、x86）：仍是旧路径
  `round_up(img + stk + heap_ask + HEAP_GUARD, grain)`。

> [!NOTE]
> `layout_check()` 里的 `min_win = round_up(stk + guard + PLAT_PAGE_SIZE, grain)`
> **仍在**，但它是启动期的保守下界检查，不是这些板子的实际窗口成本。
> 窗口组成的变更见 [`STACK-AREA-DESIGN.md`](STACK-AREA-DESIGN.md)（2026-11-28 原型 2）。

> [!WARNING]
> **`__app_base` 的对齐粒度与窗口粒度不一致，会吃掉节省。**
> C3 的 `kernel.ld` 是 `__app_base = ALIGN(__kernel_end, 0x4000)`（**16 KiB**），
> 而 `PLAT_APP_GRAIN = 0x1000`（4 KiB）。后果：内核在边界上方 1,296 B 以内的
> 任何节省**都不会**变成任务区。2026-12-05 那次 304 → 320 KiB 就是靠
> "堆 16k → 15k"跨过 16 KiB 边界换来的（`4005d49`），`unused` 从 15,088 B
> 降到 2,144 B。
>
> 根治办法是把 `kernel.ld` 粒度改成 4 KiB（C3 走 TOR PMP，无对齐要求），
> 之后每省 4 KiB 就多 4 KiB 任务区。**这是独立的布局改动，尚未做**
> （需单独一轮 T1 + T2 + T3，判据是 `free` 的 tasks 数）。

---

## 3. 堆（heap）定尺寸

| 目标 | `heap` | 实测峰值 | 余量 |
|---|---:|---:|---|
| `esp32c3-generic` | 15 KiB | **7.8 KiB** | 1.96× |
| `rpi-pico` / `rpi-pico-smp` | 8 KiB | — | — |
| `rpi-pico2` / `rpi-pico2-smp` | 16 KiB | 5.8 KiB（T4 基线）/ 11.4 KiB（UP 压力）/ 16.1 KiB（SMP 并发压力） | 极端并发仅 ~240 B |
| `atk-dnr2350am*` / `rp2350-generic`（M33） | 60 KiB | — | — |
| `rpi-pico2-rv32*` / `atk-*-rv32*` | 32 KiB | — | — |
| QEMU `rv32` / `arm` / `x86` | 256 KiB / 128 KiB / 256 KiB | — | 模拟目标，不参考 |

**C3 的 15 KiB 不是按峰值定的，是按 `__app_base` 的 16 KiB 边界定的**
（见 §2 的警告）。峰值 7.8 KiB 是 3 条并发 pipe + 全 fd 表 + exec argv 的压力实测，
含 8 B 块头记账。**不要按"峰值 2.2×"把它改回 16k——那会把任务区弄丢 16 KiB。**

**RP2350 M33（2026-12-21）**：`rpi-pico2` / `rpi-pico2-smp` 已从 60 KiB 降到
**16 KiB**（共享 arena，不是每核）；`free` 在旧 60 KiB 10 分钟 T4 的峰值为
5,968 B，新 16 KiB 单核 10 分钟 soak peak 11,440 B，双核并发
`piperace 2×1 MiB &` + 5 级管道压力 peak **16,144 B / 16,384 B**（used 回到 0）。
任务区由 400/384 KiB 增至 **432 KiB**（`__app_base=0x20014000`）。16 KiB 通过
验证但极端并发余量只有 240 B；若需更宽余量再评估 24–32 KiB。ATK/generic M33
仍为 60 KiB，RISC-V 仍为 32 KiB。详见 `acceptance/2026-12-21-pico2-heap16-8b31221.md`。

分配器：静态 `.bss` arena 上的 first-fit + 空闲块合并，8 B 块头
（`heap.c`）。**运行期不增长**，用满即 `kmalloc` 返回 NULL，
`pipe()` / `open()` 明确报错，`free` 的 `peak` 说明是哪个分配被拒。

> [!NOTE]
> `heap.c` 的 arena 注释已与 `targets/esp32c3-generic.conf` 对齐（2026-12-05）：
> C3 是 `heap = 15k`、实测峰值 7.8 KiB。**注释里同时写明了"不要只按峰值定尺寸"**——
> 15 KiB 是 `__app_base` 的 16 KiB 边界决定的。

---

## 4. 内核栈（kstack）

| 目标 | `kstack` | `/proc/stack` 实测高水位 | 余量 |
|---|---:|---:|---|
| `esp32c3-generic` | 8 KiB | **1.7 KiB** | 4.7× |
| `rpi-pico2-smp` | 8 KiB × 2 核 | 2.2 / 2.1 KiB（**来自 16 KiB 镜像**） | — |
| QEMU `arm` | — | 2.1 KiB | — |
| QEMU `rv32` | — | 1.9 KiB | — |

读数含 1 KiB paint 余量，是**上界**不是均值。

> [!WARNING]
> **内核栈是单一栈**（每核一条），溢出是全系统级故障，不是单任务故障。
> 哨兵 `"STAK"` 在 tick 里查，踩到就 panic。
> **在拿到目标板的 `/proc/stack` 读数前不要改 `kstack`。**
>
> RP2350 的 8 KiB 镜像（`7baa51a`，八张）**`accept33` 仍是 `NOT RUN`**——
> 读数来自 16 KiB 镜像，按 `AGENTS.md` 不算闭环。

---

## 5. 不能省的缓冲（实测否决过）

| 缓冲 | 字节 | 为什么保留 |
|---|---:|---|
| `bounce[4096]` | 4,096 | 未对齐块 I/O 回退。`dd 400K` + `csc` 后 `bounce 0`，但 `xfer` 64 KiB PUT/GET 后 **`bounce 1`**——**不是死路径，不能删**。`/proc/lfs` 的 `bounce` 计数留着，下次先查清那条 I/O 来自哪里 |
| littlefs（完整可写） | 17.6 KiB flash | 自研极简 FS 的掉电正确性验证成本高于省下的字节 |
| `FS_CACHE_SIZE` 512 | — | 512→4096 实测 fsbench 175 vs 177 ms **无收益**，代价 +10.5 KiB 静态 RAM，**已否决并回退** |
| `dents`（readdir 快照） | 1,280 | 与 `bounce` 时间上不重叠，但合并成 union 属于独立改动，未做 |

---

## 6. 裁剪能省多少（实测）

| 裁剪项 | 条件 | 省 RAM | 省 Flash |
|---|---|---:|---:|
| 显示路径（`TOS_DISPLAY`） | 板级 `peripherals` 无 `lcd` | 608 B | 1,220 B |
| console 文本镜像（`panel`） | 板级无 `lcd` → `panel` 推导 off | 960 B | 1,544 B |
| ktask 栈池 | 无 kthread 客户端 | 1,024 B | ~800 B |
| `remote_ep` mock | `features.remote_mock` 未开 | 288 B | 752 B |
| pin 表 48→28 | `pin_devs` 目标键 | 640 B | — |
| CPU 表 8→1 槽 | `TOS_MAX_CPUS` | 364 B | — |
| flash stage 合并 | 读写共用一块 | 512 B | — |
| **合计** | | **4,396 B** | **~4.3 KiB** |

C3 累计（评审基线 `6692bc8` → `4005d49`）：**RAM −13,664 B（21.9%）、
flash −3,908 B**。

> [!NOTE]
> `proc_lite = on` 能再省约 `.text` 1,276 B + `.rodata` 600 B，但会**删掉
> `/proc/mem`（`free` 直接不可用）**、`/proc/lfs`、`/proc/stack`、`/proc/cpuinfo`，
> 对面向用户的发布镜像不划算。**未采用。**
> 量产镜像用 `configs/release.conf`（`boot_trace = 0`），与默认镜像只差
> `.text` 224 B / `.rodata` 112 B / `.bss` 16 B。

---

## 7. 可观测手段

资源占用**必须可量化**，这是设计的一部分：

| 手段 | 读什么 |
|---|---|
| `free` | kernel / tasks / heap（used, peak, total）/ unused |
| `cat /proc/stack` | **每核内核栈高水位**（`process_kstack_used()`） |
| `cat /proc/mem` | 内存分项 |
| `cat /proc/lfs` | littlefs 统计 + **`bounce` 计数**（未对齐回退是否被走到） |
| `cat /proc/threads` | 线程表 |
| `cat /proc/cpuinfo` | 每核状态 |
| `ps` | `wink` 数据窗 / `stk` `sz` 栈窗 / `cpu` 时间列 / `%CPU` |
| `mbench` / `fsbench` / `piperace` | 板端自计时吞吐（含 selfcheck） |
| `python scripts/esp-c3/bench.py` | 宿主侧 5 次取中位 |
| `build/build-config.txt` | 这次构建的 heap / max_procs / kstack / opt / features **及每个值的来源层** |

> [!TIP]
> 每张发布镜像都带 `tinyos-<target>.build-config.txt`。CI 没有 `tos.conf`
> （走 target 默认值），本机验收通常有一份——**两者都能跑，但"验收过"
> 不能直接搬到发布物上**。比对这份文件一眼就够。

---

## 8. 新板子定尺寸的顺序

1. **先量内核栈**：填 `0xCC` paint → 跑一遍最深的路径（`exec` + littlefs 写 +
   `ps`）→ 读 `/proc/stack` → 按 **2× 余量**定 `kstack`。
2. **再量堆**：跑压力（3 条并发 pipe + 1 MiB `dd` + `cat|wc` + `ls /bin|wc` +
   `rvm`）→ 读 `free` 的 `peak` → 按 **2× 余量**定 `heap`。
   注意 `heap_used` 已计入 8 B 块头（`heap.c:96`）。
3. **再定 `max_procs`**：它同时决定 `threads[]` + `procs[]` 的 `.bss` 字节
   和能并发跑多少程序。
4. **最后看 `__app_base` 对齐**：确认 `kernel.ld` 的 `ALIGN()` 粒度与
   `PLAT_APP_GRAIN` 的关系，否则省下的字节会掉进空隙。

## 复现

```sh
# 各目标静态占用
TOS_KEEP_SYMS=1 go run ./cmd/tos build -target esp32c3-generic
riscv32-unknown-elf-readelf -S build/kernel-esp32c3-generic.elf
riscv32-unknown-elf-nm build/kernel-esp32c3-generic.elf | grep -E '__kernel_end|__app_base'

# 逐符号 / 逐目标文件聚合
TOS_KEEP_SYMS=1 TOS_LD_EXTRA="-Map=build/c3.map" \
  go run ./cmd/tos build -target esp32c3-generic

# 板侧运行时
python scripts/esp-c3/flash.py --build -p COM4
python scripts/esp-c3/accept.py -p COM4
```

**板侧实测（C3 COM4，`4005d49`）**：

```
kernel        48816        47
tasks        327680       320
kernel heap   15360         0     15360       784
unused         2144         2
```

`/proc/stack` 1.7 KiB of 8 KiB；`/proc/lfs` `bounce 0`；`accept.py` **42/42**。

相关：[`DESIGN-TRADEOFFS.md`](DESIGN-TRADEOFFS.md)（为什么这么定）、
[`PERF-REPORT-2026-12-01.md`](PERF-REPORT-2026-12-01.md)（吞吐）、
[`RESOURCE-REVIEW-2026-12-05-OUTCOMES.md`](RESOURCE-REVIEW-2026-12-05-OUTCOMES.md)（逐项落地）。
