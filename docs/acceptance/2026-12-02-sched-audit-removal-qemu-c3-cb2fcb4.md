# 清理：删除调度器审计脚手架（2026-12-02）

```text
commit:            cb2fcb4
change:            删除 [features] sched_audit 及其全部代码：.noinit 记录/环、
                   ARM tail_resume 探针、sched_audit_* 钩子、
                   plat_frame_get_kernel_sp()、configs/sched-audit.conf
baseline:          5e869fa（栈增长清理后的 main）
target/config:     build all 默认镜像（18/18）；C3 默认镜像；Go rv32emu（C3 ELF）
board/port/image:  ESP32-C3 CH343 COM4（T3）；QEMU x86/rv32/rv32smp/arm（T2）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；python 3.14.9
host:              Windows / PowerShell
T0:                PASS — vet 无输出；go test -count=1 ./... 全绿（含 schema 允许表）
T1:                PASS — build all 18/18
T2:                PASS — smoke x86/rv32/rv32smp/arm + soak 3/3
T3:                PASS — C3 accept 42/42；tostest emutest 0 missing
                   ATK / Pico 2 / RP2040 `NOT RUN`（板不在本机）
T4:                NOT RUN
```

## 为什么删

审计是为一个具体问题加的：RP2350 M33 的 10 分钟 soak 复位，故障转储指不到现场。
它把 `.noinit` 记录 + 下次启动 `[AUDIT]` 打印做成了工具，也确实把三条原因都抓出来了：

1. 手写展开拷贝的时序窗口（`docs/acceptance/2026-12-01-atk-unrolled-copy-crash.md`）；
2. 同核 fault/panic 路径上 `screen_mirror_putc()` 的 console 锁自锁（`cd3186e`）；
3. `plat_prepare_user_frame()` 把 `kern_sp` 固化成“准备帧那个核”的栈顶，
   任务被另一核选中后两核共用一块内核栈（`6ccb223`，PR #97）。

#97 关闭后，这套设施的维护成本变成实打实的：600 行、四个站点、一条 ARM
汇编探针，任何调度器/切换路径的改动都要跟着改，而默认镜像一行都不编译。
所以整体删除。

## 改了什么

| 文件 | 删除内容 |
|---|---|
| `kernel/process.c` | 592 行：`#if TOS_SCHED_AUDIT` 大块（记录/环/`sa_*`）、`prep_*` 字段、`proc_set_state`/`sched_switch`/`block_locked`/`block_on_pipe_locked` 里的钩子 |
| `kernel/process.h` | `sched_audit_report()`、`process_frame_resume()` 与 `sched_audit_*` 的声明/宏 |
| `kernel/main.c` | 启动时的 `sched_audit_report()` 调用与说明 |
| `kernel/syscall.c` | `sched_audit_stub(4)`、`sched_audit_return()` 包装（恢复成直接 `return process_suspend(dispatch(r))`） |
| `arch/arm/platform.c` | 四处 stub/return 钩子、`process_frame_resume()`、`plat_frame_get_kernel_sp()` |
| `arch/arm/start.S` | `tail_resume` 里的 16 条探针指令与 `TOS_SCHED_AUDIT` 定义 |
| `arch/rv32`、`arch/x86` | 只为审计而加的 `plat_frame_get_kernel_sp()` |
| `internal/build` | `featureNames` 的 `sched_audit`、`defineOnly` 的对应项 |
| `configs/sched-audit.conf` | 删除（唯一打开该特性的入口） |

`kernel/process.c` 从 5723 行降到 5130 行；相对审计加入前的 `f917be2`（5256 行）
还少 126 行（含上一次栈增长清理的 125 行）。

## 命令与结果

```sh
go vet ./...                                          # 无输出
go test -count=1 ./...                                # 全 PASS
go run ./cmd/tos build all                            # all 18 targets built
go run ./cmd/tostest smoke -target x86   ...          # SMOKE TEST OK
go run ./cmd/tostest smoke -target rv32  ...          # SMOKE TEST OK
go run ./cmd/tostest smoke -target rv32smp ...        # SMOKE TEST OK
go run ./cmd/tostest smoke -target arm   ...          # SMOKE TEST OK
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm   # 3/3
python scripts/esp-c3/flash.py --full -p COM4         # flash ok
python scripts/esp-c3/accept.py -p COM4               # 42/42 passed
go run ./cmd/tostest emutest                          # EMU TEST OK, 0 missing
```

## 没跑的

- **ATK M33 / Pico 2 / RP2040**：`NOT RUN`，板不在本机。删除的是默认不编译的
  设施，生产镜像的行为不变；下次上板按 T3 过一遍即可。
- **T4 soak**：`NOT RUN`。

## 备注

历史证据不删：`acceptance/2026-12-01-sched-audit-m33-fd51864.md` 记录了审计
本身的四轮迭代与命中，`acceptance/2026-12-01-atk-unrolled-copy-crash.md` 记录了
板侧现场。若将来再遇到“故障转储指不到现场”的 SMP 竞态，按同样的 `.noinit`
思路重开比维护一个长期存在的半成品更省。
