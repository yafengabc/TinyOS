# 内核 C / 汇编注释复核（2026-12-05）

commit: `e68cbec`（只改注释，不改代码；生成代码与布局未变）
基线: `03e1772`
范围: `kernel/*.{c,h}`、`kernel/plat/*.h`、`arch/arm/*`、`arch/rv32/*`
方法: 注释与代码逐条对照；大文件按注释密度排序后优先看密集区
（`kernel/plat/memprot.h` 65.8%、`kernel/process.h` 49.0%、
`arch/arm/platform.c` 34.4%、`arch/rv32/platform.c` 32.5%、
`kernel/string.c` 31.7%、`kernel/process.c` 28.0%）。

结论：没有发现“注释描述的行为和代码相反”导致安全边界失效的情况；发现
16 处事实性不一致（数字过时、机制说反、注释对象已删除），其中 3 处会误导
维护者做出错误修改（内核栈池、`__app_base` 对齐、`ps` 缓冲余量）。另有 1 个
可复现的截断问题和 4 个潜在约束未写进注释。所有已确认的事实错误都在
`e68cbec` 中显式修正，逐条列在下面，没有静默改写。

## 1.【不一致】（已修正）

| # | 位置 | 注释原意 | 代码事实 |
|---|---|---|---|
| A1 | `arch/arm/start.S:33` | “ARM uses half the RV32/x86 size” | ARM 与 RV32 默认都是 `16384`；RV32 的 C3/H3 也已经是 8 KiB |
| A2 | `arch/arm/start.S:631` | 每核栈区间写作 `(N+1)*16K` | 尺寸来自 `ARM_KSTACK_BYTES`，8 KiB target 上不成立 |
| A3 | `kernel/cpu.h:24` | 链接器按 `KSTACK_BYTES * PLAT_MAX_CPUS` 预留 | `start.S` 用的是 `TOS_MAX_CPUS`；`cpu_init()` 校验用 `min(PLAT, TOS)` |
| A4 | `kernel/cpu.h:35` | “ARM/RISC-V 取 16 KiB … 32 KiB 有一半没用过” | 发行板是 `kstack = 8k`；实测 1.7 KiB（C3）、2.2/2.1 KiB（Pico 2 SMP） |
| A5 | `kernel/cpu.h:65` | `MAX_CPUS` 是 CPU 表上界，“8 * ~24 字节” | `cpus[]` 由 `TOS_MAX_CPUS` 定尺；`cpu_t` 是 52 B；`MAX_CPUS` 只约束 ktask / `irq_ready` 数组 |
| A6 | `kernel/cpu.h:63` | “for the boot-time check above” | 校验在 `kernel/cpu.c:cpu_init()`，不在本文件“上面” |
| A7 | `kernel/process.c:4896` | `process_dump` 的 1.5 KiB “small next to the 32 KiB kernel stack” | 内核栈 8 KiB；1.5 KiB 约占 19%，且只够约 20 行（见 D1） |
| A8 | `kernel/process.c:1900` | “a 32 KiB window has 12 KiB for the image” | 现布局是 4 KiB / 16 KiB grain + 栈区，该算式已不成立 |
| A9 | `kernel/process.c:96` | 描述“build defines this for atk-dnr2350am-rv32 only”的一段注释 | 该宏已删除，注释后面没有代码；同一事实在 `PLAT_WIN_ALIGN_BUDDY` 与 `platform.h` 已有 |
| A10 | `kernel/plat/memprot.h:111` | “linker aligns `__app_base` to `PLAT_APP_GRAIN`” | C3 链接脚本对齐 `0x4000`，而 `PLAT_APP_GRAIN = 0x1000` |
| A11 | `kernel/plat/memprot.h:117` | “每个发行程序的高水位都低于 1 KiB” | `/proc/stack` 实测峰值 6.3 KiB（`user/stk.c`，声明 `TOS_STACK(16 * 1024)`） |
| A12 | `kernel/string.c:29` | 同一段 “Four words per pass…” 连写两遍；三处“neighbour's 16 KiB block” | 栈尺寸随 target 变（8 KiB）；三个函数重复同一段事故记录 |
| A13 | `arch/arm/platform.c:1405` | “RP2350's 16 KiB grain” 的 48 KiB 窗口例子 | RP2350 grain 是 4 KiB，且有 16 KiB 栈区，栈不在窗口里 |
| A14 | `arch/arm/platform.c:1658,1757` | 两个核“stacking exceptions in the same 16 KiB” | 内核栈已 8 KiB；“16 KiB”只是事故当时的数字 |
| A15 | `kernel/process.c:828` | 驱动递归“wrapped 16 KiB and died” | 事故是历史事实，但会把 16 KiB 误读成当前栈大小 |
| A16 | `kernel/process.c:838` | “is 16 KiB enough?” | 栈大小是 per-target（4/8/16/32 KiB），问题是“够不够”，不是“16 KiB 够不够” |

### 修正后的关键文本

`kernel/cpu.h`：

```c
/* Bytes of kernel stack per CPU.  arch/{arm,rv32}/start.S reserve
 * `KSTACK_BYTES * TOS_MAX_CPUS` in .bss and arch/x86/entry.S reserves the
 * same constant; process.c uses it for the overflow guard.
 * ...
 * cpu_init() therefore compares the linked pool against
 * `KSTACK_BYTES * min(PLAT_MAX_CPUS, TOS_MAX_CPUS)` and panics on a
 * mismatch.
 *
 * Default is 16 KiB for ARM and RISC-V, 32 KiB for i386 (entry.S).  The
 * small boards override it in the target file (`kstack = 8k`): RP2040,
 * RP2350 and the non-WiFi C3 all ship 8 KiB, because measured high-water
 * marks are 1.7 KiB (C3) and 2.2/2.1 KiB (Pico 2 SMP)...
 */
```

`kernel/plat/memprot.h`（把 C3 特定叙述改成不依赖布局的约束）：

```c
 * The last two are what make a single NAPOT PMP entry describe the stack
 * exactly: a region that starts on a coarse boundary but is smaller than the
 * distance to the next one would encode as the larger region *containing*
 * the stack, making the guard page below writable and the top of the real
 * stack unreadable...
 *
 * ... ordinary programs stay well under 1 KiB, while the deliberate stress
 * case (`stk`, /proc/stack peak) reached 6.3 KiB and declares
 * TOS_STACK(16 * 1024).
```

## 2.【缺失关键风险 / 约束】

已补：

- `kernel/pipe.c:109`：`pipe_read()` / `pipe_write()` 读 `readers` / `writers`
  不取 `p->lock`。补上了成立条件：所有**递减**都在 `proc_lock` 下
  （`process_pipe_closed()`），所以不会漏掉关闭；唯一在 `proc_lock` 外的是
  `fd_clone()` 的**递增**，漏读它最多使最后一次写变成 `EPIPE`，不会破坏
  ring，也不会丢引用。这条以前只写在 `pipe.h` 的总述里，函数现场没有。
- `kernel/cpu.h:65`：写清 `MAX_CPUS` 约束的是哪些数组、`cpus[]` 由谁定尺，
  避免下一次“把 `MAX_CPUS` 调小省 .bss”时改错对象。

建议补、但本次未改（需要 owner 决定是否加断言）：

- `kernel/process.c:35` `volatile int g_fault_exit[2]`，访问用
  `cpu_id() & 1u`。当前 SMP 目标都是 2 核，所以正确；但 `MAX_CPUS` 允许
  8，三核以上会两个 CPU 共用槽位。建议在数组旁注明“只支持 2 核”或加
  `_Static_assert(TOS_MAX_CPUS <= 2, ...)`。
- `kernel/pipe.c` 的 `readers/writers` 是锁内的普通 `++/--`（不是原子操作）。
  两个支持的 ISA 上这没问题，但注释应说明“不得移出锁、也不得改成无锁读”，
  否则下一次“优化”会直接制造丢失计数。

## 3.【过度注释】（已精简，保留约束）

| 位置 | 处理 |
|---|---|
| `kernel/string.c` | 三个函数各贴一遍 20 行 M33 事故记录 → 保留在 `memcpy`，另两处各两行并指回；删掉 `memcpy` 里重复的短路注释块 |
| `kernel/process.c:99` `QUANTUM` | 26 行基准叙述 → 保留“slice 是公平性旋钮、不是延迟旋钮”，以及支撑 1 kHz / 1 tick 的数字；删掉逐项推演 |
| `kernel/pipe.c` | 字段注释和 `pipe_ref_reader()` 头注释重复讲 `fd_clone()`/ABBA，合并为“字段为什么需要锁”+“为什么还要关中断” |
| `kernel/cpu.h` | guard 漂移事故从 8 行压到 4 行，保留 0x5354414B 这个可检索证据 |
| `kernel/plat/memprot.h` | C3 的 16 KiB 叙述改成通用约束，不再绑定一个会变的布局 |
| `kernel/process.c:4896` | 删掉“`ps` 在堆满时还能用”的展开，保留结论和代价 |

保留未删（有信息量，不属于废话）：`arch/*/start.S` 的异常帧布局、
`arch/rv32/platform.c` 的 PMP 条目分配、`arch/arm/platform.c` 的
`kern_sp` 迁移事故、`kernel/ramdisk.c` 的 `fs_lock -> heap_lock` 顺序。
这些是“改错就会坏”的约束，不是过程记录。

## 4. 可疑 bug（独立列出，未改逻辑）

### D1（真实，建议修）`ps` 在 16 进程配置下静默截断

> 2026-12-05 已修（`f68eb57`）：`ps` 改为逐行输出，不再有固定缓冲；
> `/proc/ps` 的快照按 `process_ps_cap()` 分配（32 线程 2,097 B）。
> 下面是修复前的记录。

`kernel/process.c:4896` 用 `char buf[1536]` 调 `process_ps_text()`。
表头 69 B，单行约 73 B（`%4d` 各列 + 5 字符 state + 15 字符名），
`1536 B` 只放得下约 20 行。默认 `TOS_MAX_PROCS = 16` 时
`TOS_MAX_THREADS = 32`（`process.c:58`），所以 `ps` 会丢掉尾部线程，
且 `process_ps_text()` 到 `cap` 就 `break`，不报错。

建议：缓冲按 `MAX_THREADS` 定（约 `40 + 73 * MAX_THREADS`），或让
`process_dump()` 逐行输出、不经过固定缓冲。前者在 32 线程时约 2.4 KiB，
仍小于当前 8 KiB 内核栈的 1/3；后者不占栈。没有改，因为这是行为/内存
取舍，不属于注释任务。

### D2（潜在）`cpu_init()` 的栈池校验与实际预留不一致

`arch/arm/start.S:632`、`arch/rv32/start.S` 预留
`TOS_MAX_CPUS * KSTACK_BYTES`，`cpu_init()` 却拿
`min(PLAT_MAX_CPUS, TOS_MAX_CPUS) * KSTACK_BYTES` 比较。发行目标里两者
相等；若将来出现 `PLAT < TOS` 的板子（例如 1 核板复用 SMP 构建），链接
正确也会在启动时 panic。建议校验用 `TOS_MAX_CPUS`，另加一条
`cpu_count <= PLAT_MAX_CPUS` 的检查。

### D3（记录项，不是安全 bug）C3 的 `__app_base` 与 grain 不一致

C3 链接脚本对齐 `0x4000`，`PLAT_APP_GRAIN = 0x1000`。TOR PMP 不要求更粗
对齐，`layout_check()` 也只检查 grain，所以不会错；代价是每次省下的
12 KiB 落在对齐空隙里，任务区不变。已经在
`docs/RESOURCE-REVIEW-2026-12-05-OUTCOMES.md` 作为下一布局项，
`memprot.h` 里错误的“linker aligns to PLAT_APP_GRAIN”已按事实改写。

### D4（低风险）未加锁读 `readers/writers`

见 §2 第一条。`fd_clone()` 并发安装读者时，写者可能看到旧的
`readers == 0` 并返回 `EPIPE`。窗口极窄，且调用方本来就在“对方随时可能
关闭”的语义里；记录在案，不改。

### D5（潜在）`g_fault_exit` 的 2 槽位

见 §2。三核以上会互踩标志；当前目标最多 2 核。

## 5. 未覆盖 / 下一步

- 本次逐行核对了 `kernel/{cpu.h,pipe.c,string.c}`、两个 `start.S`、
  `memprot.h`、`platform.h` 的约束段，以及 `process.c` / `platform.c`
  的注释密集区和所有出现 “16 KiB / 32 KiB / used to” 的位置。
  `kernel/{console.c,tty.c,syscall.c,elf.c,procfs.c,heap.c,ramdisk.c}`
  只抽查了与栈、锁、bounce 相关的注释；`arch/x86` 只看栈尺寸。
- 建议下一轮按“中断上下文”做一遍函数头：哪些函数只能在
  `proc_lock` + 关中断下调用、哪些可从 tick 调用。当前这些信息分散在
  `pipe.h`、`process.c` 的局部注释里，汇编入口没有统一说法。
- 术语：代码里 `thread_t` / task / TCB 三种叫法混用（`process.h` 用
  TCB，`process.c` 多数写 task，`pipe.h` 写 task）。本轮没有批量改名；
  约定应是“对象叫 `thread_t`（TCB），运行中的线程叫 task”，新增注释按此写。
- 硬件未跑：本次只改注释，T2/T3 记为 `NOT RUN`，见验收卡。

## 6. 证据

- 代码：`e68cbec`（8 个文件，+117/−178）。
- T0: `go build ./...`、`go vet ./...`、`go test ./... -count=1` PASS。
- T1: `go run ./cmd/tos build all` → 18/18；另单独构建
  `rpi-pico2-smp`、`esp32c3-generic`、`rv32` PASS。
- 原始日志不入库；验收卡：
  `docs/acceptance/2026-12-05-comment-review-e68cbec.md`。
- CI run `47473602709`：前两次 `qemu smoke (rv32smp)` 提示符超时，第三次
  重跑 PASS；`rv32smp` ELF 在父提交和本提交上字节一致
  （`842C06CE…F482B`），确认是抖动而非回归。
