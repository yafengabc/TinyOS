commit: 536fe42..9e09f6e（9 个提交）
change: 资源评审第一批：FD 位置串行化、C3 panel 由板推导、ktask 空池、remote mock 门控、pin 表按目标定尺寸、stage 合并、堆记账、openfiles 满表提示、CPU 表按 TOS_MAX_CPUS
baseline: 706ad65（评审基线 6692bc8；0.8.0 的两个 ARM-only 补丁对 C3 只多十几字节）
target/config: QEMU x86 / rv32 / rv32smp / arm；`build all` 18/18；C3 `emutest`；rv32smp + arm kthreads
board/port/image: 本机无板。C3 `accept.py`、ATK 的 panel 行为、RP 真机 `NOT RUN`
toolchain: go 1.27.3 windows/amd64，clang 23.1.4，qemu 11.1.3，python 3.14.9
host: Windows 11 / PowerShell

T0: `go build ./...` PASS；`go vet ./...` PASS；`go test ./... -count=1` PASS。
T1: `go run ./cmd/tos build all` -> PASS，18/18 targets built。
T2: smoke（标准 T2 命令 + dump 断言）x86/rv32/rv32smp/arm PASS；
    soak `scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm` -> 3/3 PASS。
    kthreadtest（rv32smp、arm kthreads 配置）-> all ok，含新用例
    “one fd: SEEK_END covers both writers”。
    C3 `tostest emutest` -> EMU TEST OK，0 missing。
    `wheap` / `free` -> pattern intact，peak 784 B，无漂移。
T3/T4: `NOT RUN`（无板；这批是配置/静态/一个锁，C3 需要一次 accept）。

C3 镜像（esp32c3-generic，`objdump -h`）：
    .bss  60,992 -> 57,152  (-3,840 B, 6.3%)
    .text 63,412 -> 60,860  (-2,552 B, 4.0%)

| 项 | 提交 | C3 .bss | C3 .text |
|---|---|---|---|
| panel 按 `peripherals` 推导 | `602380e` | −1,008 | −1,504 |
| ktask 空池 | `25d141b` | −1,040 | — |
| remote mock 门控 | `e766754` | −288 | −836 |
| pin 表按目标（28） | `2cdb24d` | −640 | — |
| stage 合并 | `9e09f6e` | −512 | — |
| 堆记账 / openfiles 提示 | `f278328` `2d52b8b` | — | +40 |
| CPU 表按 `TOS_MAX_CPUS` | `cc2468a` | −352 | −252 |
| FD 位置串行化 | `536fe42` | — | ~0 |

notes:
- §1.2 的落点改了：`targets/*.conf` 只解析 `[target]`，`panel` 是 config 文件的
  `[build]` 键，CI 构建没有 config。改成在 `internal/build` 里从 `board.conf` 的
  `peripherals` 推导（无 `lcd` → TOS_PANEL=0），显式 `panel=on` 在无 lcd 的板上
  现在是构建错误。实测省 1,008/1,504，不是 1,600/3,500：`fb_line` 属于 `dev/fb`，
  不属于文本镜像。
- §1.4 的 1,088 估错了：那是 48+48 对一张 28 项表。两张表都按 28 算是 640 B。
- §1.5 的 `PLAT_MAX_CPUS` 是 `board/*/layout.c` 里的 `const uint32_t`，不能做文件
  作用域的数组维度；改用 `TOS_MAX_CPUS`（start.S 的同一个宏），并把
  “no runnable process” panic 里的 `cpus[1]` 从 `#if MAX_CPUS > 1` 改成
  `#if TOS_MAX_CPUS > 1`（前者在单核构建里也为真，会读越界）。
- §4.1 的范围比 review 大：`ramdisk_read/write` 用的是 littlefs 句柄自己的位置，
  字节本身在 `fs_lock` 下不会丢；会丢的是 `f->pos/f->size` 镜像。修法是把
  FD_FILE 分支的“算偏移 + ramdisk 调用 + 更新镜像”整段用 `group_lock` 串起来，
  lseek 同样；新增 kthreadtest 用例。跨进程 dup 共享同一 `ofile` 的场景仍需要
  per-handle 锁，未做，记在这里。
- §1.3 只去掉 arena：yield/syscall 路径仍编译，fault-idle trampoline 依赖它。
- 未做（下一批，先测）：内核栈高水位扫描（A7）、`bounce_hits`（C4）、
  tick 里 `process_console_kick` 的提前判断（C1）、量产 diag/procfs 裁剪（C8，
  产品取舍，保留全量诊断 CI 目标）。
- 评审文档本身已入库：`docs/RESOURCE-REVIEW-2026-12-05.md`。
