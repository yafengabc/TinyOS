# 资源评审（2026-12-05）逐项结论

原文：`docs/RESOURCE-REVIEW-2026-12-05.md`（基线 `6692bc8`）。
落地记录：`acceptance/2026-12-05-resource-review-batch1-9e09f6e.md`、
`acceptance/2026-12-05-review-batch2-measurements-b92c973.md`、
`acceptance/2026-12-05-c3-kstack-8k-b693a48.md`。

## 已改并验证

| 项 | 结果 | 证据 |
|---|---|---|
| §3.2/4.1 `FD_FILE` 位置竞态 | `group_lock` 串行化 read/write/lseek + kthreadtest 双线程同 fd 用例 | batch1 卡 |
| §1.2/3.1 C3 编进 panel | 改为按 `board.conf` 的 `lcd` 推导；显式 `panel=on` 在无 lcd 板上构建失败 | batch1 卡 |
| §1.3 ktask 空池 | 无客户端镜像 arena 1 KiB → 0 | batch1 卡 |
| §1.6 remote mock | `features.remote_mock` 门控 | batch1 卡 |
| §1.4 pin 表 | 新增 `pin_devs` 目标键，C3 = 28（实测省 640 B，不是 1,088） | batch1 卡 |
| §1.8 stage 缓冲 | 合并为一块 | batch1 卡 |
| §3.3/4.2 堆记账 | 计入 8 B 块头 | batch1 卡 |
| §3.4 openfiles 满表 | 首次打印一行 | batch1 卡 |
| §1.5 CPU 表 | 按 `TOS_MAX_CPUS` 定长（原修法里的 `PLAT_MAX_CPUS` 不是常量表达式） | batch1 卡 |
| §1.1 内核栈 | 加 `/proc/stack` 高水位；C3 实测上界 1.7 KiB → 16 → **8 KiB** | batch2 卡、C3 kstack 卡 |
| §1.7/C4 bounce | 加 `/proc/lfs` 的 `bounce` 计数 | batch2 卡 |
| §2.1-C1 tick | 无输入时不取 `proc_lock` | batch2 卡 |

## 测了但**不改**

- **§1.7/C5 删 4 KiB bounce**：不能删。C3 上 `dd` 400 KiB + `csc` 后 `bounce 0`，但
  `xfer` 64 KiB PUT/GET 之后 `bounce 1` —— 未对齐回退路径不是死的。缓冲保留，
  计数器留着（下一次要先弄清那条 I/O 来自哪里）。
- **§1.9/C8 量产镜像降诊断**：前提不成立。`configs/release.conf` 已经有
  `boot_trace = 0`，也就带 `TOS_DIAG = 0`；C3 上 release 与默认镜像只差
  `.text 224 B / .rodata 112 B / .bss 16 B`。
  `proc_lite = on` 能再省约 `.text 1,276 B + .rodata 600 B`，但会删掉
  `/proc/mem`（`free` 直接不能用）、`/proc/lfs`、`/proc/stack`、`/proc/cpuinfo`，
  对面向用户的发布镜像不划算。独立的 `diag` 键也没必要：release 两项都已关，
  默认镜像保留诊断是给 `accept` / `accept33` 读启动标记用的。
- **§2.2-C7 `sched_pick()` 位图**：评审自己的结论是不建议（已实测“代价是取代码，
  不是里面的记账”），不做。
- **§2.1-C2 sleeper 计数、§2.4-C6 用户串边界、§2.5/2.6**：不做（易错/收益小/评审
  结论就是不改）。

## 评审里需要修正的三处

1. **§1.2 的落点**：`panel` 是 config 文件 `[build]` 的键，target 文件只解析
   `[target]`；修在 `internal/build` 的板级推导里。
2. **§1.5 的机制**：`PLAT_MAX_CPUS` 是 `board/*/layout.c` 的 `const uint32_t`，
   不能做文件作用域数组维度；用 `TOS_MAX_CPUS`。
3. **§4.1 的严重性**：`ramdisk_read/write` 用 littlefs 句柄自己的位置，字节不会丢；
   丢的是 `f->pos/f->size` 镜像。但同一句柄的并发调用也要串行化，所以整段
   `FD_FILE` 分支进 `group_lock`，不只是两行更新。

## C3 尺寸（`objdump -h`）

| 镜像 | .bss | .text | .rodata |
|---|---|---|---|
| 评审基线 `6692bc8` | 60,992 | 63,412 | — |
| 默认（本批之后） | **48,976** | **60,924** | 9,840 |
| release（`configs/release.conf`） | 48,960 | 60,700 | 9,728 |
| release + `proc_lite`（未采用） | 48,960 | 59,424 | 9,128 |

默认镜像相对评审基线：**RAM −12,016 B（19.7%）、flash −2,488 B（text+rodata）**。

## 待上板

- ATK 面板（`lcdconsole`/`screen`/`fb`）：维护者暂时无法确认，记 `NOT RUN`，
  跟踪在 #108。

## 附：ARM 侧的 map（评审阶段 D）

`rpi-pico2-smp`（`TOS_KEEP_SYMS=1 TOS_LD_EXTRA=-Map=build/pico2.map`）：

```
.bss total 133,728
  61,457  kernel_heap.o       (heap = 60k + 记账)
  32,768  arm_start.o         (2 x 16 KiB 内核栈)
  18,654  kernel_process.o    (threads 32 x 192 + procs 16 x 488 + ktask arena 4 KiB + 全局)
   8,578  kernel_ramdisk.o
   2,624  kernel_tty.o
   1,536  kernel_periph.o     (48 + 48 pin 表)
```

**仍然值得做的一项**：RP2350 的内核栈 16 → 8 KiB。依据是 C3 实测上界 1.7 KiB、
QEMU arm 2.1、QEMU rv32 1.9，且 RP2040 已经发行 8 KiB；SMP 省 16 KiB、UP 省 8 KiB。
按评审自己的规矩，**先要一次 Pico 2 / ATK 的 `/proc/stack` 读数**再改
（板子能跑串口即可，不需要面板）。

其余是产品选择，不建议动：`max_procs = 16`（threads 32）是 Pico 2 的 RAM 许可；
48 项 pin 表对 30 GPIO + 5 ADC 有 13 项余量（改成 40 只省 256 B）；60 KiB 堆按
板级实测。
