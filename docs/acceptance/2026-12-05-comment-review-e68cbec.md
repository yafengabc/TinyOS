# 2026-12-05 内核注释复核与精简

commit: e68cbec
change: 内核 C / 汇编注释的事实修正与精简（8 个文件，+117/−178 行，只改注释）
baseline: 03e1772
target/config: 全部 18 个构建目标（只验证注释不破坏编译/汇编）；没有配置变更
board/port/image: 无硬件改动，未上板
toolchain: go 1.27.3 windows/amd64，clang 23.1.4
host: Windows 11 / PowerShell

## 改了什么

逐条对照写进 [`docs/COMMENT-REVIEW-2026-12-05.md`](../COMMENT-REVIEW-2026-12-05.md)：
16 处【不一致】（内核栈池按 `TOS_MAX_CPUS` 预留、8 KiB 发行栈、`MAX_CPUS`
的约束对象、C3 的 `__app_base` 对齐、`/proc/stack` 6.3 KiB 峰值、
`string.c` 三份重复事故记录等），1 处补上的锁语义
（`pipe_read/pipe_write` 未取 `p->lock` 的读），以及 `QUANTUM`、`ps` 缓冲、
`fd_clone`/ABBA 三处过度展开。

只改注释：`.text` / `.rodata` / `.bss` 与布局按构造不变，未重新测尺寸
（上一次 C3 尺寸见 `2026-12-05-c3-320k-task-area-4005d49.md`）。

## T0

```
go build ./...            -> PASS
go vet ./...              -> PASS
go test ./... -count=1    -> PASS
gofmt -l <tracked *.go>   -> 14 个既有文件（本提交未触碰任何 .go；
                             属于基线遗留，不计入本次改动）
```

## T1

```
go run ./cmd/tos build all                 -> all 18 targets built
go run ./cmd/tos build -target rpi-pico2-smp -> build ok
go run ./cmd/tos build -target esp32c3-generic -> build ok
go run ./cmd/tos build -target rv32        -> build ok
```

单目标构建是为了覆盖 `start.S`（Thumb-2 汇编注释）和 RV32 的
`KSTACK_SHIFT` 分支；`build all` 覆盖其余目标。

## T2 / T3

- T2：`NOT RUN`。只改注释，没有可执行语义变化；按 `AGENTS.md`
  “docs only”一档处理 T0，未跑 QEMU smoke。
- T3：`NOT RUN`。没有改 arch / 板级 / 驱动行为；8 KiB 镜像的
  `accept33` 仍按 #108 的 2b 项等待一次重刷，与本提交无关。

## 说明

- 本次没有改任何代码逻辑；报告里 5 个可疑点（`ps` 1536 B 截断、
  `cpu_init()` 校验用 `min(PLAT, TOS)`、C3 对齐空隙、未加锁计数读、
  `g_fault_exit[2]`）只记录，未修。
- 报告同时给出未覆盖文件清单，下一轮建议按“中断上下文/锁要求”复查函数头。

## CI

run `47473602709`（`01c153e`）：

- 第 1、2 次尝试都在 `qemu smoke (rv32smp)` 的提示符等待上超时，且失败
  步骤不同（先 `piperace` 之后，后 `csc`/`rvm`/`cover` 之后）；第 3 次
  重跑 PASS。属于 TCG/提示符检测的已知抖动（#107 同一类），不是回归。
- 证据：用 `5c05d98`（本提交的父提交）的 worktree 和 `e68cbec` 各构建一次
  `rv32smp`，两个 ELF 字节完全一致：
  `842C06CEC31A07A02ED436194A1AE89E3A1FAAF0F9C3FE5814CCDE0AD65F482B`。
  注释没有改变任何生成代码，因此失败的运行不可能由本提交引入。

