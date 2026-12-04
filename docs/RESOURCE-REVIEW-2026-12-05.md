# TinyOS 资源/性能/正确性评审（2026-12-05）

- **基线**：`6692bc8`（本地工作树干净，只有若干未跟踪的 `scripts/tmp-*.py` 与 `rv32emu-c/`）。
- **范围**：调度器、任务控制块、PMP/内存隔离、中断处理、定时器、队列/环形缓冲、底层驱动、
  内存分配、上下文切换、系统调用、任务优先级逻辑、littlefs/存储、低功耗相关路径。
- **方式**：**先实测再评审**。构建 C3 镜像并导出 lld map（`build/c3.map`）+ 带符号 ELF，
  按段 / 按目标文件 / 按符号三个粒度聚合，再回到源码逐条定位。
  **未改任何实现文件**，本次只产出 `build/c3.map` 与本文档。
- **优先级**：① 资源节约 ② 执行性能与延迟 ③ 正确性/稳定性/安全。
- **说明**：所有"省 N 字节"都是从 map 里读出的实测值，不是估算；标注"待测"的项明确说明
  缺哪个测量点，不做无根据的推断。

---

## 0. 实测基线（ESP32-C3，2026-12-05）

构建命令（可复现，见附录 A）：

```
TOS_KEEP_SYMS=1 TOS_LD_EXTRA="-Map=build/c3.map" \
  go run ./cmd/tos build -target esp32c3-generic
```

### 0.1 段尺寸

| 段 | 地址 | 尺寸 | 占 RAM？ |
|---|---|---|---|
| `.boot` | `0x40380000` | 1,340 B | 是（IRAM） |
| `.data` | `0x40380550` | 32 B | 是 |
| `.noinit` | `0x40380570` | 84 B | 是 |
| `.bss` | `0x403805d0` | **60,992 B** | 是 |
| `.text` | `0x42004000` | 63,412 B | **否（XIP）** |
| `.rodata` | `0x420137c0` | 9,820 B | **否（XIP）** |

- 内核 RAM 合计：`0x40380000` → `__kernel_end 0x4038f410` = **62,480 B**。
- `__kernel_end` → `__app_base 0x40390000` 空隙 **3,056 B**（4 KiB grain 下不可避免）。
- 任务区 `0x40390000` → `0x403DC000` = **311,296 B = 304 KiB**（76 个 4 KiB grain）。
- `.rodata` 里 **`.rodata.str1.1` = 8,403 B**（`0x20d3`），占 rodata 的 85.6% —— 全部是
  字符串字面量，是 flash 侧最大的单一可裁剪项（见 §1.9）。

### 0.2 `.bss` 按目标文件（合计 60,992 B，已归属 60,952 B）

| 字节 | 目标文件 | 主要内容 |
|---|---|---|
| 16,404 | `kernel_heap.o` | `arena` 16,384 + 记账 20 |
| 16,384 | `rv32_start.o` | 内核栈（`TOS_KSTACK_BYTES`） |
| 9,236 | `kernel_process.o` | `threads[16]` 4,096 + `procs[8]` 3,904 + 合并全局 1,216 + `ktask_arena` 1,024 |
| 8,585 | `kernel_ramdisk.o` | `bounce` 4,096 + `openfiles[12]` 1,344 + `dents` 1,280 + `readbuf/progbuf/lookbuf` 1,536 + `lfs` 128 |
| 2,636 | `kernel_tty.o` | `q_pool` 1,024 + `raw_q` 512 + `hist_pool` 512 + `hist_keep` 256 + 其它 |
| 1,536 | `kernel_periph.o` | `gpio_node[48]` 768 + `adc_node[48]` 768 |
| 1,324 | `esp32c3-generic_platform.o` | `plat_block_read.stage` 512 + `plat_block_write.stage` 512 + `uart_rxq` 264 |
| 1,032 | `esp32c3-generic_usj_console.o` | `txq` 1,024 |
| 1,000 | `kernel_screen.o` | `cells[20][48]` 960 + 状态 |
| 956 | `kernel_devfs.o` | `names` 512 + `devs` 384 + 其它 |
| 664 | `kernel_hwdev.o` | `fb_line` 512 + `led_idx/key_idx/lcd_idx/fb_idx` 128 |
| 424 | `kernel_cpu.o` | `cpus[8]` 416 |
| 288 | `kernel_console.o` | `echo_q` 256 + 状态 |
| 288 | `kernel_remote_ep.o` | `mock_q` 256 + `mock_len` 16 + 索引 |
| 80 | `kernel_procfs.o` | — |
| 40 | `rv32_platform.o` | — |
| 37 | `esp32c3-generic_board_devs.o` | — |
| 20 | `kernel_mem_domain.o` | — |
| 12 | `kernel_console_sink.o` | — |

### 0.3 `.bss` 单符号 Top（≥128 B）

| 字节 | 符号 | 说明 |
|---|---|---|
| 16,384 | `arena` | 内核堆（`heap = 16k`，已从 80 KiB 降下来） |
| 16,384 | （`rv32_start.o:.bss`） | 内核栈 |
| 4,096 | `threads` | `thread_t[16]`，256 B/项 |
| 4,096 | `bounce` | littlefs 未对齐 I/O 回退缓冲 |
| 3,904 | `procs` | `proc_t[8]`，488 B/项 |
| 1,864 | （ramdisk 合并全局） | — |
| 1,612 | （tty 合并全局） | — |
| 1,536 | （periph 合并全局） | = `gpio_node` + `adc_node` |
| 1,344 | `openfiles` | `ofile_t[12]`，112 B/项 |
| 1,280 | `dents` | readdir 快照 |
| 1,216 | （process 合并全局） | — |
| 1,032 | （usj_console 合并全局） | 含 `txq` 1,024 |
| 1,024 | `ktask_arena` | 内核线程栈池 |
| 1,024 | `q_pool` | tty 队列池 |
| 1,000 | （screen 合并全局） | 含 `cells` 960 |
| 960 | `cells` | 文本镜像 `char[20][48]` |
| 956 | （devfs 合并全局） | 含 `names` 512 / `devs` 384 |
| 768+768 | `gpio_node` / `adc_node` | `struct pin_node[48]` ×2，16 B/项 |
| 664 | （hwdev 合并全局） | 含 `fb_line` 512 |
| 512 ×8 | `readbuf` `progbuf` `lookbuf` `raw_q` `hist_pool` `fb_line` `names` `plat_block_*.stage` ×2 | — |
| 416 | `cpus` | `cpu_t[8]`，52 B/项 |
| 384 | `devs` | — |
| 288 | （console / remote_ep 合并全局） | 含 `echo_q` 256 / `mock_q` 256 |
| 264 | `uart_rxq` | — |
| 256 ×3 | `pending` `mock_q` `hist_keep` | — |
| 128 | `lfs` | `lfs_t` 主体 |

### 0.4 `.text` 按目标文件（合计 63,412 B，XIP 不占 RAM）

| 字节 | 目标文件 | 备注 |
|---|---|---|
| 14,962 | `lfs_lfs.o` | littlefs 本体（必要成本） |
| 12,522 | `kernel_process.o` | 调度 + exec + syscall 主体 |
| 3,400 | `kernel_ramdisk.o` | — |
| 3,008 | `kernel_elf.o` | — |
| 2,990 | `kernel_syscall.o` | — |
| 2,584 | `kernel_procfs.o` | 纯 `/proc` 视图（4.1% 代码） |
| **2,466** | **`kernel_hwdev.o`** | **C3 无显示硬件，见 §1.2** |
| 2,214 | `esp32c3-generic_platform.o` | — |
| 2,178 | `kernel_tty.o` | — |
| 2,060 | `kernel_console.o` | — |
| 1,796 | `kernel_fd.o` | — |
| **1,544** | **`kernel_screen.c`** | **C3 无显示硬件，见 §1.2** |
| 1,450 | `kernel_devfs.o` | — |
| 1,344 | `kernel_periph.c` | — |
| 760 | `kernel_cpu.c` | — |
| **752** | **`kernel_remote_ep.o`** | **loopback mock，见 §1.6** |
| 748 | `kernel_lz4.o` | — |
| 718 | `esp32c3-generic_spi.o` | — |
| 678 | `kernel_string.o` / 678 | `rv32_platform.o` |
| 656 | `esp32c3-generic_i2c.o` | — |
| 648 | `kernel_pipe.o` | — |
| 440 | `esp32c3-generic_board_devs.o` | — |
| 438 | `kernel_heap.o` | — |
| 408 | `esp32c3-generic_pwm.o` | — |
| 390 | `kernel_main.o` | — |
| 374 | `esp32c3-generic_usj_console.o` | — |
| 324 | `kernel_console_sink.o` | — |
| 300 | `kernel_libgcc.o` | — |
| 208 | `kernel_board_check.o` | — |
| 206 | `esp32c3-generic_gpio.o` | — |
| 66 / 56 / 30 / 10 | `mem_domain` / `lfs_util` / `uaccess` / `mailbox` | — |

### 0.5 本次**没有**拿到的数据（相关结论一律标"待测"，不猜）

- 硬件性能计数器 / perf 采样（MCU 上没有；C3 无 PMU 采样基础设施）。
- **内核栈高水位**——内核里根本没有这个测量点（见 §1.1，这是本次最重要的缺口）。
- 运行时堆碎片曲线（只有 `heap_peak` 单一峰值，且该指标本身偏低，见 §3.3）。
- **C3 以外目标的 map**（RP2040 / RP2350 ARM / RP2350 RV32 / CH32V）。ARM 侧
  `MAX_THREADS` 可能更大，tick 扫描成本会不同，见 §5「低」与 §6 阶段 D。

---

## 1. 资源浪费点（最高优先级）

### 1.1 【建议改·先测·上界省 8,192 B = 内核 RAM 13.1%】内核栈 16 KiB 完全没有高水位测量

- **位置**：`kernel/cpu.h:42-50`（`TOS_KSTACK_BYTES 16384`）、`arch/rv32/start.S`（栈在 `.bss`）。
- **实测**：`.bss` 中内核栈 = **16,384 B**，占内核 RAM 26.2%，仅次于堆。
- **原因**：`kstack_check()`（`kernel/process.c:855-865`）只做一件事——读 `KSTACK_LOW` 处的
  哨兵字 `"STAK"`（`KSTACK_GUARD 0x5354414B`），被踩了才 `panic`。它**永远不报告用了多少**。
  对比用户栈：`exec()` 用 `STACK_POISON` 填满、`stack_used()` 扫描反推高水位，
  `ps` 的 `stk/sz` 列就是它。**内核栈没有等价物。**
- **最深的已知路径**（按调用链估算，**非实测**）：
  - `trap_handler` 帧（约 160 B）→ `do_exec`（`path[256]` + `argv[12]` + `rpath[64]` +
    `alt[64]` ≈ 432 B）→ `proc_create_claim` → `elf_load` / `lz4` → `ramdisk` →
    littlefs `lfs_dir_relocatingcommit` → `lfs_dir_compact` → `lfs_dir_traverse`（递归）。
  - `SYS_PS` → `process_dump()` 的 `char buf[1536]`（`kernel/process.c`）→ `process_ps_text`。
  - `write_selftest()`（`kernel/ramdisk.c:242-247`，非 `TOS_LFS_RO` 时编译）栈上
    `out[512]` + `tmp[64]` + `lfs_file_t` + `lfs_file_config`。
  - 三条都在 2.5–3.5 KiB 量级。
- **修复方向**：
  1. **先测再改**。在 `process_init()` 里把每核内核栈用 `0xCC` 填一遍（栈在 `.bss`，
     `start.S` 已清零，多一次 memset 只在启动时），在 `free` / `/proc` 里加一行扫描，
     输出高水位。代价 ≈ 20 行代码 + 一次启动 memset。
  2. 拿到数字后按 2× 余量定。`docs/OPEN-ITEMS.md` 里"④ 8 KiB 内核栈 C3 验不了"正是因为
     没有这个测量点——**它现在是可测的，只差一个扫描器**。
  3. 顺带把 `process_dump()` 的 1,536 B 缓冲改成按需，或直接复用 `/proc/ps` 的快照路径
     （`process_ps_text` 已支持传 buffer）。
- **风险提示**：在拿到读数前**不要**动 `TOS_KSTACK_BYTES`。

### 1.2 【建议改·省 1,600 B RAM + 约 3.5 KiB flash·配置 bug】C3 镜像编进了不存在的显示硬件

- **位置**：`internal/build/config.go:119` 的 `Panel: true` 是**全局默认**；
  `targets/esp32c3-generic.conf` 没有 `panel` 键 → 编译行实测 `-DTOS_PANEL=1`。
  **注意：`panel` 键由 target ini 读取（`config.go:187-191`），不是 `board.conf`。**
- **实测**：

| 符号 | 大小 | 位置 |
|---|---|---|
| `cells[20][48]`（文本镜像） | **960 B** | `kernel/screen.c:36-37,49` |
| `fb_line[FB_MAX_W*2]` | **512 B** | `kernel/hwdev.c:328` |
| `led_idx/key_idx/lcd_idx/fb_idx` | 128 B | `kernel/hwdev.c:145-147,325` |
| `kernel_screen.o` `.text` | **1,544 B** | — |
| `kernel_hwdev.o` `.text` | **2,466 B** | — |

- **原因**：`board/esp32c3-generic/board.conf` 的 `drivers = drivers/gpio/esp32c3,
  drivers/serial/esp32c3` 里**没有显示驱动**，`peripherals` 里也**没有 `display`**，
  `plat_display_count()` 落到 `kernel/hwdev.c` 的 weak `return 0`。于是 `hwdev_init()` 的
  `TOS_DEV_DISPLAY` 分支永不进入，`dev/fb0` / `dev/screen` / `dev/lcd0` 永不注册——
  但缓冲和代码都在。
- **为什么 `--gc-sections` 救不了**：`fb_ops` ← `hwdev_init` ← `kmain` 引用链完整；
  `kernel/console.c:75` 的 `con_putc()` **无条件**调 `screen_mirror_putc(c)`。
  （`screen.c:368` 有 `#else` 空实现分支，但只有 `TOS_PANEL=0` 才会走。）
- **修复方向**：`targets/esp32c3-generic.conf` 加 `panel = off`。
  顺带在 `internal/build` 的 schema 校验里加一条一致性检查：
  **"`peripherals` 无 `display` 但 `panel=on` → 报错"**（两个真相来源，见 §3.1）。
- **收益**：1,600 B RAM（内核 RAM 的 2.6%）+ 约 3.5 KiB flash。
- **注意**：C3 的 `led` / `key` 是真实存在的（`board/esp32c3-generic/board_devs.c` 各返回 1），
  所以**只能关 display，不能整块关 `hwdev.c`**。

### 1.3 【建议改·省 1,024 B RAM + 约 800 B flash】ktask 栈池在零客户端的镜像里静态分配

- **位置**：`kernel/process.c:674`（`#if defined(__riscv) || defined(__arm__)`）、
  `:700-716`（`KTASK_ARENA_BYTES` 三级选择 + `static uint8_t ktask_arena[...]`）。
- **实测**：`ktask_arena` = **1,024 B**（map `0x40387540`），加 `ktask_names[1]` /
  `ktask_stack_hw[1]` / `ktask_grains[1]` 约 20 B。
- **原因**：外层守卫是"`__riscv` 或 `__arm__`"，**不是**"有客户端"。而
  `process_ktask_create()` 的全部调用者只有 WiFi 驱动（`drivers/wifi/esp32c3/wifi_{drv,net,osi}.c`），
  C3 目标 `features = pwm, spi, i2c, rir` 没编 WiFi，`TOS_KTASK_TEST` / USB pump 也没开。
  **这是一个零客户端的 1 KiB 静态池 + 一整套 create/syscall/exit 代码路径。**
- **修复方向**：把外层守卫改成"有客户端才编"：
  `#if (defined(__riscv)||defined(__arm__)) && (defined(TOS_WIFI) || defined(TOS_KTASK_TEST) || defined(TOS_USB_PUMP))`
  ——与内层 `KTASK_SLOTS` / `KTASK_ARENA_BYTES` 的三级选择保持同一个条件。
  内层三个 `#if` 分支**已经在判断这些宏了，只是外层守卫忘了**。

### 1.4 【建议改·省 1,088 B】`gpio_node`/`adc_node` 按 48 项分配，C3 只需要 28 项

- **位置**：`kernel/periph.c:296`（`#define MAX_PIN_DEVS 48`）、`:303-304`、`:450-453`（clamp）。
- **实测**：`gpio_node` 768 B + `adc_node` 768 B = **1,536 B**（`struct pin_node` = `dev_t`(12)
  + `int`(4) = 16 B）。
- **原因**：注释写明 48 是给 RP2350 留的余量。C3 只有 22 个 GPIO、6 个 ADC 通道，
  实际需要 28 × 16 = 448 B。**超配 1,088 B（内核 RAM 1.7%）**。
- **修复方向**：
  - 轻量版：让 `MAX_PIN_DEVS` 可被 board/target 覆盖（C3 = 22/6，或共用一个 28）。
  - 彻底版：`struct pin_node` 的 `index` 其实就是数组下标——正确做法是让 `dev_t` 携带
    一个 `int index` 字段而把数组彻底删掉（`dev_t` 12 B → 16 B，8 项常驻 = 128 B，
    **省 1,408 B**）。注释指出"cast 整数当指针不是对象"，所以不能把下标塞进 `dev.priv`。
    **这一条要改 `dev_t` 布局，属跨模块改动，建议单独一个 commit。**

### 1.5 【建议改·省 364 B】单核板分配 8 槽 CPU 表

- **位置**：`kernel/cpu.h:67`（`#define MAX_CPUS 8`）、`kernel/cpu.c:9`（`cpu_t cpus[MAX_CPUS]`）、
  `kernel/process.c:845-852`（`kstack_guard_init()` 按 `MAX_CPUS` 循环）。
- **实测**：`cpus` = `0x1a0` = **416 B**（`cpu_t` = 52 B × 8；注释里写的"8×24 B"是错的）。
  C3 的 `PLAT_MAX_CPUS = 1`，只有 `cpus[0]` 被 `cpu_init()` 初始化，其余 7 项是死字节。
- **修复方向**：`static cpu_t cpus[PLAT_MAX_CPUS]`（`PLAT_MAX_CPUS` 是常量表达式，可作数组维度），
  `kstack_guard_init()` 的循环同步改。**注意** `other_cpu_busy()` 与 `sched_switch()` 的
  panic 诊断里有 `#if MAX_CPUS > 1` 分支，要一起改。

### 1.6 【建议改·省 288 B RAM + 752 B flash】loopback mock 自测编进发布镜像

- **位置**：`kernel/remote_ep.c:11-18`（`mock_q[MOCK_FRAMES][MOCK_FRAME]` + `mock_len` +
  `mock_head/tail/count` + `mock_lock`）、`kernel/syscall.c` 的 `SYS_REMOTE_TEST`。
- **实测**：`mock_q` 256 B + `mock_len` 16 B + 索引 16 B = **288 B `.bss`**；
  `kernel_remote_ep.o` `.text` = **752 B**。
- **原因**：源码注释自己写着"Loopback mock lower: a tiny frame queue with no hardware
  behind it … it is what SYS_REMOTE_TEST exercises in QEMU"。**这是一个没有硬件对应物的
  自测，在所有量产镜像里常驻。**
- **修复方向**：`#ifdef TOS_REMOTE_MOCK` 包起来（和 `TOS_KTASK_TEST` 一样的模式），
  `SYS_REMOTE_TEST` 在未定义时返回 -1。保留一个开 mock 的 CI 目标。

### 1.7 【可选·先测再改·上界省 4,096 B】`bounce[4096]` 的未对齐路径可能从未被走

- **位置**：`kernel/ramdisk.c:51`（`static uint8_t bounce[FS_BLOCK_SIZE]`）、
  `:135` 与 `:188`（`count > FS_BLOCK_SIZE/512` 守卫）、`:154-176`（read 回退）、
  `:204-207`（prog 回退）、`:517`（**无块设备探测**读 1 扇区）。
- **实测**：**4,096 B = 内核 RAM 的 6.6%**，单符号第三大。
- **原因**：`cfg.read_size = cfg.prog_size = 512`（等于设备扇区），`cache_size = 512`。
  `bd_read` 的直通分支条件是 `(byte & 0x1FF)==0 && (size & 0x1FF)==0 &&
  ((uintptr_t)buffer & 3)==0`，源码注释明确写"littlefs's own file cache is sector
  aligned, so most reads do not need the bounce buffer at all"；`bd_prog` 同理，
  注释还记录"Going straight through halved the sector reads on a 3 MiB write"。
- **但 `count` 上界是 8 扇区**（`:135` 的守卫），所以不能直接缩到 512 B。
- **修复方向（两步，不要跳第一步）**：
  1. **先加计数器**：在 `bd_read` / `bd_prog` 的 bounce 分支各加 `io_stats.bounce_hits++`
     （`io_stats` 已存在且已在 `/proc/lfs` 暴露），跑一遍 `dd` + `csc` + `rx` 全流程。
  2. 若计数为 0（注释强烈暗示如此），删掉 `bounce`：
     - 未对齐路径改成返回 `LFS_ERR_IO` 并在 `/proc/lfs` 报出；
     - **`:517` 的探测改用 `readbuf`（512 B，此时 `cfg.read_buffer` 已就位）**；
     - **`:135` / `:188` 的守卫必须同步改成 `count > sizeof(bounce)/512`**，否则
       `memcpy(bounce + (byte & 0x1FF), buffer, size)` 会溢出（见 §4.4）；
     - 或把 `bounce` 与 `dents`（readdir 快照 1,280 B）合成 union——两者时间上不重叠。
  - **省 4 KiB = C3 上整整一个 4 KiB 窗口 grain。**

### 1.8 【可选·省 512 B】`plat_block_read.stage` 与 `plat_block_write.stage` 可以共用

- **位置**：`board/esp32c3-generic/platform.c:698` 与 `:733`（两个 `static uint32_t stage[512/4]`）。
- **实测**：各 512 B，合计 **1,024 B**（占该目标文件 1,324 B `.bss` 的 77%）。
- **原因**：`fs_lock`（`kernel/ramdisk.c:104`）串行化整个 littlefs 调用，读和写不会同时
  各自持有 stage。
- **修复方向**：合并成一个 `static uint32_t stage[128]`，用 `plat_block_dir` 区分或直接共用。

### 1.9 【可选·省约 1.5 KiB flash + 84 B RAM】发布镜像带全量诊断

- **位置**：编译行实测 `-DTOS_DIAG=1 -DTOS_BOOT_TRACE=1`。
- **实测**：`.noinit` 84 B（`kernel/cpu.c:222-232` 的 8 组 `g_spin_*[2]`）；
  `.rodata.str1.1` **8,403 B 字符串**；`kernel_procfs.o` `.text` = **2,584 B**（4.1% 代码，
  纯 `/proc` 视图）。
- **原因**：
  - `TOS_DIAG` 的 `g_spin_*` 数组在单核构建里永远不会被写（`spin_lock()` 在
    `cpu_count <= 1` 时直接 return，`kernel/cpu.c`），但 `.noinit` 分配照旧，
    `spin_lock()` 里那段 diag 代码同理是死代码。
  - **`TOS_DIAG` 没有独立配置键**：`internal/build/build.go:1280-1286` 让它跟随
    `boot_trace`（"the boot-progress lines above and the TOS_DIAG wedge reporting are
    the same decision … so they share boot_trace"）。
- **修复方向**：
  - `targets/esp32c3-generic.conf` 加 `boot_trace = off`（或构建时 `TOS_BOOT_TRACE=0`，
    `build.go:426`），同时关掉 boot 行与 diag。
  - `/proc` 分级裁剪用**现成的** `proc_lite = on`（`config.go:165`，`kernel/procfs.c:185/474/555`
    三处 `!TOS_PROC_LITE` 守卫）——保留 `ps` + `uptime`，丢掉 `mem/dev/lfs/stack/cpuinfo`。
  - `hist_bytes`（`config.go:161`）可把 `hist_pool` 512 + `hist_keep` 256 一起降。
  - **注意**：`AGENTS.md` 要求"不要为了变绿而削弱测试"，所以要**保留一个带 diag /
    全量 `/proc` 的 CI 目标**，只改量产目标。

### 1.10 资源项汇总

| # | 项 | 省 RAM | 省 Flash | 类别 |
|---|---|---|---|---|
| 1.1 | 内核栈（**先测**） | ≤ 8,192 | — | 建议改（先测） |
| 1.7 | `bounce`（**先测**） | ≤ 4,096 | — | 可选（先测） |
| 1.2 | 无显示硬件 | 1,600 | ~3,500 | **建议改（配置 bug）** |
| 1.4 | pin_node 超配 | 1,088 | — | 建议改 |
| 1.3 | ktask 空池 | 1,024 | ~800 | 建议改 |
| 1.8 | stage 缓冲合并 | 512 | — | 可选 |
| 1.5 | CPU 表 8 槽 | 364 | — | 建议改 |
| 1.6 | remote_ep mock | 288 | 752 | 建议改 |
| 1.9 | diag / procfs / hist | 84（+768 可选） | ~1,500 | 可选 |
| | **合计** | **≤ 17,248 B（27.6%）** | **~6.5 KiB** | |

**保守可立即落地**（1.2–1.6、1.8）：**4,876 B RAM = 内核 RAM 的 7.8%，
C3 上约 1.2 个 4 KiB 窗口 grain。**

---

## 2. 性能热点

### 2.1 `process_tick()` @ 1000 Hz 是全系统最热的固定开销

- **位置**：`kernel/process.c` 的 `process_tick()`（约 `:1632-1727`）。
- **为什么是热点**：它不是"每毫秒跑一次小函数"。CPU 0 上每次 tick 的实际工作量：
  1. `tty_poll()`（`kernel/tty.c`，循环上限 `2*RAW_Q` = **1,024 次** `plat_console_getchar()`）；
  2. `console_echo_tick()`（`kernel/console.c`，`spin_trylock`）；
  3. `screen_tick()`；
  4. `process_console_kick()`（`kernel/process.c`，**第二次** `plat_spin_lock_irqsave(&proc_lock)`，
     内含 `MAX_THREADS`=16 扫描）；
  5. `tty_ctrl_deliver()`；
  6. 再取一次 `proc_lock` 做 16 项 sleeper 扫描；
  7. `preempt_if_higher`。
- **锁争抢**：单次 tick 里 **`proc_lock` 被取两次**，两次都是中断屏蔽下的 16 项表扫描。
- **实测代价**：`kernel/process.c:124-130` 的注释给了三构建对照——100 Hz/1 tick 30101 ms、
  1000 Hz/5 ticks 30586 ms、1000 Hz/1 tick 31059 ms，即 **1000 Hz tick ≈ 机器的 1.6%，
  1 ms 时间片再 1.6%**。
- **优化方向**：
  1. `process_console_kick()` 在 tick 里**只在 `tty_line_ready() || tty_raw_ready()` 时**
     才取锁（现在无条件取）。`tty_line_ready()` 就是 `q_cnt > 0`，一次内存读。
     idle shell 场景下直接省掉第二次锁。
  2. `screen_tick()` 在 `TOS_PANEL=0` 的板上应该编译掉（§1.2 顺带解决）。
  3. sleeper 扫描在 `MAX_THREADS=16` 下每次 tick 16 次 `state` 读。维护一个
     `sleepers_count`，为 0 时整段跳过——**C3 上绝大多数 tick 没有 sleeper**。
     代价是所有 `ST_WAIT_SLEEP` / `ST_KT_WAIT` 的状态迁移点都要维护计数（约 8 处），
     属于易错改动，**建议先加断言再改**。

### 2.2 `sched_switch()` 每次切换做 3–4 次全表扫描

- **位置**：`kernel/process.c`（`sched_pick()` / `proc_waiting()` / `ready_others()` /
  `other_cpu_busy()` / `sched_switch()`，约 `:938-1506`）。
- **为什么是热点**：`QUANTUM = 1`（`process.c:131`）意味着只要有 ≥2 个可运行任务，
  **每次 tick 都会走到 `sched_switch()`**——1000 Hz 下 1000 次/秒。每次的实际成本：
  `sched_pick()` = `PRIO_LEVELS(3) × MAX_THREADS(16)` = **48 次探测**；`proc_waiting()` 16 次；
  SMP 路径上再加 `ready_others()` 16 次 + `other_cpu_busy()`。
- **实测代价**：注释（`process.c:128-130`）测过"跳过切到自己的空转只回收 0.03%"，
  并明确结论"**在这个速率下代价是取 tick 路径的代码，不是里面的记账**"。
  这个判断是对的——所以**不要动 `sched_switch()` 的结构**。
- **优化方向（仅 SMP 目标，且有前提）**：`sched_pick()` 的三层循环在 `MAX_THREADS=16` 时是
  48 次串行读；ARM 侧若 `MAX_THREADS=32` 则是 96 次。可改成"每优先级一个 16-bit 就绪位图"
  （`uint16_t ready_mask[3]`），`sched_pick()` 变成 `ctz` + 一次取模。
  **代价是 12 B RAM + 所有状态迁移点要维护位图**——收益/代价比不佳，
  **除非 ARM 侧实测 tick 占比超过 5%，否则不建议改。**

### 2.3 `tty_poll()` 在 I/O 路径上被重复调用

- **位置**：`kernel/ramdisk.c:151`（`bd_read`）、`:193`（`bd_prog`）、`:215`（`bd_erase`）。
- **为什么是热点**：每次 littlefs 块读/写/擦前都调一次 `tty_poll()`。`bd_erase` 是约 20 ms 的
  flash 擦除。`tty_poll()` 本身在无输入时只是一次 `plat_console_getchar()` 返回 -1，很便宜；
  **但** `bd_prog` 的注释说"littlefs may request a whole block (4096 bytes) at once"——
  一次 4 KiB 写会触发 8 次扇区级 `plat_block_write`，**每次前面一次 `tty_poll()`**。
  `dd` 写 400 KiB 就是约 800 次 `tty_poll()` 调用。
- **优化方向**：这里调 `tty_poll()` 的**唯一目的是排空 UART FIFO**，不需要行编辑/回显/历史。
  抽一个 `tty_drain_raw()` 只做 `plat_console_getchar()` → `tty_char()` 的最小路径，
  跳过 `hist_push()`。**注意**：`hist_push()`（`kernel/tty.c`）在池满时对整个 512 B 池做
  `memmove`，1 KiB type-ahead 场景下会反复触发。**先测 `hist_push` 的实际频率再改。**

### 2.4 `copy_user_string()` 逐字节调 `process_user_ok()`

- **位置**：`kernel/syscall.c:43-58`。
- **为什么是热点**：每个路径类 syscall（`SYS_OPEN`/`CREATE`/`STAT`/`UNLINK`/`MKDIR`/`RMDIR`/
  `CHDIR`/`EXEC`/`READDIR_AT`）都调它，最坏 63 次 `process_user_ok()`，每次内部 3–4 次比较
  + `PROC_GROUP()` 宏展开（两次 `cpu_self()` 读 `mhartid`）。`SYS_EXEC` 对 12 个参数各调一次
  = **最多 12 × 255 = 3,060 次边界检查**。
- **优化方向**：`process_user_ok(src, max)` 一次检查整个 `[src, src+max)` 落在窗口内，
  然后按字节扫到 NUL。这需要内核能安全读窗口内未映射的字节——PMP 下窗口内全部可读
  （C3 的 TOR PMP 覆盖整个窗口），所以成立。收益：exec 路径省约 3,000 次比较 ≈ 20 µs。
  **属于可选优化，不是瓶颈。**

### 2.5 `apply_protection()` 每次切换写 7 个 CSR

- **位置**：`kernel/process.c:1144-1234` → `arch/rv32/platform.c:436-487`。
- **为什么是热点**：只有窗口/栈/brk 变化时才重编（`cpu_t.prot` 6 个输入比较），
  这个缓存设计是对的。**但 `sbrk()` 每次都调 `apply_protection()`**（`process.c:4579`），
  而 `py` 的解释器在循环里 sbrk，所以 `py` 跑起来每次 sbrk 都写 7 个 CSR。
- **评估**：C3 的 `csrw pmpaddrN` 在 esp-riscv 上是普通 CSR 写，很快。`pmpcfg0` 的写会短暂
  让所有 entry 失效——`plat_task_protect()` 先写 5 个 `pmpaddr` 再写 `pmpcfg0`/`pmpcfg1`，
  中间窗口里 U-mode 不可达；**但这段在 M-mode、中断屏蔽下执行，没有 U-mode 代码在跑，所以安全。**
- **结论：热点但已优化，不改。**

### 2.6 中断屏蔽窗口：flash 擦除约 20 ms

- **位置**：`kernel/ramdisk.c:212-228`（`bd_erase`）。
- **为什么是问题**：syscall 上下文在 RV32 上 MIE 清除（`arch/rv32/start.S` 的 trap 入口硬件清
  MIE），ARM 上 SVCall 优先级 0 高于 SysTick（`arch/arm/platform.c:109`），所以**两条路径上
  flash 操作都是不可抢占的**。`bd_erase` 注释自述约 20 ms。115200 baud 下 20 ms = **230 字节
  线时间**，C3 的 UART FIFO 是 128 B → **约 100 字节丢失**。
- **现有缓解**：`bd_erase`/`bd_read`/`bd_prog` 都在操作前调 `tty_poll()`，只能救已经到达的
  字节，救不了操作期间到达的。
- **优化方向（结构性，改动大）**：把 flash 擦/写做成可让出——`plat_block_erase` 分成"发起"和
  "轮询完成"，中间 `sched_yield()`。**但这会打破 `fs_lock` 的"持锁期间不阻塞"不变式**
  （`ramdisk.c:94-95` 明确写了 "nothing called here blocks (a future blocking device read
  has to release the lock before it sleeps)"）。
- **结论：记录为已知限制，不要为了它重构 `fs_lock`。** 现有 stop-and-wait 文件协议
  （`rx` 先写后 ACK）已经规避了最坏情况。

---

## 3. 架构问题

### 3.1 【架构】`TOS_PANEL` 默认值与板级 `peripherals` 声明不一致

`internal/build/config.go:119` 的 `Panel: true` 是全局默认，而 `board.conf` 的 `peripherals`
字段已经是"这块板有什么"的权威声明。C3 的 `peripherals = gpio, uart, usb, wifi, spi, i2c,
pwm, flash` 里**没有 `display`**，`drivers` 里也没有显示驱动，但 `Panel` 仍是 true。
这不是"配置没调优"，是**两个真相来源**。

**修法**：让 `Panel` 从 `peripherals` 推导，或在 `internal/build` 的 schema 校验里加一条
"`peripherals` 无 `display` 但 `panel=on` → 报错"。

### 3.2 【架构·中】`process_read`/`process_write` 的 `FD_FILE` 分支不持 `group_lock`

- **位置**：`kernel/process.c:4983-4996`（read）、`:5067-5078`（write）。
- **对比**：`kernel/fd.c` 的 `process_fd_open` / `create` / `close` / `dup2` / `dup` / `pipe`
  **全部**在 `group_lock()` 下改 fd 表。
- **问题**：描述符表的**槽位分配**受保护，但槽位**内容**（`f->pos`、`f->size`）不受保护。
  `process_write` 的 `f->pos += n; if (f->pos > f->size) f->size = f->pos;` 是一个非原子的
  读-改-写。
- **触发条件**：`TOS_KTHREADS` + SMP + 同一进程的两个线程在两个核上写同一个 fd。
  单核和单线程下安全（syscall 不被抢占）。
- **修法**：`FD_FILE` 分支的 `f->pos` / `f->size` 更新包进 `group_lock`。
  **锁序检查**：`glock → fs_lock`（`ramdisk_write` 内部取 `fs_lock`），而 `ramdisk.c:101`
  声明的顺序是 `fs_lock → heap_lock`，没有反向路径，安全。
  `group_lock` 的注释（`process.c:1113-1116`）说"every caller is a syscall handler, so
  interrupts are already masked, and nothing in interrupt context touches a descriptor
  table"——这个不变式成立，可以直接加。

### 3.3 【架构·低】`heap_used` 不计 8 字节块头，堆定尺寸建立在一个偏小的指标上

- **位置**：`kernel/heap.c:96`（`heap_used += b->size & ~ALLOC_BIT;`）与 `:153`（对称减）。
- **问题**：`heap_used` 只累加 payload，8 B 的 `blk_t` 头（`BLK_HEADER`，`heap.c:46`）不计。
  `free` 报的 `used`/`free`/`peak` 因此系统性偏低。littlefs 在写时分配大量小块
  （`heap.c:11-13` 自己说的），实测峰值 7,496 B 若对应约 40 个块，真实占用约 7,816 B——
  **低估 4.2%**。
- **影响**：16 KiB 堆对 7,496 B 峰值是 2.2× 余量，扣掉头开销后是 2.05×。**不危险，但指标是错的**，
  而 `targets/esp32c3-generic.conf` 的整段注释就是拿这个数字做的定尺寸论证。
- **修法**：`heap_used += b->size + BLK_HEADER;`（split 分支按实际块大小算），`kfree` 对称减，
  `heap_peak` 一起改。**这会让历史记录的峰值数字变化，需要在 commit 里说明。**

### 3.4 【架构·低】全局 `MAX_OPEN = 12` 与每进程 `MAX_FDS = 12` 不匹配

- **位置**：`kernel/ramdisk.c:23`（`#define MAX_OPEN 12 /* == MAX_FDS */`）、`:106`
  （`static ofile_t openfiles[MAX_OPEN]`，1,344 B）。
- **问题**：fd 表是**每进程** 12 项，8 个进程理论上 96 个 fd；但 littlefs 句柄表是**全局** 12 项。
  第二个进程在第一个进程开了 10 个文件后 `open()` 会失败，错误是裸的 -1，没有任何提示。
- **修法**：`ramdisk_open()` 满表时 `kprintf` 一次（`ramdisk.c` 已有
  `kprintf("[lfs] read FAIL ...")` 的先例）。把 `MAX_OPEN` 提到 `MAX_PROCS * 4` 更耗 RAM
  （每项 112 B），**前者更好**。

### 3.5 【架构·正面】SMP 跨核共享资源的保护是完整的

专门查了用户点名的这一项，结论是**没有发现漏洞**：

- **进程表**：`proc_lock`，所有获取点都用 `plat_spin_lock_irqsave`（三处例外在
  `process.c:808-815` 有注释说明为何可以分开取）。
- **锁序单一**：`proc_lock` 之外只有 `fs_lock → heap_lock`（`ramdisk.c:101-103`）和
  `glock → {proc_lock, fs_lock}`，无反向路径。
- **pipe**：`readers`/`writers` 独立自旋锁（`kernel/pipe.c:21-29`），注释记录了 fd_clone
  与 close 跨核丢增量的实测故障。
- **控制台输出**：`spin_trylock` + `out_lock_cpu` 区分"本核重入（丢）"与"他核持有（等）"
  （`kernel/console.c`），`kprintf` 保持 try-lock 以免死锁。
- **flash park**：`spin_lock` 循环里调 `plat_flash_park_poll()`（`kernel/cpu.c`），
  避免 flash park 握手死锁。
- **ARM 侧 tty 重入**：`bd_read` 在 syscall 里调 `tty_poll()`，一度认为是 bug
  （ARM 的 SVC 不像 RV32 那样硬件清 MIE）。但 `arch/arm/platform.c:109` 把 SVCall 设成
  优先级 0、SysTick 设成 0x40，同优先级不可互相抢占；USB IRQ 也是 0 且**故意不调
  `tty_poll`**（只 `uart_rx_ring_push`，见 `drivers/usb/rp2350/usb_cdc.c` 的注释）。
  **设计是正确的，不是侥幸。**

### 3.6 【架构·正面】PMP 配置没有发现权限过大的漏洞

- `plat_task_protect()`（`arch/rv32/platform.c:436`）用 TOR，entry 0 只带下界（`cfg[0]=0`），
  code 段 RX、data/stack 段 RW，guard hole 不被任何 entry 覆盖——与
  `kernel/plat/memprot.h:49-53` 的"A port must never cover a gap"要求一致。
- entry 5（trap 向量，256 B）常驻 `PMP_NAPOT|PMP_R|PMP_X`（`platform.c:348-362`），
  U-mode 可执行。**这不是漏洞**：表里 32 条全是 `j trap_entry_h0`，U-mode 跳过去只会触发
  一次正常陷入；handler 体在 PMP 拒绝的内核区，进入时已是 M-mode。
- `pmp_deny_user()`（`platform.c:281`）在 `plat_init()` 里清空 `pmpcfg0..3`，
  `plat_task_protect` 只碰 entry 0..4 + `pmpcfg0` + `pmpcfg1` 低字节，entry 5 的配置在
  `cfg1 & ~0xffu` 里被保留。**正确。**
- **未真机覆盖**：`apply_protection()` 的 brk clamp 分支（`process.c:1193-1194`）和
  `pmp_open_trap_vector` 的 entry-5 保留，只在 C3 上验证过。RP2350 的 Hazard3 走
  `plat_board_task_protect`（NAPOT），本次没审。

---

## 4. 明确 bug / 未定义行为

### 4.1 【中·SMP+线程·必须改】`FD_FILE` 的 `pos`/`size` 竞态

见 §3.2。**会静默丢数据，不会崩。** 复现：SMP 镜像 + `TOS_KTHREADS` + 两个线程
`write()` 同一 fd，`f->size` 的更新会丢。

### 4.2 【低·建议改】`heap_used`/`heap_peak` 系统性偏低

见 §3.3。不是崩溃，但污染了堆定尺寸的唯一依据。**两行改动。**

### 4.3 【低·无需改】`kmalloc_locked` 的分裂阈值

`kernel/heap.c:78`：`if (b->size >= size + BLK_HEADER + 8)`。当 `b->size` 落在
`[size+8, size+15]` 时不分裂，整块拿走，剩余 1–7 字节浪费。
**当前逻辑是对的**（剩余必须能放一个 `blk_t`）；配合 §4.2 的修法后
`heap_used` 记 `b->size + 8`，与实际一致。

### 4.4 【低·落地必查】`bounce` 路径的 `count` 上界与 `FS_BLOCK_SIZE` 耦合

`kernel/ramdisk.c:135` 与 `:188` 的 `if (count > FS_BLOCK_SIZE / 512) return LFS_ERR_IO;`
依赖 `bounce` 恰为 8 扇区。若 §1.7 缩小 `bounce`，这个守卫**必须**同步改成
`count > sizeof(bounce)/512`，否则 `memcpy(bounce + (byte & 0x1FF), buffer, size)` 溢出。
**这是 §1.7 落地时的必查项。**

### 4.5 【低·不改】`process_pipe()` 的失败路径直接 `kfree(p)` 而不递减 refcount

`kernel/fd.c:346-350`：`w = fd_alloc(me)` 失败时 `PFD(me)[r].type = FD_NONE; kfree(p);`。
此时 `p->readers == 1`。因为内存直接释放，refcount 无意义，**没有泄漏也没有双重释放**。
只是"计数与所有权不一致"的代码气味。

### 4.6 明确排除的问题（避免误报）

| 疑点 | 结论 | 依据 |
|---|---|---|
| `tty_poll()` 在 `bd_read`/`bd_prog`/`bd_erase` 里是否可重入 | **安全** | RV32 trap 入口硬件清 MIE；ARM 上 SVCall 优先级 0 高于 SysTick 0x40，USB IRQ（同级）故意不调 `tty_poll` |
| `kstack_check()` 在 tick 里 `panic()` 是否死锁 | **不会** | 它在取 `proc_lock` 之前调用，`panic` → `kprintf` 用 try-lock |
| `process_console_kick()` 持 `proc_lock` 时调 `tty_take_line()` 写用户缓冲 `p->in_buf` | **安全** | 注释（`process.c:1586-1592`）说明扫描+写+状态迁移必须是一个临界区，且不能调 `make_ready()`（会重入 `proc_lock`） |
| `resolve_path()` 截断路径 | **已修** | `path_segments()` 返回 -1 而不是静默截断（`syscall.c:98-99`） |
| `SYS_READDIR` 的 `len == 0` 写 `ptr[-1]` | **已修** | `syscall.c:525-528` |
| `process_user_ok(addr, 0)` 返回 1 而不检查 `addr` | **无害** | 零长度访问不碰内存 |

---

## 5. 风险清单

| 级 | 风险 | 复现条件 | 规避方案 |
|---|---|---|---|
| **高** | 内核栈 16 KiB 溢出（**不是"可能"，是"不可观测"**） | 任何让内核递归深于 16 KiB 的路径：littlefs 目录树异常深、`py` 在 `exec` 里嵌 `exec`、panic 嵌套 `kprintf`（256 B）+ `process_dump`（1,536 B） | **立刻加高水位测量**（§1.1）。在拿到数字前不要动 `TOS_KSTACK_BYTES` |
| **高** | flash 擦除 20 ms 中断屏蔽丢控制台输入 | `dd`/`rx` 大量写 flash 的同时从串口粘贴命令；115200 下丢约 100 B | 已知限制。文件协议是 stop-and-wait 所以不会丢文件数据；粘贴会丢。**不要为此重构 `fs_lock`** |
| **中** | `FD_FILE` `pos`/`size` 竞态（§3.2/§4.1） | SMP 镜像 + `TOS_KTHREADS` + 两线程写同一 fd | `group_lock` 包住 `f->pos`/`f->size` 更新 |
| **中** | `TOS_PANEL` 在无显示的板上默认开（§1.2/§3.1） | 当前 C3 镜像就是这样 | target conf 加 `panel = off`；schema 加一致性校验 |
| **中** | `bounce` 溢出（仅当 §1.7 落地时） | 缩小 `bounce` 但忘改 `count` 守卫 | §1.7 的两步法；改完跑 `dd 400K` + `csc` + `rx` 回归 |
| **低** | `heap_peak` 低估 → 堆定尺寸依据不实（§3.3） | 无（是测量偏差不是故障） | 修 `heap_used` 记账；重测峰值并更新 `targets/*.conf` 注释 |
| **低** | 全局 `MAX_OPEN=12` 静默失败（§3.4） | 多进程同时开 >12 个文件 | `ramdisk_open()` 满表时打印一次 |
| **低** | `ktask_arena` 死池（§1.3） | 无（纯浪费） | 守卫改成"有客户端才编" |
| **低** | C3 以外目标的 `.map` 未审 | RP2040 / RP2350 ARM / RP2350 RV32 / CH32V | 本次只构了 C3。**ARM 侧 `MAX_THREADS` 可能更大，tick 扫描成本与 `sched_pick` 探测次数都会翻倍——建议对 `rpi-pico2-smp` 也出一份 map 做同样聚合。** |

---

## 6. 可落地的改序清单

### 阶段 A：资源（不改行为，回归风险最低）

| # | 动作 | 省 RAM | 省 Flash | 验证 |
|---|---|---|---|---|
| A1 | `targets/esp32c3-generic.conf` 加 `panel = off`；`internal/build` 加"`peripherals` 无 display 但 panel=on"校验 | 1,600 | ~3,500 | T0 + C3 `accept.py` |
| A2 | `kernel/process.c:674` 的 ktask 守卫改为"有客户端才编" | 1,024 | ~800 | T0 + QEMU rv32 smoke |
| A3 | `MAX_PIN_DEVS` 改 board/target 可覆盖（C3 = 22/6） | 1,088 | — | T0 + C3 `periph` 用例 |
| A4 | `cpus[]` 按 `PLAT_MAX_CPUS` 定维 + `kstack_guard_init` 同步 | 364 | — | T0 + rv32smp / arm SMP smoke |
| A5 | `kernel/remote_ep.c` 的 mock 加 `TOS_REMOTE_MOCK` 守卫 | 288 | 752 | T0 |
| A6 | 两个 `stage[512]` 合并成一个 | 512 | — | T0 + C3 `dd` |
| A7 | **加内核栈高水位扫描器**（`process_init` 填 `0xCC`，`free` 输出）——**不改 `TOS_KSTACK_BYTES`** | 0（+4 B） | +~150 | 读数即成果 |
| | **阶段 A 小计** | **4,876 B（7.8%）** | **~5.5 KiB** | |

### 阶段 B：bug 与正确性

| # | 动作 | 类别 |
|---|---|---|
| B1 | `kernel/heap.c` 的 `heap_used`/`heap_peak` 计入 8 B 块头；重测峰值；更新 `targets/esp32c3-generic.conf` 的论证注释 | 建议改 |
| B2 | `process_read`/`process_write` 的 `FD_FILE` 分支用 `group_lock` 保护 `f->pos`/`f->size`（SMP+线程） | **必须改** |
| B3 | `ramdisk_open()` 句柄表满时打印一次 | 建议改 |
| B4 | 复核 A1–A6 之后 `free` 的 `unused` 数字，把 `docs/` 里引用的历史数值更新 | 建议改 |

### 阶段 C：性能（先测后改）

| # | 动作 | 前提 |
|---|---|---|
| C1 | `process_console_kick()` 在 tick 里只在 `tty_line_ready() \|\| tty_raw_ready()` 时取 `proc_lock` | 直接做，省掉 idle shell 下每 tick 一次锁 |
| C2 | sleeper 扫描加 `sleepers_count` 短路 | **先加断言**；8 处状态迁移点，易错 |
| C3 | `bd_*` 里用 `tty_drain_raw()` 替代完整 `tty_poll()` | 先测 `hist_push` 的 `memmove` 频率 |
| C4 | `bounce` 加 `io_stats.bounce_hits` 计数器，跑全流程 | **计数为 0 才做 C5** |
| C5 | 删 `bounce`（省 4,096 B）+ 同步改 `count` 守卫 + `:517` 探测改用 `readbuf` | C4 计数为 0 |
| C6 | `copy_user_string()` 改为整段 `process_user_ok` + 扫描 | 可选，收益约 20 µs/exec |
| C7 | `sched_pick()` 改就绪位图 | **不建议**——`process.c:128-130` 已实测"代价是取代码不是记账" |
| C8 | 量产目标加 `boot_trace = off` + `proc_lite = on`（§1.9） | 保留一个全量诊断的 CI 目标 |

### 阶段 D：需要补的数据

- `rpi-pico2-smp` / `rpi-pico` 的 `.map`（同一套聚合脚本，见附录 A），ARM 侧 `MAX_THREADS`
  更大，tick 成本会不同。
- A7 的内核栈高水位读数（决定 `TOS_KSTACK_BYTES` 能否从 16 KiB 降到 8 KiB，
  **这是单项最大的 8 KiB**）。
- C4 的 `bounce_hits` 计数（决定 4 KiB 能否回收）。
- C8 之后 `.rodata.str1.1` 的差值（当前 8,403 B）。

---

## 附录 A：复现本文档数据的命令

```bash
# 1. 带符号 + map 构建 C3
TOS_KEEP_SYMS=1 TOS_LD_EXTRA="-Map=build/c3.map" \
  go run ./cmd/tos build -target esp32c3-generic

# 2. 段尺寸
riscv32-unknown-elf-readelf -S build/kernel-esp32c3-generic.elf

# 3. 按符号列 RAM（需 TOS_KEEP_SYMS=1，否则 ELF 无符号表）
riscv32-unknown-elf-nm --print-size --size-sort build/kernel-esp32c3-generic.elf \
  | awk '$3 ~ /[bBdD]/'

# 4. 按段 / 按目标文件聚合 map（lld map，Windows 路径含空格与冒号，正则要宽松）
python - <<'EOF'
import re, collections
lines = open('build/c3.map', encoding='utf-8', errors='replace').read().splitlines()
objpat = re.compile(r'([A-Za-z0-9_.\-]+\.o):\(([^)]*)\)')
pat = re.compile(r'^([0-9a-f]+)\s+([0-9a-f]+)\s+([0-9a-f]+)\s+(\d+)\s+(.*)$')
sec = None
agg = collections.defaultdict(collections.Counter)
for line in lines:
    m = pat.match(line)
    if not m:
        continue
    size = int(m.group(3), 16); rest = m.group(5).strip()
    if not size:
        continue
    mm = objpat.search(rest)
    if mm:
        agg[sec][mm.group(1)] += size
    elif rest.startswith('.'):
        sec = rest.split()[0]; agg[sec]['TOTAL'] += size
for s in ['.boot', '.text', '.rodata', '.data', '.noinit', '.bss']:
    print('==== %s total=%d' % (s, agg[s]['TOTAL']))
    for k, v in agg[s].most_common(20):
        if k != 'TOTAL':
            print('   %7d  %s' % (v, k))
EOF
```

> `.bss` 段在 lld map 里以 `VMA LMA size align .bss` 单独起一行，其后是缩进的
> `对象:(.bss.symbol)` 与符号行；跨段聚合时注意 `.bss` 的对象行与符号行会**重复计入**，
> 只取对象行（或只取符号行）即可。

## 附录 B：评审用到的源码定位速查

| 主题 | 文件:行 |
|---|---|
| 内核栈尺寸 / CPU 表上界 | `kernel/cpu.h:42-50,67`；`kernel/cpu.c:9` |
| 内核栈哨兵与检查 | `kernel/process.c:843-865` |
| `TOS_PANEL` 默认值与 `panel` 键 | `internal/build/config.go:66,119,187-191`；`internal/build/build.go:1276-1286` |
| `boot_trace` → `TOS_DIAG` | `internal/build/build.go:421-427,1280-1286` |
| `proc_lite` / `hist_bytes` | `internal/build/config.go:63-64,161-168`；`kernel/procfs.c:185,474,555` |
| 屏幕镜像缓冲 | `kernel/screen.c:36-37,49,247,368`；`kernel/hwdev.c:145-147,325,328` |
| ktask 池守卫 | `kernel/process.c:674,700-716` |
| pin 设备表 | `kernel/periph.c:296,303-304,450-456` |
| littlefs 缓冲与回退 | `kernel/ramdisk.c:18-23,44-51,64,106,135,151-176,188-207,215,242-247,499-517` |
| 块设备 stage 缓冲 | `board/esp32c3-generic/platform.c:698,733` |
| remote_ep mock | `kernel/remote_ep.c:11-24` |
| 堆记账 | `kernel/heap.c:35-36,46,61,78-99,153,212-222` |
| fd 表 / pipe | `kernel/fd.c`（`group_lock` 全部调用点）、`kernel/pipe.c:21-29` |
| `FD_FILE` 读写 | `kernel/process.c:4983-4996,5067-5078` |
| PMP | `arch/rv32/platform.c:281,348-362,436-487`；`kernel/plat/memprot.h:49-53` |
| ARM 异常优先级 | `arch/arm/platform.c:109` |
| tick 路径 | `kernel/process.c:124-131,1582-1727` |

---

## 一句话结论

这份内核的**并发设计和 PMP 隔离是扎实的**（§3.5、§3.6 专门找漏洞但没找到，ARM 侧 tty 重入
是靠优先级设计保证的而非侥幸）；**真正的短板在"配置层的默认值"和"没有测量点"**——
`TOS_PANEL` 默认 on、ktask 池无条件分配、pin 表按最大板分配、mock 自测编进量产镜像，
加起来 4,876 B（内核 RAM 7.8%）属于"改配置就能拿"的浪费；而最大的两块
（内核栈 16 KiB、`bounce` 4 KiB，合计 12,288 B = 19.7%）**不是"该省"，是"该测"**——
两个测量点各只要约 20 行代码，测完再决定。

按 `AGENTS.md`：以上全部是 T0 + T1 + T2 级别的改动（配置 / 静态分配 / 一个锁），
涉及 `kernel/process.c` 和 `kernel/heap.c` 的项需要 T2 smoke + soak，
C3 相关项需要 T3 `scripts/esp-c3/accept.py`。
